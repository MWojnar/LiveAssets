// Package proto holds what the server and the launcher share: wire types and path rules.
package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

// Entry is one file in the shared asset folder.
type Entry struct {
	Sha  string `json:"sha"`
	Size int64  `json:"size"`
	Rev  int64  `json:"rev"`
	By   string `json:"by,omitempty"`
	Time string `json:"time,omitempty"`
}

// Manifest is the whole shared folder at one revision. Paths use forward slashes.
type Manifest struct {
	Rev   int64            `json:"rev"`
	Files map[string]Entry `json:"files"`
}

// Build describes the published build for one platform.
type Build struct {
	Platform string `json:"platform"`
	Version  string `json:"version"`
	Sha      string `json:"sha"`
	Size     int64  `json:"size"`
	Exe      string `json:"exe"` // path inside the zip of the program (or .app) to start
	Time     string `json:"time,omitempty"`
}

// PartSize is the largest request body either side sends, to stay under proxy upload limits.
const PartSize = 48 << 20

var (
	ShaRe      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	UploadIDRe = regexp.MustCompile(`^[0-9a-f]{16,64}$`)
	VersionRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

func ValidPlatform(p string) bool { return p == "windows" || p == "macos" || p == "linux" }

// Ignored reports whether a file or folder name never syncs (hidden, temporary and OS litter).
func Ignored(name string) bool {
	l := strings.ToLower(name)
	return name == "" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~") ||
		strings.HasSuffix(name, "~") || strings.HasSuffix(l, ".tmp") || strings.HasSuffix(l, ".part") ||
		strings.HasSuffix(l, ".crdownload") || l == "thumbs.db" || l == "desktop.ini"
}

// CleanPath validates a relative slash path and returns its canonical form.
func CleanPath(p string) (string, error) {
	p = strings.ReplaceAll(p, `\`, "/")
	if p == "" || strings.HasPrefix(p, "/") || len(p) > 400 {
		return "", errors.New("bad path")
	}
	c := path.Clean(p)
	if c != p || c == "." {
		return "", errors.New("bad path")
	}
	for _, seg := range strings.Split(c, "/") {
		if seg == ".." || Ignored(seg) || strings.ContainsAny(seg, `:*?"<>|`) ||
			strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return "", errors.New("bad path")
		}
		for _, r := range seg {
			if r < 0x20 || r == 0x7f {
				return "", errors.New("bad path")
			}
		}
	}
	return c, nil
}

// HashFile returns the SHA-256 of a file in hex, and its size.
func HashFile(name string) (string, int64, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
