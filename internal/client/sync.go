package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/MWojnar/LiveAssets/internal/proto"
)

// A file must keep the same size and time for this long before it is read, so a file that
// a program is still writing is not sent half finished.
const settle = 300 * time.Millisecond

type seen struct {
	Size  int64     `json:"size"`
	MTime int64     `json:"mtime"`
	Sha   string    `json:"sha"` // empty until the file has settled and been read
	since time.Time // when this size and time were first seen
}

type savedState struct {
	Base  map[string]string `json:"base"`  // content of each file when it last matched the server
	Cache map[string]*seen  `json:"cache"` // what is on disk, so unchanged files are not read again
}

// Status is written to status.json for anything that wants to show it.
type Status struct {
	Online  bool   `json:"online"`
	Synced  bool   `json:"synced"`  // nothing waiting in either direction
	Pending int    `json:"pending"` // files still to send or fetch
	Files   int    `json:"files"`
	Error   string `json:"error,omitempty"`
}

// Syncer keeps Dir identical to the server's folder, in both directions.
//
// Rule for each file, comparing the local file, the server's file and what both were when
// they last matched: if only one side changed, that change is copied to the other side. If
// both changed, the local file wins and the server keeps the other version in its history.
// A local deletion never wins over a change on the server.
type Syncer struct {
	API      *API
	Dir      string // the shared folder
	StateDir string // launcher's own folder: state, downloads in progress
	Log      func(format string, args ...any)

	mu     sync.Mutex
	remote map[string]proto.Entry // nil until the server has answered once
	rev    int64
	pushed map[string]pushedEntry // our own changes newer than the last fetched manifest
	online bool
	status Status

	wake  chan struct{} // the server reported a change
	st    savedState
	dirty bool
}

type pushedEntry struct {
	rev     int64
	entry   proto.Entry
	deleted bool
}

func (s *Syncer) statePath() string { return filepath.Join(s.StateDir, "sync-state.json") }

