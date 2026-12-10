package githubapp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const instToken = "ghs_installation_token_for_tests"

// fakeGitHub checks the App JWT, issues an installation token, and serves the bot's repo calls.
type fakeGitHub struct {
	t          *testing.T
	pub        *rsa.PublicKey
	appID      int64
	conclusion string   // of the "validate" check run
	extra      []string // conclusions of more "validate" runs on the same commit ("" = still running)
	tags       []string // existing tag refs
	mu         sync.Mutex
	calls      []string
	bodies     map[string]map[string]any
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := r.Method + " " + r.URL.Path
	f.calls = append(f.calls, call)
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	f.bodies[call] = body
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if strings.HasPrefix(r.URL.Path, "/app/") || strings.HasSuffix(r.URL.Path, "/installation") {
		if err := f.checkJWT(auth); err != nil {
			reply(http.StatusUnauthorized, map[string]string{"message": err.Error()})
			return
		}
	} else if auth != instToken {
		reply(http.StatusUnauthorized, map[string]string{"message": "Bad credentials"})
		return
	}
	switch {
	case call == "GET /repos/owner/knowledge/installation":
		reply(http.StatusOK, map[string]int64{"id": 42})
	case call == "POST /app/installations/42/access_tokens":
		reply(http.StatusCreated, map[string]string{"token": instToken, "expires_at": "2026-12-06T10:00:00Z"})
	case call == "POST /repos/owner/knowledge/issues/7/comments", call == "POST /repos/owner/knowledge/issues/7/labels",
		call == "POST /repos/owner/knowledge/git/refs":
		reply(http.StatusCreated, map[string]string{})
	case call == "POST /repos/owner/knowledge/pulls":
		reply(http.StatusCreated, map[string]any{"number": 7, "html_url": "https://github.com/owner/knowledge/pull/7",
			"head": map[string]string{"sha": "abc123", "ref": "promotion/2026-12-06"}})
	case call == "GET /repos/owner/knowledge/commits/abc123/check-runs":
		if r.URL.Query().Get("check_name") != "validate" || f.conclusion == "" {
			reply(http.StatusOK, map[string]any{"check_runs": []any(nil)})
			return
		}
		runs := []map[string]string{{"status": "completed", "conclusion": f.conclusion}}
		for _, c := range f.extra {
			status := "completed"
			if c == "" {
				status = "in_progress"
			}
			runs = append(runs, map[string]string{"status": status, "conclusion": c})
		}
		reply(http.StatusOK, map[string]any{"check_runs": runs})
	case call == "PUT /repos/owner/knowledge/pulls/7/merge":
		reply(http.StatusOK, map[string]any{"merged": true, "sha": "merge777"})
	case call == "GET /repos/owner/knowledge/pulls/7":
		reply(http.StatusOK, map[string]any{"number": 7, "head": map[string]string{"sha": "routed456", "ref": "promotion/x"}})
	case call == "GET /repos/owner/knowledge/git/ref/heads/main":
		reply(http.StatusOK, map[string]any{"object": map[string]string{"sha": "main000"}})
	case call == "GET /repos/owner/knowledge/git/commits/main000":
		reply(http.StatusOK, map[string]any{"tree": map[string]string{"sha": "tree000"}})
	case call == "POST /repos/owner/knowledge/git/trees":
		reply(http.StatusCreated, map[string]string{"sha": "tree111"})
	case call == "POST /repos/owner/knowledge/git/commits":
		reply(http.StatusCreated, map[string]string{"sha": "commit111"})
	case strings.HasPrefix(call, "GET /repos/owner/knowledge/git/matching-refs/tags/"):
		var refs []map[string]string
		for _, t := range f.tags {
			if strings.HasPrefix(t, strings.TrimPrefix(r.URL.Path, "/repos/owner/knowledge/git/matching-refs/")) {
				refs = append(refs, map[string]string{"ref": "refs/" + t})
			}
		}
		reply(http.StatusOK, refs)
	default:
		reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
	}
}

