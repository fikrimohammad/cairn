package releasesync

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fikrimohammad/cairn/internal/github"
	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/knowledge"
)

const (
	key   = "tenant-key-for-tests"
	token = "github_pat_for_tests"
	repo  = "owner/cairn"
)

// tree is a small knowledge repo: company rules, one team, two projects.
func tree() fstest.MapFS {
	return fstest.MapFS{
		"company/knowledge-precedence.md": {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n- KP1. Specific wins.\n- KP2. Memory is advisory.\n")},
		"teams/backend/go.md":             {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n- BE1. Skip without env.\n")},
		"projects/api/project.md":         {Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nteams: [backend]\nrepos: [owner/api]\n---\n")},
		"projects/web/project.md":         {Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nteams: [backend]\nrepos: [owner/web]\n---\n")},
	}
}

// bundle builds a release's two assets from fsys.
func bundle(t *testing.T, fsys fstest.MapFS, tag string) map[string][]byte {
	t.Helper()
	tr, err := knowledge.LoadTree(fsys)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := tr.Bundle(tag, "c0ffee")
	if err != nil {
		t.Fatal(err)
	}
	return assets(tag, data)
}

func assets(tag string, tarball []byte) map[string][]byte {
	sum := sha256.Sum256(tarball)
	name := "bundle-" + tag + ".tar.gz"
	return map[string][]byte{name: tarball, name + ".sha256": []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")}
}

type env struct {
	hs *hindsight.Fake
	gh *github.Fake
	s  *Syncer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	hs := hindsight.NewFake(key)
	gh := github.NewFake(repo, token)
	t.Cleanup(hs.Close)
	t.Cleanup(gh.Close)
	s := &Syncer{
		Hindsight: hindsight.New(hs.URL, key, nil),
		GitHub:    github.New(gh.URL, repo, token, nil),
		StateDir:  filepath.Join(t.TempDir(), "state"),
		Now:       func() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) },
	}
	// what the engineer already has: a personal memory bank and an unrelated knowledge bank
	hs.PutInstructions("claude-code", "personal instructions")
	hs.PutDocument("team-notes", "notes.md", "not cairn's")
	return &env{hs: hs, gh: gh, s: s}
}

func (e *env) sync(t *testing.T, tag string) Result {
	t.Helper()
	res, err := e.s.Sync(t.Context(), tag)
	if err != nil {
		t.Fatalf("Sync(%q) = %v", tag, err)
	}
	return res
}

// writes lists the calls that change something.
func writes(calls []string) []string {
	var out []string
	for _, c := range calls {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, c)
		}
	}
	return out
}

// assertUntouched checks the non-org banks kept their content and were never addressed directly.
func (e *env) assertUntouched(t *testing.T) {
	t.Helper()
	if text, ok := e.hs.InstructionsOf("claude-code"); !ok || text != "personal instructions" {
		t.Errorf("claude-code changed: %q, %v", text, ok)
	}
	if text, ok := e.hs.Document("team-notes", "notes.md"); !ok || text != "not cairn's" {
		t.Errorf("team-notes changed: %q, %v", text, ok)
	}
	for _, c := range e.hs.Calls() {
		if strings.Contains(c, "/claude-code") || strings.Contains(c, "/team-notes") {
			t.Errorf("a non-org bank was addressed: %s", c)
		}
	}
}

func TestFirstApplyThenUpToDate(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))

	res := e.sync(t, "")
	if res.Outcome != Applied || res.Tag != "v2026.12.04" || res.Ingested != 4 || res.Chains != 2 {
		t.Errorf("first Sync() = %+v, want applied with 4 documents and 2 chains", res)
	}
	wantBanks := []string{"org-company", "org-project-api", "org-project-web", "org-team-backend", "team-notes"}
	if got := e.hs.KnowledgeBankIDs(); !slices.Equal(got, wantBanks) {
		t.Errorf("knowledge banks = %v, want %v", got, wantBanks)
	}
	chain, ok := e.hs.InstructionsOf("org-chain-api")
	if !ok || !strings.Contains(chain, "- KP1. Specific wins.") || !strings.Contains(chain, "- BE1. Skip without env.") {
		t.Errorf("org-chain-api = %q", chain)
	}
	var a applied
	data, err := os.ReadFile(filepath.Join(e.s.StateDir, "applied.json"))
	if err != nil || json.Unmarshal(data, &a) != nil || a.Tag != "v2026.12.04" || a.Documents != 4 || a.Chains != 2 {
		t.Errorf("applied.json = %s (%v)", data, err)
	}

	e.hs.ResetCalls()
	downloads := e.gh.Downloads()
	res = e.sync(t, "")
	if res.Outcome != UpToDate {
		t.Errorf("second Sync() = %+v, want up to date", res)
	}
	if e.gh.Downloads() != downloads {
		t.Error("an up-to-date run downloaded the bundle")
	}
	if w := writes(e.hs.Calls()); len(w) != 0 {
		t.Errorf("an up-to-date run changed Hindsight: %v", w)
	}
	e.assertUntouched(t)
}

