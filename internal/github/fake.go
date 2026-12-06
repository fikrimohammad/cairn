package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Fake is an in-memory GitHub releases API for tests. Asset downloads redirect to a second server, as GitHub
// redirects to its storage host, so tests can check that the token never reaches it.
type Fake struct {
	URL string

	api     *httptest.Server
	storage *httptest.Server
	repo    string
	token   string

	mu        sync.Mutex
	tags      []string                     // publish order; the last is the latest
	assets    map[string]map[string][]byte // tag → asset name → bytes
	downloads int
	leaked    bool // the storage server saw an Authorization header
}

// NewFake serves repo's releases to requests carrying token.
func NewFake(repo, token string) *Fake {
	f := &Fake{repo: repo, token: token, assets: map[string]map[string][]byte{}}
	f.storage = httptest.NewServer(http.HandlerFunc(f.serveStorage))
	f.api = httptest.NewServer(http.HandlerFunc(f.serveAPI))
	f.URL = f.api.URL
	return f
}

// Close stops both servers.
func (f *Fake) Close() {
	f.api.Close()
	f.storage.Close()
}

// Publish adds a release; it becomes the latest.
func (f *Fake) Publish(tag string, assets map[string][]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tags = append(f.tags, tag)
	f.assets[tag] = assets
}

// SetToken changes the token the fake accepts, for example to simulate an expired one.
func (f *Fake) SetToken(token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.token = token
}

// Downloads counts asset downloads served.
func (f *Fake) Downloads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.downloads
}

// TokenLeaked reports whether the storage host ever received an Authorization header.
func (f *Fake) TokenLeaked() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.leaked
}

func (f *Fake) serveAPI(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	prefix := "/repos/" + f.repo + "/releases/"
	rest, ok := strings.CutPrefix(r.URL.Path, prefix)
	switch {
	case !ok:
		w.WriteHeader(http.StatusNotFound)
	case rest == "latest":
		if len(f.tags) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.writeRelease(w, f.tags[len(f.tags)-1])
	case strings.HasPrefix(rest, "tags/"):
		tag := strings.TrimPrefix(rest, "tags/")
		if !slices.Contains(f.tags, tag) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.writeRelease(w, tag)
	case strings.HasPrefix(rest, "assets/"):
		tag, name, found := f.assetByID(strings.TrimPrefix(rest, "assets/"))
		if !found || r.Header.Get("Accept") != "application/octet-stream" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		http.Redirect(w, r, f.storage.URL+"/"+tag+"/"+name, http.StatusFound)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *Fake) serveStorage(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "" {
		f.leaked = true
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if len(parts) != 2 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, ok := f.assets[parts[0]][parts[1]]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	f.downloads++
	_, _ = w.Write(data)
}

func (f *Fake) writeRelease(w http.ResponseWriter, tag string) {
	rel := Release{Tag: tag}
	names := make([]string, 0, len(f.assets[tag]))
	for name := range f.assets[tag] {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		rel.Assets = append(rel.Assets, Asset{ID: f.assetID(tag, name), Name: name, Size: int64(len(f.assets[tag][name]))})
	}
	b, err := json.Marshal(rel)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

// assetID numbers assets by release order and name order, starting at 1.
func (f *Fake) assetID(tag, name string) int64 {
	var id int64
	for _, t := range f.tags {
		names := make([]string, 0, len(f.assets[t]))
		for n := range f.assets[t] {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			id++
			if t == tag && n == name {
				return id
			}
		}
	}
	return 0
}

func (f *Fake) assetByID(s string) (tag, name string, found bool) {
	want, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return "", "", false
	}
	for _, t := range f.tags {
		for n := range f.assets[t] {
			if f.assetID(t, n) == want {
				return t, n, true
			}
		}
	}
	return "", "", false
}
