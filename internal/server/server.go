// Package server is the Live Assets sync server: one shared asset folder with full history,
// and the current build per platform. Everything lives in one data folder, so moving the
// server means copying that folder.
package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MWojnar/LiveAssets/internal/proto"
)

const maxFileSize = 4 << 30

type Tokens struct {
	Team    string `json:"team"`    // everyone: read and write assets, download builds
	Publish string `json:"publish"` // the programmer: publish builds
}

type Server struct {
	dir    string
	tokens Tokens

	mu      sync.Mutex
	state   proto.Manifest
	changed chan struct{} // closed and replaced whenever state changes
}

// New opens a data folder, which must exist: a folder that is missing because its disk is
// not mounted must never be quietly recreated empty. Tokens are generated on first use.
func New(dir string) (*Server, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("data folder %s does not exist (create it first)", dir)
	}
	s := &Server{dir: dir, changed: make(chan struct{})}
	for _, d := range []string{"blobs", "uploads", "builds"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return nil, err
		}
	}
	s.state.Files = map[string]proto.Entry{}
	if b, err := os.ReadFile(filepath.Join(dir, "assets.json")); err == nil {
		if err := json.Unmarshal(b, &s.state); err != nil {
			return nil, fmt.Errorf("assets.json: %w", err)
		}
		if s.state.Files == nil {
			s.state.Files = map[string]proto.Entry{}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	tp := filepath.Join(dir, "tokens.local.json")
	if b, err := os.ReadFile(tp); err == nil {
		if err := json.Unmarshal(b, &s.tokens); err != nil {
			return nil, fmt.Errorf("tokens.local.json: %w", err)
		}
	} else if os.IsNotExist(err) {
		s.tokens = Tokens{Team: randHex(16), Publish: randHex(16)}
		b, _ := json.MarshalIndent(s.tokens, "", "  ")
		if err := os.WriteFile(tp, b, 0o600); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	if s.tokens.Team == "" || s.tokens.Publish == "" {
		return nil, errors.New("tokens.local.json: both tokens must be set")
	}
	return s, nil
}

func (s *Server) Tokens() Tokens { return s.tokens }

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	team, pub := s.auth(false), s.auth(true)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /api/ping", team(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, map[string]bool{"ok": true}) }))
	mux.HandleFunc("GET /api/assets", team(s.getAssets))
	mux.HandleFunc("GET /api/blob/{sha}", team(s.getBlob))
	mux.HandleFunc("PUT /api/upload/{id}", team(s.putPart))
	mux.HandleFunc("PUT /api/file", team(s.putFile))
	mux.HandleFunc("DELETE /api/file", team(s.deleteFile))
	mux.HandleFunc("GET /api/builds/{platform}", team(s.getBuild))
	mux.HandleFunc("GET /api/builds/{platform}/download", team(s.downloadBuild))
	mux.HandleFunc("POST /api/builds/{platform}", pub(s.publishBuild))
	return mux
}

func (s *Server) auth(publish bool) func(http.HandlerFunc) http.HandlerFunc {
	return func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			ok := subtle.ConstantTimeCompare([]byte(got), []byte(s.tokens.Publish)) == 1
			if !publish {
				ok = ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.tokens.Team)) == 1
			}
			if !ok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// getAssets returns the manifest. With since=<rev>&wait=<seconds> it holds the request until
// the folder changes, which is how clients hear about changes within a moment.
func (s *Server) getAssets(w http.ResponseWriter, r *http.Request) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	wait, _ := strconv.Atoi(r.URL.Query().Get("wait"))
	if wait > 50 {
		wait = 50
	}
	hasSince := r.URL.Query().Has("since")
	deadline := time.NewTimer(time.Duration(wait) * time.Second)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		rev, ch := s.state.Rev, s.changed
		if !hasSince || rev != since || wait <= 0 {
			b, _ := json.Marshal(s.state)
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.Write(b)
			return
		}
		s.mu.Unlock()
		select {
		case <-ch:
		case <-deadline.C:
			wait = 0
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) getBlob(w http.ResponseWriter, r *http.Request) {
	sha := r.PathValue("sha")
	if !proto.ShaRe.MatchString(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, filepath.Join(s.dir, "blobs", sha))
}