// TestRepoTags: only a project's project.md carries its repos as tags, so a reader can find a repo's project; the
// company, team and other project documents carry none (their bank is their scope). A second sync of the same
// documents finds the tags unchanged.
func TestRepoTags(t *testing.T) {
	e := newEnv(t)
	fsys := tree()
	fsys["teams/frontend/ui.md"] = &fstest.MapFile{Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n- UI1. Semantic HTML.\n")}
	fsys["projects/api/limits.md"] = &fstest.MapFile{Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n- APL1. Page size at most 100.\n")}
	e.gh.Publish("v2026.12.04", bundle(t, fsys, "v2026.12.04"))
	e.sync(t, "")

	for _, c := range []struct {
		bank, id string
		want     []string
	}{
		{"org-company", "company__knowledge-precedence.md", nil},
		{"org-team-backend", "teams__backend__go.md", nil},
		{"org-project-api", "projects__api__limits.md", nil},
		{"org-project-api", "projects__api__project.md", []string{"repo:owner/api"}},
		{"org-project-web", "projects__web__project.md", []string{"repo:owner/web"}},
	} {
		if got := e.hs.Tags(c.bank, c.id); !slices.Equal(got, c.want) {
			t.Errorf("tags of %s/%s = %v, want %v", c.bank, c.id, got, c.want)
		}
	}
	// The same documents under a new tag go through ingest again: same text, same tags, so all unchanged.
	e.gh.Publish("v2026.12.05", bundle(t, fsys, "v2026.12.05"))
	if res := e.sync(t, ""); res.Outcome != Applied || res.Ingested != 0 || res.Unchanged != 6 {
		t.Errorf("Sync() of the same documents = %+v, want 0 ingested and 6 unchanged", res)
	}
}

func TestNewReleaseRemovesWhatItDropped(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
	e.sync(t, "")

	next := tree()
	delete(next, "projects/web/project.md") // a scope and its chain go away
	next["company/extra.md"] = &fstest.MapFile{Data: []byte("---\ntier: recommended\ndecided: 2026-12-05\n---\n\n- EX1. New.\n")}
	e.gh.Publish("v2026.12.05", bundle(t, next, "v2026.12.05"))

	// Only the new document: dropping a project re-tags nothing else.
	res := e.sync(t, "")
	if res.Outcome != Applied || res.Ingested != 1 || res.Unchanged != 3 {
		t.Errorf("Sync() = %+v, want 1 ingested and 3 unchanged", res)
	}
	if slices.Contains(e.hs.KnowledgeBankIDs(), "org-project-web") {
		t.Error("the removed project's bank is still there")
	}
	if _, ok := e.hs.InstructionsOf("org-chain-web"); ok {
		t.Error("the removed project's chain bank is still there")
	}

	// a document removed from a bank that stays
	e.gh.Publish("v2026.12.06", bundle(t, tree(), "v2026.12.06"))
	e.sync(t, "")
	if got := e.hs.DocumentIDs("org-company"); !slices.Equal(got, []string{"company__knowledge-precedence.md"}) {
		t.Errorf("org-company = %v, want company__extra.md removed", got)
	}
	e.assertUntouched(t)
}

func TestDriftRepair(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
	e.sync(t, "")

	e.hs.PutInstructions("org-chain-api", "edited by hand")
	e.hs.PutDocument("org-company", "company__knowledge-precedence.md", "edited")
	e.hs.PutDocument("org-company", "company__stray.md", "stray")
	e.hs.PutDocument("org-stray", "x.md", "x")
	e.hs.PutInstructions("org-chain-stray", "x")
	e.hs.SetTags("org-project-web", "projects__web__project.md", nil) // its repo tag removed by hand

	if _, drift, err := e.s.VerifyOnly(t.Context()); err == nil || len(drift) != 6 {
		t.Errorf("VerifyOnly() = %v, %v; want 6 differences", drift, err)
	}
	res := e.sync(t, "")
	if res.Outcome != DriftRepaired {
		t.Errorf("Sync() = %+v, want drift repaired", res)
	}
	if res, _, err := e.s.VerifyOnly(t.Context()); err != nil || res.Outcome != Verified {
		t.Errorf("VerifyOnly() after repair = %+v, %v", res, err)
	}
	e.assertUntouched(t)
}

// TestStateFromAnOlderTagScheme: a release applied by a cairn that tagged differently is re-applied once, even though
// Hindsight matches what that cairn expected: once with no tags at all (scheme 0), once with the old tags (scheme 1).
func TestStateFromAnOlderTagScheme(t *testing.T) {
	for _, old := range []struct {
		scheme  int
		company []string // the tags the older cairn put on a company document
	}{{0, nil}, {1, []string{"repo:owner/api", "repo:owner/web"}}} {
		e := newEnv(t)
		e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
		e.sync(t, "")
		e.hs.SetTags("org-company", "company__knowledge-precedence.md", old.company)
		if old.scheme == 0 {
			e.hs.SetTags("org-project-api", "projects__api__project.md", nil)
		}
		path := filepath.Join(e.s.StateDir, "manifest.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var st state
		if err := json.Unmarshal(data, &st); err != nil {
			t.Fatal(err)
		}
		st.Expected.Scheme = old.scheme // what that cairn recorded: its tags matched Hindsight
		st.Expected.Tags = map[string][]string{"org-company/company__knowledge-precedence.md": old.company}
		data, _ = json.Marshal(st)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}

		if res := e.sync(t, ""); res.Outcome != DriftRepaired {
			t.Errorf("scheme %d: Sync() = %+v, want drift repaired", old.scheme, res)
		}
		if got := e.hs.Tags("org-company", "company__knowledge-precedence.md"); len(got) != 0 {
			t.Errorf("scheme %d: the company document is still tagged %v", old.scheme, got)
		}
		if got := e.hs.Tags("org-project-api", "projects__api__project.md"); !slices.Equal(got, []string{"repo:owner/api"}) {
			t.Errorf("scheme %d: project.md is tagged %v", old.scheme, got)
		}
		if res, _, err := e.s.VerifyOnly(t.Context()); err != nil || res.Outcome != Verified {
			t.Errorf("scheme %d: VerifyOnly() after repair = %+v, %v", old.scheme, res, err)
		}
	}
}

func TestBadBundlesStopBeforeHindsight(t *testing.T) {
	good := bundle(t, tree(), "v2026.12.04")["bundle-v2026.12.04.tar.gz"]
	files, err := untar(good)
	if err != nil {
		t.Fatal(err)
	}
	retar := func(change func(map[string][]byte)) []byte {
		f := maps.Clone(files)
		change(f)
		return tarGz(t, f)
	}
	editManifest := func(change func(*knowledge.Manifest)) func(map[string][]byte) {
		return func(f map[string][]byte) {
			var m knowledge.Manifest
			if err := json.Unmarshal(f["manifest.json"], &m); err != nil {
				t.Fatal(err)
			}
			change(&m)
			f["manifest.json"], _ = json.Marshal(m)
		}
	}
	tests := []struct {
		name   string
		assets map[string][]byte
		want   string
	}{
		{"tarball does not match its .sha256", func() map[string][]byte {
			a := assets("v2026.12.04", good)
			a["bundle-v2026.12.04.tar.gz"] = append(slices.Clone(good), 0)
			return a
		}(), "does not match its .sha256"},
		{"a file inside was changed", assets("v2026.12.04", retar(func(f map[string][]byte) {
			f["chains/api.md"] = []byte("tampered")
		})), "does not match its manifest checksum"},
		{"format 2", assets("v2026.12.04", retar(editManifest(func(m *knowledge.Manifest) { m.Format = 2 }))), "format 2"},
		{"a bank outside the org- prefix", assets("v2026.12.04", retar(editManifest(func(m *knowledge.Manifest) {
			m.Banks["claude-code"] = m.Banks["org-company"]
		}))), "outside the org- prefix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t)
			e.gh.Publish("v2026.12.04", tt.assets)
			e.hs.ResetCalls()
			_, err := e.s.Sync(t.Context(), "")
			var se *StepError
			if !errors.As(err, &se) || se.Step != "check" || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Sync() = %v, want a check failure mentioning %q", err, tt.want)
			}
			if calls := e.hs.Calls(); len(calls) != 0 {
				t.Errorf("Hindsight was called before the check passed: %v", calls)
			}
			if _, err := os.Stat(filepath.Join(e.s.StateDir, "applied.json")); err == nil {
				t.Error("state was recorded for a rejected bundle")
			}
		})
	}
}