// checkJWT verifies the RS256 signature and the claims GitHub requires.
func (f *fakeGitHub) checkJWT(tok string) error {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return errors.New("not a JWT")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(f.pub, crypto.SHA256, sum[:], sig); err != nil {
		return errors.New("bad signature")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		Iat int64 `json:"iat"`
		Exp int64 `json:"exp"`
		Iss int64 `json:"iss"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	if c.Iss != f.appID || c.Exp-c.Iat > 600 || c.Exp <= time.Now().Unix() {
		return errors.New("bad claims")
	}
	return nil
}

func setup(t *testing.T) (*App, *fakeGitHub, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeGitHub{t: t, pub: &key.PublicKey, appID: 123456, bodies: map[string]map[string]any{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return New(123456, key, srv.URL, nil), f, key
}

func TestParseKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pkcs8 := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	for name, data := range map[string][]byte{"PKCS#1": pkcs1, "PKCS#8": pkcs8} {
		if k, err := ParseKey(data); err != nil || !k.Equal(key) {
			t.Errorf("ParseKey(%s) = %v", name, err)
		}
	}
	if _, err := ParseKey([]byte("not a key")); err == nil {
		t.Error("ParseKey accepted garbage")
	}
}

func TestInstallationTokenAndRepoCalls(t *testing.T) {
	app, f, _ := setup(t)
	ctx := t.Context()
	tok, err := app.InstallationToken(ctx, "owner/knowledge")
	if err != nil || tok.Value != instToken || tok.ExpiresAt.IsZero() {
		t.Fatalf("InstallationToken() = %+v, %v", tok, err)
	}
	repo := app.Repo("owner/knowledge", tok)
	pr, err := repo.CreatePullRequest(ctx, "Promotion 2026-12-06", "promotion/2026-12-06", "main", "body")
	if err != nil || pr.Number != 7 || pr.Head.SHA != "abc123" {
		t.Fatalf("CreatePullRequest() = %+v, %v", pr, err)
	}
	if err := repo.AddLabels(ctx, 7, "proposals", "auto"); err != nil {
		t.Errorf("AddLabels() = %v", err)
	}
	if err := repo.Comment(ctx, 7, "Routed: PLT7 accepted."); err != nil {
		t.Errorf("Comment() = %v", err)
	}
	if got := f.bodies["POST /repos/owner/knowledge/issues/7/comments"]["body"]; got != "Routed: PLT7 accepted." {
		t.Errorf("comment body = %v", got)
	}
	if err := repo.CreateTag(ctx, "v2026.12.06", "abc123"); err != nil {
		t.Errorf("CreateTag() = %v", err)
	}
	if got := f.bodies["POST /repos/owner/knowledge/git/refs"]["ref"]; got != "refs/tags/v2026.12.06" {
		t.Errorf("tag ref = %v", got)
	}
}

func TestMergeIfGreen(t *testing.T) {
	app, f, _ := setup(t)
	ctx := t.Context()
	repo := app.Repo("owner/knowledge", Token{Value: instToken})
	pr := PullRequest{Number: 7}
	pr.Head.SHA = "abc123"

	for _, c := range []string{"", "failure"} { // pending, then red: never merged
		f.conclusion = c
		if _, err := repo.MergeIfGreen(ctx, pr, "validate", "Promotion (#7)"); err == nil {
			t.Errorf("merged with validate = %q", c)
		}
	}
	for _, call := range f.calls {
		if strings.HasSuffix(call, "/merge") {
			t.Fatal("a merge was requested before validate succeeded")
		}
	}
	f.conclusion = "success"
	for _, extra := range []string{"", "failure"} { // a second run still going, or red: never merged
		f.extra = []string{extra}
		if _, err := repo.MergeIfGreen(ctx, pr, "validate", "Promotion (#7)"); err == nil {
			t.Errorf("merged with a second validate run %q", extra)
		}
	}
	f.extra = []string{"success"}
	if sha, err := repo.MergeIfGreen(ctx, pr, "validate", "Promotion (#7)"); err != nil || sha != "merge777" {
		t.Fatalf("MergeIfGreen() on green = %q, %v", sha, err)
	}
	if b := f.bodies["PUT /repos/owner/knowledge/pulls/7/merge"]; b["sha"] != "abc123" || b["merge_method"] != "squash" {
		t.Errorf("merge body = %v, want the checked head sha and squash", b)
	}
	if c, err := repo.WaitForCheck(ctx, "abc123", "validate", time.Millisecond); err != nil || c != "success" {
		t.Errorf("WaitForCheck() = %q, %v", c, err)
	}
}

func TestCommitFilesAndTags(t *testing.T) {
	app, f, _ := setup(t)
	ctx := t.Context()
	repo := app.Repo("owner/knowledge", Token{Value: instToken})
	base, err := repo.Ref(ctx, "main")
	if err != nil || base != "main000" {
		t.Fatalf("Ref() = %q, %v", base, err)
	}
	sha, err := repo.CommitFiles(ctx, "promotion/2026-12-14-auto", base, "Promotion", map[string]string{"proposals/b.md": "B", "proposals/a.md": "A"})
	if err != nil || sha != "commit111" {
		t.Fatalf("CommitFiles() = %q, %v", sha, err)
	}
	tree := f.bodies["POST /repos/owner/knowledge/git/trees"]
	entries, _ := tree["tree"].([]any)
	if tree["base_tree"] != "tree000" || len(entries) != 2 || entries[0].(map[string]any)["path"] != "proposals/a.md" {
		t.Errorf("tree = %v", tree)
	}
	if c := f.bodies["POST /repos/owner/knowledge/git/commits"]; c["tree"] != "tree111" || c["parents"].([]any)[0] != "main000" {
		t.Errorf("commit = %v", c)
	}
	if b := f.bodies["POST /repos/owner/knowledge/git/refs"]; b["ref"] != "refs/heads/promotion/2026-12-14-auto" || b["sha"] != "commit111" {
		t.Errorf("branch = %v", b)
	}
	if pr, err := repo.PullRequest(ctx, 7); err != nil || pr.Head.SHA != "routed456" {
		t.Errorf("PullRequest() = %+v, %v", pr, err)
	}
	day := time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		tags []string
		want string
	}{
		{nil, "v2026.12.14"},
		{[]string{"tags/v2026.12.13", "tags/v2026.12.14"}, "v2026.12.14.1"},
		{[]string{"tags/v2026.12.14", "tags/v2026.12.14.1", "tags/v2026.12.14.3"}, "v2026.12.14.4"},
	} {
		f.tags = tt.tags
		if got, err := repo.NextTag(ctx, day); err != nil || got != tt.want {
			t.Errorf("NextTag() with %v = %q, %v; want %q", tt.tags, got, err, tt.want)
		}
	}
}

func TestErrorsNeverCarrySecrets(t *testing.T) {
	app, _, key := setup(t)
	ctx := t.Context()
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	wrong := New(123456, other, app.api, nil) // a key GitHub doesn't know
	_, err := wrong.InstallationToken(ctx, "owner/knowledge")
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusUnauthorized {
		t.Errorf("wrong key: err = %v, want a 401", err)
	}
	repo := app.Repo("owner/knowledge", Token{Value: "ghs_stale"})
	err = repo.Comment(ctx, 7, "x")
	if err == nil || strings.Contains(err.Error(), "ghs_stale") {
		t.Errorf("stale token: err = %v, want a 401 without the token", err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	if strings.Contains(err.Error(), pemKey[40:80]) {
		t.Error("an error carries key material")
	}
}