// putPart stores one piece of a large upload: PUT /api/upload/<id>?n=<index>.
func (s *Server) putPart(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if !proto.UploadIDRe.MatchString(id) || err != nil || n < 0 || n > 4096 {
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	dir := filepath.Join(s.dir, "uploads", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tmp := filepath.Join(dir, fmt.Sprintf("%d.tmp", n))
	f, err := os.Create(tmp)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, proto.PartSize+1024))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, strconv.Itoa(n)))
	}
	if err != nil {
		os.Remove(tmp)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// receive reads the request's content (its body, or the parts of an earlier upload) into a
// temporary file and returns that file's name, hash and size.
func (s *Server) receive(w http.ResponseWriter, r *http.Request) (string, string, int64, error) {
	q := r.URL.Query()
	tmp, err := os.CreateTemp(filepath.Join(s.dir, "uploads"), "in-*")
	if err != nil {
		return "", "", 0, err
	}
	defer tmp.Close()
	fail := func(err error) (string, string, int64, error) {
		os.Remove(tmp.Name())
		return "", "", 0, err
	}
	h := sha256.New()
	out := io.MultiWriter(tmp, h)
	var size int64
	if id := q.Get("upload"); id != "" {
		parts, err := strconv.Atoi(q.Get("parts"))
		if !proto.UploadIDRe.MatchString(id) || err != nil || parts < 1 || parts > 4096 {
			return fail(errors.New("bad upload"))
		}
		dir := filepath.Join(s.dir, "uploads", id)
		defer os.RemoveAll(dir)
		for i := 0; i < parts; i++ {
			p, err := os.Open(filepath.Join(dir, strconv.Itoa(i)))
			if err != nil {
				return fail(fmt.Errorf("missing part %d", i))
			}
			n, err := io.Copy(out, p)
			p.Close()
			if err != nil {
				return fail(err)
			}
			size += n
		}
	} else {
		n, err := io.Copy(out, http.MaxBytesReader(w, r.Body, maxFileSize))
		if err != nil {
			return fail(err)
		}
		size = n
	}
	sha := hex.EncodeToString(h.Sum(nil))
	if want := q.Get("sha"); want != "" && want != sha {
		return fail(errors.New("content does not match the given sha"))
	}
	return tmp.Name(), sha, size, nil
}

// canonical returns the stored spelling of a path, so "Art/x.png" and "art/X.png" stay one
// file on every operating system.
func (s *Server) canonical(p string) string {
	if _, ok := s.state.Files[p]; ok {
		return p
	}
	for k := range s.state.Files {
		if strings.EqualFold(k, p) {
			return k
		}
	}
	return p
}

// commit applies one change under the lock, saves it and wakes waiting clients.
func (s *Server) commit(p string, e *proto.Entry, by string) (proto.Entry, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p = s.canonical(p)
	old, had := s.state.Files[p]
	if e == nil && !had || e != nil && had && old.Sha == e.Sha {
		return old, s.state.Rev, nil // nothing to change
	}
	s.state.Rev++
	now := time.Now().UTC().Format(time.RFC3339)
	rec := map[string]any{"rev": s.state.Rev, "time": now, "by": by, "path": p}
	var out proto.Entry
	if e == nil {
		delete(s.state.Files, p)
		rec["deleted"], rec["was"] = true, old.Sha
	} else {
		out = proto.Entry{Sha: e.Sha, Size: e.Size, Rev: s.state.Rev, By: by, Time: now}
		s.state.Files[p] = out
		rec["sha"], rec["size"] = e.Sha, e.Size
		if had {
			rec["was"] = old.Sha
		}
	}
	if err := s.save(rec); err != nil {
		return out, s.state.Rev, err
	}
	close(s.changed)
	s.changed = make(chan struct{})
	return out, s.state.Rev, nil
}

func (s *Server) save(rec map[string]any) error {
	if line, err := json.Marshal(rec); err == nil {
		if f, err := os.OpenFile(filepath.Join(s.dir, "history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			f.Write(append(line, '\n'))
			f.Close()
		}
	}
	return writeFileAtomic(filepath.Join(s.dir, "assets.json"), s.state)
}

func writeFileAtomic(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(name+".new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}

type fileReply struct {
	Rev   int64       `json:"rev"`
	Path  string      `json:"path"`
	Entry proto.Entry `json:"entry"`
}

func (s *Server) putFile(w http.ResponseWriter, r *http.Request) {
	p, err := proto.CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tmp, sha, size, err := s.receive(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, "blobs", sha)); err != nil {
		os.Remove(tmp)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	by := r.URL.Query().Get("by")
	e, rev, err := s.commit(p, &proto.Entry{Sha: sha, Size: size}, by)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("put %s (%d bytes) by %s -> rev %d", p, size, by, rev)
	writeJSON(w, fileReply{Rev: rev, Path: p, Entry: e})
}

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	p, err := proto.CleanPath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	by := r.URL.Query().Get("by")
	_, rev, err := s.commit(p, nil, by)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("delete %s by %s -> rev %d", p, by, rev)
	writeJSON(w, fileReply{Rev: rev, Path: p})
}

func (s *Server) buildDir(w http.ResponseWriter, r *http.Request) (string, bool) {
	pf := r.PathValue("platform")
	if !proto.ValidPlatform(pf) {
		http.Error(w, "unknown platform", http.StatusBadRequest)
		return "", false
	}
	return filepath.Join(s.dir, "builds", pf), true
}

func (s *Server) getBuild(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.buildDir(w, r)
	if !ok {
		return
	}
	b, err := os.ReadFile(filepath.Join(dir, "current.json"))
	if err != nil {
		http.Error(w, "no build published", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func (s *Server) downloadBuild(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.buildDir(w, r)
	if !ok {
		return
	}
	v := r.URL.Query().Get("version")
	if !proto.VersionRe.MatchString(v) {
		http.Error(w, "bad version", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, filepath.Join(dir, v+".zip")) // handles Range, so downloads can resume
}

func (s *Server) publishBuild(w http.ResponseWriter, r *http.Request) {
	dir, ok := s.buildDir(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	v, exe := q.Get("version"), q.Get("exe")
	if !proto.VersionRe.MatchString(v) || exe == "" || q.Get("sha") == "" {
		http.Error(w, "version, exe and sha are required", http.StatusBadRequest)
		return
	}
	tmp, sha, size, err := s.receive(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(dir, 0o755); err == nil {
		err = os.Rename(tmp, filepath.Join(dir, v+".zip"))
	}
	if err != nil {
		os.Remove(tmp)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	b := proto.Build{Platform: r.PathValue("platform"), Version: v, Sha: sha, Size: size, Exe: exe,
		Time: time.Now().UTC().Format(time.RFC3339)}
	s.mu.Lock()
	err = writeFileAtomic(filepath.Join(dir, "current.json"), b)
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("published %s build %s (%d bytes)", b.Platform, v, size)
	writeJSON(w, b)
}
