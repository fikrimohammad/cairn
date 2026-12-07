package validate

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// validRepo is a small tree that passes every check; each test case breaks one thing.
func validRepo() fstest.MapFS {
	return fstest.MapFS{
		"README.md":  {Data: []byte("# cairn\n")},
		"CODEOWNERS": {Data: []byte("* @owner\n")},
		"company/knowledge-precedence.md": {Data: []byte(`---
tier: mandatory
decided: 2026-12-04
review_by: 2027-06-04
---

# Knowledge precedence — MANDATORY

- KP1. The more specific scope wins.
- KP2. Personal memory is advisory.
`)},
		"teams/platform/api.md": {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# API\n\n- PLT1. Handlers validate input.\n")},
		"projects/billing-api/project.md": {Data: []byte(
			"---\ntier: reference\ndecided: 2026-12-04\nteams: [platform]\nrepos: [owner/billing-api]\n---\n\n# Billing API\n")},
		"decisions/rejected/subject-ref.md": {Data: []byte(
			"---\nstatus: rejected\ndecided: 2026-12-04\nreason: conflicts with PRDs\npin: true\nsupporters: [\"project:billing-api\"]\n---\n\n" +
				"# Rejected: support reference in the subject\n\nDecision: rejected.\n")},
		"decisions/deferred/later.md": {Data: []byte(
			"---\nstatus: deferred\ndecided: 2026-12-04\nrevisit: 2027-01-04\n---\n\n# Later\n\nDecision: deferred.\n")},
		"decisions/superseded/PLT0-2026-11-01.md": {Data: []byte(
			"---\nstatus: superseded\ndecided: 2026-12-04\nsuperseded_by: none\npin: true\n---\n\n# Retired: PLT0\n\nDecision: retired.\n")},
	}
}

func run(t *testing.T, fsys fstest.MapFS) []Finding {
	t.Helper()
	tr, err := knowledge.LoadTree(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return Run(tr)
}

func TestValidRepoPasses(t *testing.T) {
	if f := run(t, validRepo()); len(f) != 0 {
		t.Fatalf("a valid repo has findings: %v", f)
	}
}

func TestStructureChecksFail(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(fstest.MapFS)
		check  string
		where  string
		msg    string
	}{
		{"V1 no front matter", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("# API\n- PLT1. x\n")}
		}, "V1", "teams/platform/api.md", "missing front matter"},
		{"V1 bad tier", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: optional\ndecided: 2026-12-04\n---\n")}
		}, "V1", "teams/platform/api.md", `tier is "optional"`},
		{"V1 bad date", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: reference\ndecided: 04/12/2026\n---\n")}
		}, "V1", "teams/platform/api.md", "want YYYY-MM-DD"},
		{"V1 check is no longer a key", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-01-04\ncheck: agent\n---\n")}
		}, "V1", "teams/platform/api.md", `unknown front-matter key "check"`},
		{"V1 typo key", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nreveiw_by: 2027-01-04\n---\n")}
		}, "V1", "teams/platform/api.md", `unknown front-matter key "reveiw_by"`},
		{"V1 malformed yaml", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: [\n---\n")}
		}, "V1", "teams/platform/api.md", "front matter"},
		{"V1 rejected without reason", func(m fstest.MapFS) {
			m["decisions/rejected/subject-ref.md"] = &fstest.MapFile{Data: []byte(
				"---\nstatus: rejected\ndecided: 2026-12-04\npin: false\nsupporters: []\n---\n\nDecision: rejected.\n")}
		}, "V1", "decisions/rejected/subject-ref.md", `needs "reason"`},
		{"V1 decision without Decision paragraph", func(m fstest.MapFS) {
			m["decisions/deferred/later.md"] = &fstest.MapFile{Data: []byte("---\nstatus: deferred\ndecided: 2026-12-04\nrevisit: 2027-01-04\n---\n")}
		}, "V1", "decisions/deferred/later.md", "Decision:"},
		{"V2 malformed id", func(m fstest.MapFS) {
			m["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: reference\ndecided: 2026-12-04\n---\n- plt1. lower case\n")}
		}, "V2", "teams/platform/api.md:5", `rule id "plt1"`},
		{"V2 duplicate id", func(m fstest.MapFS) {
			m["projects/billing-api/rules.md"] = &fstest.MapFile{Data: []byte("---\ntier: reference\ndecided: 2026-12-04\n---\n- PLT1. again\n")}
		}, "V2", "teams/platform/api.md:8", "already used at projects/billing-api/rules.md:5"},
		{"V7 missing file", func(m fstest.MapFS) {
			delete(m, "company/knowledge-precedence.md")
		}, "V7", "company/knowledge-precedence.md", "missing"},
		{"V7 missing KP2", func(m fstest.MapFS) {
			m["company/knowledge-precedence.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n- KP1. only one\n")}
		}, "V7", "company/knowledge-precedence.md", "KP2 is missing"},
		{"V7 not mandatory", func(m fstest.MapFS) {
			m["company/knowledge-precedence.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: recommended\ndecided: 2026-12-04\n---\n- KP1. a\n- KP2. b\n")}
		}, "V7", "company/knowledge-precedence.md", "must be tier mandatory"},
		{"V10 loose file in teams", func(m fstest.MapFS) {
			m["teams/notes.md"] = &fstest.MapFile{Data: []byte("# x\n")}
		}, "V10", "teams/notes.md", "outside company/"},
		{"V10 unknown decisions folder", func(m fstest.MapFS) {
			m["decisions/maybe/x.md"] = &fstest.MapFile{Data: []byte("# x\n")}
		}, "V10", "decisions/maybe/x.md", "outside company/"},
		{"V10 non-markdown", func(m fstest.MapFS) {
			m["teams/platform/diagram.png"] = &fstest.MapFile{Data: []byte{0x89}}
		}, "V10", "teams/platform/diagram.png", "only Markdown"},
		{"V10 stray root file", func(m fstest.MapFS) {
			m["notes.txt"] = &fstest.MapFile{Data: []byte("x")}
		}, "V10", "notes.txt", "repo root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := validRepo()
			tt.mutate(fsys)
			findings := run(t, fsys)
			for _, f := range findings {
				if f.Check == tt.check && f.Where == tt.where && strings.Contains(f.Msg, tt.msg) {
					return
				}
			}
			t.Errorf("want %s at %s containing %q; got %v", tt.check, tt.where, tt.msg, findings)
		})
	}
}

func TestGithubIsIgnoredAndCodeIsFlagged(t *testing.T) {
	fsys := validRepo()
	fsys[".github/workflows/validate.yml"] = &fstest.MapFile{Data: []byte("name: v")}
	if f := run(t, fsys); len(f) != 0 {
		t.Fatalf(".github/ must not be flagged: %v", f)
	}
	fsys["tools/go.mod"] = &fstest.MapFile{Data: []byte("module x")}
	fsys[".golangci.yml"] = &fstest.MapFile{Data: []byte("version: \"2\"")}
	f := run(t, fsys)
	if !hasFinding(f, "V10", "tools/go.mod", "") || !hasFinding(f, "V10", ".golangci.yml", "unexpected file at the repo root") {
		t.Errorf("a knowledge repo holds no code: want V10 for tools/go.mod and .golangci.yml, got %v", f)
	}
}
