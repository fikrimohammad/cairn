package github

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

const (
	repo  = "owner/cairn"
	token = "github_pat_test0123456789"
)

func setup(t *testing.T) (*Fake, *Client) {
	t.Helper()
	f := NewFake(repo, token)
	t.Cleanup(f.Close)
	return f, New(f.URL, repo, token, nil)
}

func TestLatestByTagAndDownload(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)
	f.Publish("v2026.12.04", map[string][]byte{"bundle-v2026.12.04.tar.gz": []byte("first"), "bundle-v2026.12.04.tar.gz.sha256": []byte("sum1")})
	f.Publish("v2026.12.05", map[string][]byte{"bundle-v2026.12.05.tar.gz": []byte("second")})

	rel, err := c.Latest(ctx)
	if err != nil || rel.Tag != "v2026.12.05" {
		t.Fatalf("Latest() = %+v, %v; want v2026.12.05", rel, err)
	}
	old, err := c.ByTag(ctx, "v2026.12.04")
	if err != nil || len(old.Assets) != 2 {
		t.Fatalf("ByTag() = %+v, %v; want 2 assets", old, err)
	}
	a, ok := old.Asset("bundle-v2026.12.04.tar.gz")
	if !ok {
		t.Fatalf("Asset() not found in %+v", old.Assets)
	}
	var buf bytes.Buffer
	if err := c.Download(ctx, a, &buf, 1<<20); err != nil || buf.String() != "first" {
		t.Fatalf("Download() = %q, %v", buf.String(), err)
	}
	if f.TokenLeaked() {
		t.Error("the storage host received the Authorization header")
	}
	if f.Downloads() != 1 {
		t.Errorf("Downloads() = %d, want 1", f.Downloads())
	}
}

func TestDownloadLimit(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)
	f.Publish("v1", map[string][]byte{"big": bytes.Repeat([]byte("x"), 100)})
	rel, _ := c.Latest(ctx)
	a, _ := rel.Asset("big")
	if err := c.Download(ctx, a, &bytes.Buffer{}, 99); err == nil || !strings.Contains(err.Error(), "larger than 99 bytes") {
		t.Errorf("Download() over the limit = %v", err)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)

	if _, err := c.Latest(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("Latest() with no release = %v, want ErrNotFound", err)
	}
	f.Publish("v1", nil)
	if _, err := c.ByTag(ctx, "v9"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ByTag(missing) = %v, want ErrNotFound", err)
	}

	f.SetToken("a-newer-token") // ours has expired
	_, err := c.Latest(ctx)
	if !errors.Is(err, ErrAuth) || !strings.Contains(err.Error(), "github auth") {
		t.Errorf("expired token: err = %v, want ErrAuth", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("error leaks the token: %v", err)
	}

	f.Close()
	if _, err := c.Latest(ctx); err == nil || strings.Contains(err.Error(), token) {
		t.Errorf("closed server: err = %v, want an error without the token", err)
	}
}