func TestFailedAndInterruptedRunsConverge(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
	e.hs.FailOn("POST /v1/default/knowledge-banks/org-team-backend/ingest", http.StatusInternalServerError)

	_, err := e.s.Sync(t.Context(), "")
	var se *StepError
	if !errors.As(err, &se) || se.Step != "apply" {
		t.Fatalf("Sync() with a failing ingest = %v, want an apply failure", err)
	}
	if _, err := os.Stat(filepath.Join(e.s.StateDir, "manifest.json")); err == nil {
		t.Error("state was written although verify never passed")
	}

	e.hs.FailOn("POST /v1/default/knowledge-banks/org-team-backend/ingest", 0)
	if res := e.sync(t, ""); res.Outcome != Applied {
		t.Errorf("next Sync() = %+v, want applied", res)
	}
	if res, _, err := e.s.VerifyOnly(t.Context()); err != nil || res.Tag != "v2026.12.04" {
		t.Errorf("VerifyOnly() = %+v, %v", res, err)
	}
}

func TestExpiredToken(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
	e.gh.SetToken("a-renewed-token")
	_, err := e.s.Sync(t.Context(), "")
	var se *StepError
	if !errors.As(err, &se) || se.Step != "resolve" || !errors.Is(err, github.ErrAuth) {
		t.Errorf("Sync() = %v, want a resolve failure wrapping github.ErrAuth", err)
	}
}

