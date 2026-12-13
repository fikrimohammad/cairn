// Package github reads cairn's releases through the GitHub REST API: the latest release or one by tag, and an
// asset's bytes. It never logs, and its errors never carry the token.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrAuth is returned, wrapped, for a 401 or 403: the token is missing, expired or lacks access to the repo.
var ErrAuth = errors.New("github auth")

// ErrNotFound is returned, wrapped, when the repo has no such release.
var ErrNotFound = errors.New("github release not found")

// Client reads one repo's releases with one token.
type Client struct {
	api   string
	repo  string
	token string
	http  *http.Client
}

// Release is a published release and its assets.
type Release struct {
	Tag         string    `json:"tag_name"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"assets"`
}

// Asset is one file attached to a release.
type Asset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// New returns a client for repo ("owner/name"). An empty apiBase means https://api.github.com; a nil hc uses a
// client with a 2-minute timeout.
func New(apiBase, repo, token string, hc *http.Client) *Client {
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	return &Client{api: strings.TrimRight(apiBase, "/"), repo: repo, token: token, http: hc}
}

// Latest returns the repo's latest published release.
func (c *Client) Latest(ctx context.Context) (Release, error) {
	var r Release
	err := c.getJSON(ctx, "latest release", "/repos/"+c.repo+"/releases/latest", &r)
	return r, err
}

// ByTag returns the release for tag.
func (c *Client) ByTag(ctx context.Context, tag string) (Release, error) {
	var r Release
	err := c.getJSON(ctx, "release "+tag, "/repos/"+c.repo+"/releases/tags/"+url.PathEscape(tag), &r)
	return r, err
}

// Asset returns the release's asset named name.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

// Download writes an asset's bytes to w, refusing more than limit bytes. GitHub answers with a redirect to its
// storage host; the redirect is followed by hand with a fresh request that carries no token, so the token never
// leaves the API host whatever the storage host is.
func (c *Client) Download(ctx context.Context, a Asset, w io.Writer, limit int64) error {
	op := "download " + a.Name
	noFollow := *c.http
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.get(ctx, &noFollow, op, "/repos/"+c.repo+"/releases/assets/"+strconv.FormatInt(a.ID, 10), "application/octet-stream")
	if err != nil {
		return err
	}
	if loc := resp.Header.Get("Location"); resp.StatusCode >= 300 && resp.StatusCode <= 399 && loc != "" {
		_ = resp.Body.Close()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
		if err != nil {
			return fmt.Errorf("github %s: %w", op, err)
		}
		req.Header.Set("User-Agent", "cairn")
		if resp, err = c.http.Do(req); err != nil {
			return fmt.Errorf("github %s: storage: %w", op, err)
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			_ = resp.Body.Close()
			return fmt.Errorf("github %s: storage: HTTP %d", op, resp.StatusCode)
		}
	}
	defer func() { _ = resp.Body.Close() }()
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fmt.Errorf("github %s: %w", op, err)
	}
	if n > limit {
		return fmt.Errorf("github %s: larger than %d bytes", op, limit)
	}
	return nil
}

func (c *Client) getJSON(ctx context.Context, op, path string, out any) error {
	resp, err := c.get(ctx, c.http, op, path, "application/vnd.github+json")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("github %s: decode: %w", op, err)
	}
	return nil
}

// get sends an authenticated GET with hc and returns a 2xx or 3xx response; the caller closes its body.
func (c *Client) get(ctx context.Context, hc *http.Client, op, path, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+path, nil)
	if err != nil {
		return nil, fmt.Errorf("github %s: %w", op, err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "cairn")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		msg := err.Error()
		if c.token != "" {
			msg = strings.ReplaceAll(msg, c.token, "[redacted]")
		}
		return nil, fmt.Errorf("github %s: %s", op, msg)
	}
	if resp.StatusCode >= 200 && resp.StatusCode <= 399 {
		return resp, nil
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("github %s: HTTP %d: %w", op, resp.StatusCode, ErrAuth)
	case http.StatusNotFound:
		return nil, fmt.Errorf("github %s: %w", op, ErrNotFound)
	default:
		return nil, fmt.Errorf("github %s: HTTP %d", op, resp.StatusCode)
	}
}
