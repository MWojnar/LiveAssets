// Package client is what the launcher does: talk to the server, keep a folder in sync with
// it, and install the current build.
package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MWojnar/LiveAssets/internal/proto"
)

// API is a connection to one server.
type API struct {
	Base  string // https://host
	Token string
	Name  string // who this is, recorded with each change
	hc    *http.Client
}

func NewAPI(base, token, name string) *API {
	return &API{Base: strings.TrimRight(base, "/"), Token: token, Name: name, hc: &http.Client{}}
}

// do sends one request. A reply outside 2xx becomes an error carrying the server's message.
func (a *API) do(ctx context.Context, method, path string, q url.Values, body io.Reader, size int64, hdr map[string]string) (*http.Response, error) {
	u := a.Base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode, Msg: strings.TrimSpace(string(msg))}
	}
	return resp, nil
}

type StatusError struct {
	Code int
	Msg  string
}

func (e *StatusError) Error() string { return fmt.Sprintf("server said %d: %s", e.Code, e.Msg) }

func (a *API) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	resp, err := a.do(ctx, "GET", path, q, nil, 0, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

// Assets fetches the manifest. With wait > 0 the server answers only once its revision
// differs from since, or after wait seconds.
func (a *API) Assets(ctx context.Context, since int64, wait int) (*proto.Manifest, error) {
	q := url.Values{}
	if wait > 0 {
		q.Set("since", strconv.FormatInt(since, 10))
		q.Set("wait", strconv.Itoa(wait))
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(wait+30)*time.Second)
	defer cancel()
	var m proto.Manifest
	if err := a.getJSON(ctx, "/api/assets", q, &m); err != nil {
		return nil, err
	}
	if m.Files == nil {
		m.Files = map[string]proto.Entry{}
	}
	return &m, nil
}

// sendFile sends a file's content with the given request, in parts when it is large.
func (a *API) sendFile(ctx context.Context, method, path string, q url.Values, name string, out any) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	var body io.Reader = f
	size := st.Size()
	if size > proto.PartSize {
		b := make([]byte, 16)
		rand.Read(b)
		id := hex.EncodeToString(b)
		parts := 0
		for off := int64(0); off < size; off += proto.PartSize {
			n := min(proto.PartSize, size-off)
			pq := url.Values{"n": {strconv.Itoa(parts)}}
			resp, err := a.do(ctx, "PUT", "/api/upload/"+id, pq, io.NewSectionReader(f, off, n), n, nil)
			if err != nil {
				return err
			}
			resp.Body.Close()
			parts++
		}
		q.Set("upload", id)
		q.Set("parts", strconv.Itoa(parts))
		body, size = nil, 0
	}
	resp, err := a.do(ctx, method, path, q, body, size, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

type fileReply struct {
	Rev   int64       `json:"rev"`
	Path  string      `json:"path"`
	Entry proto.Entry `json:"entry"`
}

func (a *API) putFile(ctx context.Context, path, sha, name string) (*fileReply, error) {
	var r fileReply
	q := url.Values{"path": {path}, "sha": {sha}, "by": {a.Name}}
	return &r, a.sendFile(ctx, "PUT", "/api/file", q, name, &r)
}

func (a *API) deleteFile(ctx context.Context, path string) (*fileReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := a.do(ctx, "DELETE", "/api/file", url.Values{"path": {path}, "by": {a.Name}}, nil, 0, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r fileReply
	return &r, json.NewDecoder(resp.Body).Decode(&r)
}
