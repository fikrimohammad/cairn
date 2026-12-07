package checks

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDiffCases runs the S4 cases through a real git diff: added, modified, moved and deleted lines, and an untouched
// old line, plus a renamed and a deleted file.
func TestDiffCases(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "svc.go", "line1\nold violation\nline3\nto modify\nto move\nline6\nto delete\nline8\n")
	write(t, dir, "gone.go", "x\n")
	write(t, dir, "old/name.go", "a\nb\nc\nd\ne\nf\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	base := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))

	write(t, dir, "svc.go", "line1\nold violation\nline3\nmodified\nline6\nto move\nline8\nadded\n")
	write(t, dir, "new.go", "brand new\n")
	if err := os.Remove(filepath.Join(dir, "gone.go")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "mv", "old/name.go", "renamed.go")
	write(t, dir, "renamed.go", "a\nb changed\nc\nd\ne\nf\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "pr")

	c, err := ParseDiff(git(t, dir, "diff", "-U0", "--no-color", "-M", base+"...HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		file string
		line int
		want bool
		what string
	}{
		{"svc.go", 2, false, "an old violation on an untouched line"},
		{"svc.go", 4, true, "a modified line"},
		{"svc.go", 6, true, "a moved line"},
		{"svc.go", 8, true, "an added line"},
		{"svc.go", 7, false, "the line after a deletion"},
		{"new.go", 1, true, "a line of a new file"},
		{"renamed.go", 2, true, "a changed line of a renamed file"},
		{"renamed.go", 1, false, "an unchanged line of a renamed file"},
		{"gone.go", 1, false, "a deleted file"},
	}
	for _, tc := range cases {
		if got := c.Has(tc.file, tc.line); got != tc.want {
			t.Errorf("%s (%s:%d): changed = %v, want %v", tc.what, tc.file, tc.line, got, tc.want)
		}
	}
}

func TestParseDiffRejectsABadHunk(t *testing.T) {
	if _, err := ParseDiff("+++ b/x.go\n@@ -1 +zz @@\n"); err == nil {
		t.Error("a malformed hunk header was accepted")
	}
}

func TestFilterAndModes(t *testing.T) {
	changed := Changed{"svc.go": {4: true, 8: true}}
	all := []Finding{
		{Tool: Golangci, Rule: "errcheck", File: "svc.go", Line: 8, Message: "unchecked error"},
		{Tool: Golangci, Rule: "errcheck", File: "svc.go", Line: 2, Message: "old"},
		{Tool: Commitlint, Rule: "type-enum", File: "PR title", Message: "type must be one of feat, fix, …"},
		{Tool: Hadolint, Rule: "DL3007", File: "Dockerfile", Line: 1, Message: "latest tag"},
	}
	r := Filter(all, changed, false, ModeReport)
	if len(r.Kept) != 2 || r.Ignored != 2 || r.Fail {
		t.Fatalf("report mode = %+v, want 2 kept (changed line, PR title), 2 ignored, no failure", r)
	}
	if r.Kept[0].File != "PR title" || r.Kept[1].Line != 8 {
		t.Errorf("kept = %v, want sorted by file then line", r.Kept)
	}
	if b := Filter(all, changed, false, ModeBlock); !b.Fail {
		t.Error("block mode must fail on a kept finding")
	}
	if b := Filter(all[1:2], changed, false, ModeBlock); b.Fail || len(b.Kept) != 0 {
		t.Errorf("an old finding alone must not fail block mode: %+v", b)
	}
	if f := Filter(all, changed, true, ModeBlock); len(f.Kept) != 4 || f.Ignored != 0 {
		t.Errorf("full keeps everything: %+v", f)
	}
	s := r.Summary(ModeReport)
	for _, want := range []string{"2 finding(s) (report-only", "2 older finding(s)", "| golangci-lint | errcheck | `svc.go:8` | unchecked error |"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary lacks %q:\n%s", want, s)
		}
	}
}

func TestPlanFor(t *testing.T) {
	fsys := fstest.MapFS{
		"backend/auth/go.mod":                         {Data: []byte("module x")},
		"backend/auth/migrations/0001_init.sql":       {Data: []byte("create table t ();")},
		"backend/auth/migrations/migrations.go":       {Data: []byte("package migrations")},
		"deploy/gateway.Dockerfile":                   {Data: []byte("FROM scratch")},
		"Dockerfile":                                  {Data: []byte("FROM scratch")},
		"scripts/start.sh":                            {Data: []byte("#!/bin/sh")},
		"web/node_modules/pkg/go.mod":                 {Data: []byte("module ignored")},
		".git/config":                                 {Data: []byte("")},
		"web/package.json":                            {Data: []byte("{}")},
		"docs/schema.sql":                             {Data: []byte("select 1;")},
		"vendor/github.com/x/y/go.mod":                {Data: []byte("module ignored")},
		".github/workflows/ci.yml":                    {Data: []byte("name: ci")},
		"backend/catalog/go.mod":                      {Data: []byte("module y")},
		"backend/catalog/internal/migrations/2_x.sql": {Data: []byte("alter table t add c int;")},
	}
	p, err := PlanFor(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{Own, Commitlint, Gitleaks, Golangci, Hadolint, SDKCheck, Squawk}; !slices.Equal(p.Tools, sortedCopy(want)) {
		t.Errorf("tools = %v, want %v", p.Tools, sortedCopy(want))
	}
	if !slices.Equal(p.GoModules, []string{"backend/auth", "backend/catalog"}) {
		t.Errorf("go modules = %v (node_modules and vendor must be skipped)", p.GoModules)
	}
	if !slices.Equal(p.Dockerfiles, []string{"Dockerfile", "deploy/gateway.Dockerfile"}) {
		t.Errorf("dockerfiles = %v", p.Dockerfiles)
	}
	if !slices.Equal(p.Migrations, []string{"backend/auth/migrations/0001_init.sql", "backend/catalog/internal/migrations/2_x.sql"}) {
		t.Errorf("migrations = %v (only .sql under migrations/)", p.Migrations)
	}
	if empty, _ := PlanFor(fstest.MapFS{"README.md": {Data: []byte("# x")}}); !slices.Equal(empty.Tools, sortedCopy([]string{Own, Commitlint, Gitleaks})) {
		t.Errorf("a repo with nothing to lint still runs gitleaks, commitlint and cairn's checks, got %v", empty.Tools)
	}
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}

func TestFindingsRoundTrip(t *testing.T) {
	in := []Finding{{Tool: Hadolint, Rule: "DL3002", File: "Dockerfile", Line: 9, Message: "last USER should not be root"}}
	var buf bytes.Buffer
	if err := WriteFindings(&buf, in); err != nil {
		t.Fatal(err)
	}
	out, err := ReadFindings(strings.NewReader(buf.String() + "\n\n"))
	if err != nil || !slices.Equal(out, in) {
		t.Errorf("round trip = %v, %v", out, err)
	}
	if _, err := ReadFindings(strings.NewReader("{not json\n")); err == nil {
		t.Error("bad JSON accepted")
	}
}
