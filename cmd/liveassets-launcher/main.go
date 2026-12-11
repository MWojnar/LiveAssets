// liveassets-launcher: what each teammate runs. It installs the current build, keeps the
// shared asset folder in sync, and starts the game.
//
// Everything lives in one folder (by default the folder the launcher is in):
//
//	liveassets.local.json   {"server": "https://...", "token": "...", "name": "Sam"}
//	LiveAssets/             the shared folder; save files here
//	Game/                   the current build
//	launcher-data/          the launcher's own files
//
// Arguments after the launcher's own options are passed on to the game.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"sync"
	"time"

	"github.com/MWojnar/LiveAssets/internal/client"
	"github.com/MWojnar/LiveAssets/internal/proto"
)

type config struct {
	Server string `json:"server"`
	Token  string `json:"token"`
	Name   string `json:"name"`
}

var logMu sync.Mutex

func say(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Printf(time.Now().Format("15:04:05 ")+format+"\n", args...)
}

func main() {
	exe, _ := os.Executable()
	root := flag.String("root", filepath.Dir(exe), "folder holding the settings file, LiveAssets and Game")
	noGame := flag.Bool("no-game", false, "only sync the folder; do not install or start the game")
	flag.Parse()

	var cfg config
	cfgPath := filepath.Join(*root, "liveassets.local.json")
	raw, err := os.ReadFile(cfgPath)
	if err == nil {
		err = json.Unmarshal(raw, &cfg)
	}
	if err != nil || cfg.Server == "" || cfg.Token == "" {
		say("Cannot read the settings file %s (it needs \"server\" and \"token\"): %v", cfgPath, err)
		pause()
		os.Exit(1)
	}
	if cfg.Name == "" {
		if u, err := user.Current(); err == nil {
			cfg.Name = u.Username
		}
		if h, err := os.Hostname(); err == nil {
			cfg.Name += "@" + h
		}
	}

	live := filepath.Join(*root, "LiveAssets")
	game := filepath.Join(*root, "Game")
	state := filepath.Join(*root, "launcher-data")
	for _, d := range []string{live, state} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			say("Cannot create %s: %v", d, err)
			pause()
			os.Exit(1)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	api := client.NewAPI(cfg.Server, cfg.Token, cfg.Name)
	syncer := &client.Syncer{API: api, Dir: live, StateDir: state, Log: say}
	say("Shared folder: %s", live)
	go syncer.Run(ctx)

	if *noGame {
		<-ctx.Done()
		return
	}

	enter := make(chan struct{}, 1)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			select {
			case enter <- struct{}{}:
			default:
			}
		}
	}()

	for ctx.Err() == nil {
		b := update(ctx, api, game, state)
		if b == nil {
			return // interrupted while waiting for a first build
		}
		waitForSync(ctx, syncer)
		cmd, err := client.GameCommand(game, b, live, state, flag.Args()...)
		if err != nil {
			say("Cannot start the game: %v", err)
		} else {
			say("Starting the game (build %s).", b.Version)
			if err = cmd.Start(); err != nil {
				say("Cannot start the game: %v", err)
			}
		}
		if err == nil {
			done := make(chan struct{})
			go func() { cmd.Wait(); close(done) }()
			watchForNewBuild(ctx, api, b, done)
			if ctx.Err() != nil {
				return // leave the game running; only the launcher was closed
			}
			say("The game has closed. Files in the shared folder still sync while this window is open.")
		}
		say("Press Enter to start the game again, or close this window to stop.")
		select {
		case <-enter:
		case <-ctx.Done():
		}
	}
}

func pause() {
	fmt.Println("Press Enter to close.")
	bufio.NewReader(os.Stdin).ReadString('\n')
}

// update makes sure the newest build is installed. With no connection it settles for the
// build already here; with none here either it waits for one.
func update(ctx context.Context, api *client.API, game, state string) *proto.Build {
	told := false
	for ctx.Err() == nil {
		have := client.InstalledBuild(state)
		cur, err := api.CurrentBuild(ctx, client.Platform())
		switch {
		case err == nil && cur != nil && (have == nil || have.Version != cur.Version || have.Sha != cur.Sha):
			say("Downloading build %s (%.0f MB)...", cur.Version, float64(cur.Size)/1e6)
			last := time.Now()
			err = api.InstallBuild(ctx, cur, game, state, func(done, total int64) {
				if time.Since(last) > 2*time.Second {
					last = time.Now()
					say("  %d%%", done*100/max(total, 1))
				}
			})
			if err == nil {
				say("Build %s installed.", cur.Version)
				return cur
			}
			say("Update failed: %v", err)
			if have != nil && client.InstalledBuild(state) != nil {
				if _, e := client.GameCommand(game, have, "", ""); e == nil {
					say("Using build %s, which is already here.", have.Version)
					return have
				}
			}
		case have != nil:
			if err != nil {
				say("Cannot check for a newer build (%v). Using build %s.", err, have.Version)
			}
			return have
		case !told:
			told = true
			if err != nil {
				say("No build here yet and the server is not reachable (%v). Waiting...", err)
			} else {
				say("No build has been published for %s yet. Waiting for one...", client.Platform())
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	return nil
}

// waitForSync gives the first sync a moment, so the game starts with everyone's files.
func waitForSync(ctx context.Context, s *client.Syncer) {
	deadline := time.After(20 * time.Second)
	told := false
	for {
		st := s.Status()
		if st.Synced {
			return
		}
		if !st.Online && !told {
			told = true
			deadline = time.After(3 * time.Second) // offline: do not hold the game up
		}
		select {
		case <-ctx.Done():
			return
		case <-deadline:
			say("Starting without waiting for the shared folder to finish syncing.")
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// watchForNewBuild returns when the game exits, and says so once if a newer build appears.
func watchForNewBuild(ctx context.Context, api *client.API, b *proto.Build, done chan struct{}) {
	told := ""
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		if cur, err := api.CurrentBuild(ctx, client.Platform()); err == nil && cur != nil &&
			cur.Version != b.Version && cur.Version != told {
			told = cur.Version
			say("Build %s is available. Close the game and press Enter here to get it.", cur.Version)
		}
	}
}
