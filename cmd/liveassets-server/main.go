// liveassets-server: the sync server, and the command that publishes a build to it.
//
//	liveassets-server serve   -data DIR [-listen 127.0.0.1:9020]
//	liveassets-server publish -server URL -token PUBLISH_TOKEN -platform windows|macos|linux
//	                          -exe Game.exe [-version V] BUILD_FOLDER
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/MWojnar/LiveAssets/internal/client"
	"github.com/MWojnar/LiveAssets/internal/server"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: liveassets-server serve|publish [options]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		data := fs.String("data", "liveassets-data", "data folder")
		listen := fs.String("listen", "127.0.0.1:9020", "address to listen on")
		fs.Parse(os.Args[2:])
		s, err := server.New(*data)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("data folder %s, tokens in tokens.local.json there; listening on %s", *data, *listen)
		srv := &http.Server{Addr: *listen, Handler: s.Handler(), ReadHeaderTimeout: 20 * time.Second}
		log.Fatal(srv.ListenAndServe())
	case "publish":
		fs := flag.NewFlagSet("publish", flag.ExitOnError)
		url := fs.String("server", os.Getenv("LIVEASSETS_SERVER"), "server address")
		token := fs.String("token", os.Getenv("LIVEASSETS_PUBLISH_TOKEN"), "publish token")
		platform := fs.String("platform", "", "windows, macos or linux")
		exe := fs.String("exe", "", "program to start, relative to the build folder (Game.exe, Game.app, Game.x86_64)")
		version := fs.String("version", time.Now().UTC().Format("20060102-150405"), "version name")
		fs.Parse(os.Args[2:])
		if fs.NArg() != 1 || *url == "" || *token == "" || *platform == "" || *exe == "" {
			fs.Usage()
			os.Exit(2)
		}
		b, err := client.Publish(*url, *token, *platform, *version, *exe, fs.Arg(0))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("published %s build %s (%.1f MB)\n", b.Platform, b.Version, float64(b.Size)/1e6)
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}