// Status returns the latest state of the sync.
func (s *Syncer) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Run syncs until ctx ends.
func (s *Syncer) Run(ctx context.Context) {
	s.pushed = map[string]pushedEntry{}
	s.st = savedState{Base: map[string]string{}, Cache: map[string]*seen{}}
	if b, err := os.ReadFile(s.statePath()); err == nil {
		json.Unmarshal(b, &s.st)
		if s.st.Base == nil {
			s.st.Base = map[string]string{}
		}
		if s.st.Cache == nil {
			s.st.Cache = map[string]*seen{}
		}
	}
	os.MkdirAll(filepath.Join(s.StateDir, "incoming"), 0o755)
	s.wake = make(chan struct{}, 1)
	go s.poll(ctx)
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	var last Status
	var written time.Time
	wait := time.Time{}
	for {
		if time.Now().After(wait) {
			pending, err := s.reconcile(ctx)
			s.mu.Lock()
			s.status = Status{Online: s.online, Pending: pending, Files: len(s.st.Base),
				Synced: s.remote != nil && s.online && pending == 0 && err == nil}
			if err != nil {
				s.status.Error = err.Error()
			}
			cur := s.status
			s.mu.Unlock()
			if err != nil && ctx.Err() == nil {
				var se *StatusError // an unreachable server is already announced by poll
				if cur.Error != last.Error && (errors.As(err, &se) || !errors.Is(err, errNet)) {
					s.Log("sync problem: %v (will keep trying)", err)
				}
				wait = time.Now().Add(3 * time.Second)
			}
			// Rewritten every 2 s even when unchanged: the game reads the file's age to tell
			// whether the launcher is still running.
			if cur != last || time.Since(written) > 2*time.Second {
				last, written = cur, time.Now()
				if b, e := json.Marshal(cur); e == nil {
					writeAtomic(filepath.Join(s.StateDir, "status.json"), b)
				}
			}
			if s.dirty {
				if b, e := json.Marshal(s.st); e == nil && writeAtomic(s.statePath(), b) == nil {
					s.dirty = false
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
			wait = time.Time{}
		}
	}
}

func writeAtomic(name string, b []byte) error {
	if err := os.WriteFile(name+".new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}

// poll keeps a request open to the server, which answers the moment the folder changes.
func (s *Syncer) poll(ctx context.Context) {
	first, told := true, false
	for ctx.Err() == nil {
		s.mu.Lock()
		rev := s.rev
		s.mu.Unlock()
		wait := 25
		if first {
			wait = 0
		}
		m, err := s.API.Assets(ctx, rev, wait)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		was := s.online
		s.online = err == nil
		if err == nil && (first || m.Rev > s.rev) {
			for p, pe := range s.pushed { // keep our own changes that this manifest predates
				if pe.rev <= m.Rev {
					delete(s.pushed, p)
				} else if pe.deleted {
					delete(m.Files, p)
				} else {
					m.Files[p] = pe.entry
				}
			}
			s.remote, s.rev = m.Files, m.Rev
			first = false
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
		s.mu.Unlock()
		if err != nil {
			if was || !told {
				s.Log("server not reachable (working offline, will keep trying): %v", brief(err))
				told = true
			}
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		} else if !was {
			s.Log("connected to the server")
		}
	}
}

// scan looks at every file in the folder. It returns the content hash of each settled file
// and the set of files that are still changing.
func (s *Syncer) scan() (map[string]string, map[string]bool, error) {
	if _, err := os.Stat(s.Dir); os.IsNotExist(err) {
		// The folder is gone. Treat that as a fresh start, never as "delete everything".
		if err := os.MkdirAll(s.Dir, 0o755); err != nil {
			return nil, nil, err
		}
		s.st.Base, s.st.Cache, s.dirty = map[string]string{}, map[string]*seen{}, true
	}
	local, unstable := map[string]string{}, map[string]bool{}
	now := time.Now()
	found := map[string]bool{}
	err := filepath.WalkDir(s.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == s.Dir {
				return err
			}
			return nil
		}
		if p == s.Dir {
			return nil
		}
		if proto.Ignored(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(s.Dir, p)
		if err != nil {
			return nil
		}
		rel, err = proto.CleanPath(filepath.ToSlash(rel))
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		found[rel] = true
		c := s.st.Cache[rel]
		if c == nil || c.Size != info.Size() || c.MTime != info.ModTime().UnixNano() {
			c = &seen{Size: info.Size(), MTime: info.ModTime().UnixNano(), since: now}
			s.st.Cache[rel] = c
		}
		if c.Sha == "" {
			if now.Sub(c.since) < settle {
				unstable[rel] = true
				return nil
			}
			sha, n, err := proto.HashFile(p)
			after, serr := os.Stat(p)
			if err != nil || serr != nil || n != c.Size || after.ModTime().UnixNano() != c.MTime {
				c.since = now // changed while being read, or locked by its writer
				unstable[rel] = true
				return nil
			}
			c.Sha, s.dirty = sha, true
		}
		local[rel] = c.Sha
		return nil
	})
	for p := range s.st.Cache {
		if !found[p] {
			delete(s.st.Cache, p)
			s.dirty = true
		}
	}
	return local, unstable, err
}

// reconcile brings both sides together once. It returns how many files are still waiting.
func (s *Syncer) reconcile(ctx context.Context) (int, error) {
	local, unstable, err := s.scan()
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.remote == nil {
		s.mu.Unlock()
		return len(unstable), nil
	}
	remote := make(map[string]proto.Entry, len(s.remote))
	for p, e := range s.remote {
		remote[p] = e
	}
	s.mu.Unlock()

	set := map[string]bool{}
	for p := range local {
		set[p] = true
	}
	for p := range remote {
		set[p] = true
	}
	for p := range s.st.Base {
		set[p] = true
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		if !unstable[p] {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	pending := len(unstable)
	var firstErr error
	for i, p := range paths {
		l, b, r := local[p], s.st.Base[p], remote[p].Sha
		var err error
		switch {
		case l == r:
			if b != l {
				s.setBase(p, l)
			}
			continue
		case l == b || (l == "" && b != r): // only the server changed (or it changed and we deleted)
			if r == "" {
				err = s.removeLocal(p)
			} else {
				err = s.download(ctx, p, remote[p])
			}
		case l == "": // deleted here, unchanged on the server
			var rep *fileReply
			if rep, err = s.API.deleteFile(ctx, p); err == nil {
				s.notePush(p, pushedEntry{rev: rep.Rev, deleted: true})
				s.setBase(p, "")
				s.Log("removed  %s", p)
			}
		default: // changed here
			var rep *fileReply
			uctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			rep, err = s.API.putFile(uctx, p, l, filepath.Join(s.Dir, filepath.FromSlash(p)))
			cancel()
			if err == nil {
				s.notePush(p, pushedEntry{rev: rep.Rev, entry: rep.Entry})
				s.setBase(p, l)
				s.Log("sent     %s", p)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return pending, ctx.Err()
			}
			pending++
			if firstErr == nil {
				firstErr = err
			}
			var se *StatusError
			if !errors.As(err, &se) && !errors.Is(err, errBusy) && !errors.Is(err, errLocal) { // network trouble: stop this round
				return pending + len(paths) - i - 1, fmt.Errorf("%w: %v", errNet, brief(err))
			}
		}
	}
	return pending, firstErr
}

var (
	errBusy  = errors.New("file is changing")
	errNet   = errors.New("server not reachable")
	errLocal = errors.New("local file problem")
)

// brief drops the address and query from a network error, leaving the reason.
func brief(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

func (s *Syncer) setBase(p, sha string) {
	if sha == "" {
		delete(s.st.Base, p)
	} else {
		s.st.Base[p] = sha
	}
	s.dirty = true
}

func (s *Syncer) notePush(p string, pe pushedEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pushed[p] = pe
	if s.remote != nil {
		if pe.deleted {
			delete(s.remote, p)
		} else {
			s.remote[p] = pe.entry
		}
	}
}

// unchanged reports whether the local file is still what the last scan saw.
func (s *Syncer) unchanged(p, full string) bool {
	c := s.st.Cache[p]
	info, err := os.Stat(full)
	if c == nil {
		return os.IsNotExist(err)
	}
	return err == nil && info.Size() == c.Size && info.ModTime().UnixNano() == c.MTime
}

func (s *Syncer) download(ctx context.Context, p string, e proto.Entry) error {
	full := filepath.Join(s.Dir, filepath.FromSlash(p))
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	resp, err := s.API.do(ctx, "GET", "/api/blob/"+e.Sha, nil, nil, 0, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	tmp, err := os.CreateTemp(filepath.Join(s.StateDir, "incoming"), "f-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, resp.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if sha, _, err := proto.HashFile(tmp.Name()); err != nil || sha != e.Sha {
		return errors.New("download of " + p + " arrived damaged")
	}
	if !s.unchanged(p, full) {
		return errBusy // it was edited here meanwhile; the next round sorts it out
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return fmt.Errorf("%w: %v", errLocal, err)
	}
	if err := os.Rename(tmp.Name(), full); err != nil { // on Windows: the file is open in another program
		return fmt.Errorf("%w: %v", errLocal, err)
	}
	info, err := os.Stat(full)
	if err != nil {
		return err
	}
	s.st.Cache[p] = &seen{Size: info.Size(), MTime: info.ModTime().UnixNano(), Sha: e.Sha}
	s.setBase(p, e.Sha)
	by := e.By
	if by == "" {
		by = "someone"
	}
	s.Log("received %s (from %s)", p, by)
	return nil
}

func (s *Syncer) removeLocal(p string) error {
	full := filepath.Join(s.Dir, filepath.FromSlash(p))
	if !s.unchanged(p, full) {
		return errBusy
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("%w: %v", errLocal, err)
	}
	for d := filepath.Dir(full); d != s.Dir && len(d) > len(s.Dir); d = filepath.Dir(d) {
		if os.Remove(d) != nil { // stops at the first folder that still has something in it
			break
		}
	}
	delete(s.st.Cache, p)
	s.setBase(p, "")
	s.Log("removed  %s (deleted by someone else)", p)
	return nil
}
