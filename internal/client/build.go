package client

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/MWojnar/LiveAssets/internal/proto"
)

// Platform is this machine's name for builds.
func Platform() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

// CurrentBuild asks the server which build is current. It returns nil when none is published.
func (a *API) CurrentBuild(ctx context.Context, platform string) (*proto.Build, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var b proto.Build
	err := a.getJSON(ctx, "/api/builds/"+platform, nil, &b)
	var se *StatusError
	if errors.As(err, &se) && se.Code == 404 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// InstalledBuild returns the build in root/Game, or nil.
func InstalledBuild(stateDir string) *proto.Build {
	var b proto.Build
	raw, err := os.ReadFile(filepath.Join(stateDir, "build.json"))
	if err != nil || json.Unmarshal(raw, &b) != nil || b.Version == "" {
		return nil
	}
	return &b
}

// InstallBuild downloads build b (resuming an interrupted download), checks it and replaces
// gameDir with it. The game must not be running.
func (a *API) InstallBuild(ctx context.Context, b *proto.Build, gameDir, stateDir string, progress func(done, total int64)) error {
	part := filepath.Join(stateDir, "build-"+b.Version+".zip.part")
	olds, _ := filepath.Glob(filepath.Join(stateDir, "build-*.zip.part"))
	for _, o := range olds {
		if o != part {
			os.Remove(o)
		}
	}
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	if have > b.Size {
		os.Remove(part)
		have = 0
	}
	if have < b.Size {
		hdr := map[string]string{}
		if have > 0 {
			hdr["Range"] = fmt.Sprintf("bytes=%d-", have)
		}
		q := url.Values{"version": {b.Version}}
		resp, err := a.do(ctx, "GET", "/api/builds/"+b.Platform+"/download", q, nil, 0, hdr)
		if err != nil {
			return err
		}
		flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		if resp.StatusCode != 206 {
			flags, have = os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0
		}
		f, err := os.OpenFile(part, flags, 0o644)
		if err != nil {
			resp.Body.Close()
			return err
		}
		buf := make([]byte, 256<<10)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					rerr = werr
				}
				have += int64(n)
				if progress != nil {
					progress(have, b.Size)
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				f.Close()
				resp.Body.Close()
				return rerr
			}
		}
		resp.Body.Close()
		if err := f.Close(); err != nil {
			return err
		}
	}
	if sha, _, err := proto.HashFile(part); err != nil || sha != b.Sha {
		os.Remove(part)
		return errors.New("the downloaded build arrived damaged; it will be downloaded again")
	}
	fresh := gameDir + ".new"
	os.RemoveAll(fresh)
	if err := unzip(part, fresh); err != nil {
		os.RemoveAll(fresh)
		return err
	}
	if err := os.RemoveAll(gameDir); err != nil {
		return fmt.Errorf("cannot replace the old build (is the game still running?): %w", err)
	}
	if err := os.Rename(fresh, gameDir); err != nil {
		return err
	}
	if exe, err := gameExe(gameDir, b); err == nil && runtime.GOOS != "windows" {
		os.Chmod(exe, 0o755)
	}
	raw, _ := json.Marshal(b)
	if err := writeAtomic(filepath.Join(stateDir, "build.json"), raw); err != nil {
		return err
	}
	os.Remove(part)
	return nil
}

func unzip(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		name := filepath.FromSlash(f.Name)
		if !filepath.IsLocal(name) {
			return fmt.Errorf("build contains an unsafe path: %s", f.Name)
		}
		target := filepath.Join(dst, name)
		mode := f.Mode()
		switch {
		case mode.IsDir():
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case mode&fs.ModeSymlink != 0:
			rc, err := f.Open()
			if err != nil {
				return err
			}
			link, err := io.ReadAll(io.LimitReader(rc, 4096))
			rc.Close()
			if err != nil {
				return err
			}
			if !filepath.IsLocal(filepath.Join(filepath.Dir(name), string(link))) {
				return fmt.Errorf("build contains an unsafe link: %s", f.Name)
			}
			os.MkdirAll(filepath.Dir(target), 0o755)
			if err := os.Symlink(string(link), target); err != nil {
				return err
			}
		default:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm()|0o600)
			if err == nil {
				_, err = io.Copy(out, rc)
				if cerr := out.Close(); err == nil {
					err = cerr
				}
			}
			rc.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func gameExe(gameDir string, b *proto.Build) (string, error) {
	exe := filepath.Join(gameDir, filepath.FromSlash(b.Exe))
	if strings.HasSuffix(exe, ".app") {
		m, _ := filepath.Glob(filepath.Join(exe, "Contents", "MacOS", "*"))
		if len(m) == 0 {
			return "", errors.New("nothing to start inside " + b.Exe)
		}
		exe = m[0]
	}
	if _, err := os.Stat(exe); err != nil {
		return "", err
	}
	return exe, nil
}

// GameCommand returns the command that starts the installed build watching liveDir and
// showing the sync status the launcher keeps in stateDir. extra is added to its arguments.
func GameCommand(gameDir string, b *proto.Build, liveDir, stateDir string, extra ...string) (*exec.Cmd, error) {
	exe, err := gameExe(gameDir, b)
	if err != nil {
		return nil, err
	}
	args := append([]string{"-liveassets", liveDir, "-liveassets-status", filepath.Join(stateDir, "status.json")}, extra...)
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	return cmd, nil
}

// Publish zips a build folder and makes it the current build for a platform.
func Publish(server, token, platform, version, exe, dir string) (*proto.Build, error) {
	if !proto.ValidPlatform(platform) || !proto.VersionRe.MatchString(version) {
		return nil, errors.New("bad platform or version")
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(exe))); err != nil {
		return nil, fmt.Errorf("-exe: %w", err)
	}
	tmp, err := os.CreateTemp("", "liveassets-build-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	zw := zip.NewWriter(tmp)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		n := d.Name()
		if d.IsDir() && (strings.HasSuffix(n, "_DoNotShip") || strings.HasSuffix(n, "_ButDontShipItWithYourGame") ||
			rel == "LiveAssets") {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			h.Name += "/"
			_, err = zw.CreateHeader(h)
			return err
		}
		h.Method = zip.Deflate
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			_, err = w.Write([]byte(link))
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(w, f)
		return err
	})
	if err == nil {
		err = zw.Close()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	sha, _, err := proto.HashFile(tmp.Name())
	if err != nil {
		return nil, err
	}
	a := NewAPI(server, token, "publisher")
	var b proto.Build
	q := url.Values{"version": {version}, "exe": {exe}, "sha": {sha}}
	if err := a.sendFile(context.Background(), "POST", "/api/builds/"+platform, q, tmp.Name(), &b); err != nil {
		return nil, err
	}
	return &b, nil
}