func TestLockAndPinnedTag(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
	e.gh.Publish("v2026.12.05", bundle(t, tree(), "v2026.12.05"))

	unlock, ok, err := e.s.lock()
	if err != nil || !ok {
		t.Fatalf("lock() = %v, %v", ok, err)
	}
	if res, err := e.s.Sync(t.Context(), ""); err != nil || res.Outcome != Locked {
		t.Errorf("Sync() while locked = %+v, %v; want skipped", res, err)
	}
	unlock()

	if res := e.sync(t, "v2026.12.04"); res.Tag != "v2026.12.04" || res.Outcome != Applied {
		t.Errorf("Sync(--tag v2026.12.04) = %+v", res)
	}
}

func TestVerifyOnlyNeedsAState(t *testing.T) {
	e := newEnv(t)
	if _, _, err := e.s.VerifyOnly(t.Context()); err == nil || !strings.Contains(err.Error(), "no release has been applied") {
		t.Errorf("VerifyOnly() with no state = %v", err)
	}
	if w := writes(e.hs.Calls()); len(w) != 0 {
		t.Errorf("VerifyOnly() changed Hindsight: %v", w)
	}
}

func TestFilename(t *testing.T) {
	for id, want := range map[string]string{"company__x.md": "x.md", "teams__backend__go.md": "go.md", "plain.md": "plain.md"} {
		if got := filename(id); got != want {
			t.Errorf("filename(%q) = %q, want %q", id, got, want)
		}
	}
}

// tarGz writes files as a bundle tarball (sorted, like cairn bundle).
func tarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if err := tw.WriteHeader(&tar.Header{Name: p, Mode: 0o644, Size: int64(len(files[p])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(files[p]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLatestTree(t *testing.T) {
	e := newEnv(t)
	e.gh.Publish("v2026.12.04", bundle(t, tree(), "v2026.12.04"))
	tr, tag, err := e.s.LatestTree(t.Context())
	if err != nil || tag != "v2026.12.04" {
		t.Fatalf("LatestTree() = %v, %v", tag, err)
	}
	pf, ok := tr.ProjectFile("api")
	if !ok || !slices.Equal(pf.Front.Repos, []string{"owner/api"}) || !slices.Equal(tr.Projects(), []string{"api", "web"}) {
		t.Errorf("projects = %v, api repos = %v (%v)", tr.Projects(), pf.Front.Repos, ok)
	}
	if len(writes(e.hs.Calls())) != 0 {
		t.Errorf("LatestTree wrote to Hindsight: %v", writes(e.hs.Calls()))
	}
	e.gh.Publish("v2026.12.05", map[string][]byte{"bundle-v2026.12.05.tar.gz": []byte("x"), "bundle-v2026.12.05.tar.gz.sha256": []byte("bad")})
	if _, _, err := e.s.LatestTree(t.Context()); err == nil {
		t.Error("a bundle failing its checksum was accepted")
	}
}
