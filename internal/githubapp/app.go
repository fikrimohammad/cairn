// Package githubapp authenticates as a GitHub App (an RS256 JWT exchanged for an installation token) and makes the
// few REST calls cairn's bot needs. It never logs, and its errors never carry the key or a token.
package githubapp

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// App is one GitHub App, identified by its App ID and private key.
type App struct {
	ID   int64
	key  *rsa.PrivateKey
	api  string
	http *http.Client
	now  func() time.Time
}

// New returns an App. apiBase empty means https://api.github.com; a nil hc uses a client with a 1-minute timeout.
func New(id int64, key *rsa.PrivateKey, apiBase string, hc *http.Client) *App {
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	if hc == nil {
		hc = &http.Client{Timeout: time.Minute}
	}
	return &App{ID: id, key: key, api: strings.TrimRight(apiBase, "/"), http: hc, now: time.Now}
}

// ParseKey reads the App's private key: the PKCS#1 PEM GitHub downloads, or PKCS#8.
func ParseKey(pemBytes []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("githubapp: no PEM block in the key")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("githubapp: the key is neither PKCS#1 nor PKCS#8 RSA")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("githubapp: the key is not an RSA key")
	}
	return rk, nil
}

// JWT returns a token that authenticates as the App itself, valid for 9 minutes (GitHub allows at most 10) and
// backdated 60 seconds against clock drift.
func (a *App) JWT() (string, error) {
	now := a.now()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]int64{"iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.ID})
	if err != nil {
		return "", err
	}
	signing := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("githubapp: sign: %w", err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// Token is an installation access token and when it expires (about an hour after it is issued).
type Token struct {
	Value     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// InstallationToken finds the App's installation on repo ("owner/name") and returns a token for it.
func (a *App) InstallationToken(ctx context.Context, repo string) (Token, error) {
	jwt, err := a.JWT()
	if err != nil {
		return Token{}, err
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	if err := a.do(ctx, jwt, "installation", http.MethodGet, "/repos/"+repo+"/installation", nil, &inst); err != nil {
		return Token{}, err
	}
	var t Token
	err = a.do(ctx, jwt, "installation token", http.MethodPost, fmt.Sprintf("/app/installations/%d/access_tokens", inst.ID), nil, &t)
	return t, err
}

// do sends one request authenticated with bearer and decodes a 2xx JSON answer into out.
func (a *App) do(ctx context.Context, bearer, op, method, path string, in, out any) error {
	return call(ctx, a.http, a.api, bearer, op, method, path, in, out)
}

// StatusError is a non-2xx answer. Body is the start of the response body, never the request.
type StatusError struct {
	Op     string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("github %s: HTTP %d: %s", e.Op, e.Status, e.Body)
}

func call(ctx context.Context, hc *http.Client, api, bearer, op, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("github %s: encode: %w", op, err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, api+path, body)
	if err != nil {
		return fmt.Errorf("github %s: %w", op, err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "cairn")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("github %s: %s", op, strings.ReplaceAll(err.Error(), bearer, "[redacted]"))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return &StatusError{Op: op, Status: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("github %s: decode: %w", op, err)
	}
	return nil
}
