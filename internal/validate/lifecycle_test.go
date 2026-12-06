package validate

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestLifecycleChecksFail(t *testing.T) {
	mandatory := func(extra string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\n" + extra + "---\n\n- PLT9. A rule.\n")}
	}
	tests := []struct {
		name   string
		mutate func(fstest.MapFS)
		where  string
		msg    string
	}{
		{"V5 review_by six months and one day", func(m fstest.MapFS) {
			m["teams/platform/m.md"] = mandatory("review_by: 2027-06-05\ncheck: agent\n")
		}, "teams/platform/m.md", "more than 6 months"},
		{"V5 review_by before decided", func(m fstest.MapFS) {
			m["teams/platform/m.md"] = mandatory("review_by: 2026-12-01\ncheck: agent\n")
		}, "teams/platform/m.md", "must be after decided"},
		{"V5 supersedes malformed", func(m fstest.MapFS) {
			m["teams/platform/m.md"] = mandatory("review_by: 2027-06-04\ncheck: agent\nsupersedes: PLT0\n")
		}, "teams/platform/m.md", "want <RULE-ID>@YYYY-MM-DD"},
		{"V5 supersedes unknown rule", func(m fstest.MapFS) {
			m["teams/platform/m.md"] = mandatory("review_by: 2027-06-04\ncheck: agent\nsupersedes: ZZZ9@2026-01-01\n")
		}, "teams/platform/m.md", "neither a current nor a superseded rule"},
		{"V6 unknown builtin", func(m fstest.MapFS) {
			m["teams/platform/m.md"] = mandatory("review_by: 2027-06-04\ncheck: builtin:no-tabs\n")
		}, "teams/platform/m.md", `check is "builtin:no-tabs"`},
		{"V6 free-form check", func(m fstest.MapFS) {
			m["teams/platform/m.md"] = mandatory("review_by: 2027-06-04\ncheck: NM1-ci\n")
		}, "teams/platform/m.md", `check is "NM1-ci"`},
		{"V6 project without project.md", func(m fstest.MapFS) {
			m["projects/ops-portal/spec.md"] = &fstest.MapFile{Data: []byte("---\ntier: reference\ndecided: 2026-12-04\n---\n")}
		}, "projects/ops-portal", "needs a project.md"},
		{"V6 project.md names an unknown team", func(m fstest.MapFS) {
			m["projects/billing-api/project.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: reference\ndecided: 2026-12-04\nteams: [payments]\nrepos: [owner/billing-api]\n---\n")}
		}, "projects/billing-api/project.md", `team "payments" has no folder`},
		{"V6 project.md without teams", func(m fstest.MapFS) {
			m["projects/billing-api/project.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: reference\ndecided: 2026-12-04\nteams: []\nrepos: [owner/billing-api]\n---\n")}
		}, "projects/billing-api/project.md", "teams lists no team"},
		{"V6 one unknown team among several", func(m fstest.MapFS) {
			m["projects/billing-api/project.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: reference\ndecided: 2026-12-04\nteams: [platform, web]\nrepos: [owner/billing-api]\n---\n")}
		}, "projects/billing-api/project.md", `team "web" has no folder`},
		{"V6 project.md without repos", func(m fstest.MapFS) {
			m["projects/billing-api/project.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: reference\ndecided: 2026-12-04\nteams: [platform]\n---\n")}
		}, "projects/billing-api/project.md", "repos lists no product repo"},
		{"V6 malformed repo", func(m fstest.MapFS) {
			m["projects/billing-api/project.md"] = &fstest.MapFile{Data: []byte(
				"---\ntier: reference\ndecided: 2026-12-04\nteams: [platform]\nrepos: [billing-api]\n---\n")}
		}, "projects/billing-api/project.md", `repo "billing-api", want owner/name`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := validRepo()
			tt.mutate(fsys)
			findings := run(t, fsys)
			for _, f := range findings {
				if (f.Check == "V5" || f.Check == "V6") && f.Where == tt.where && strings.Contains(f.Msg, tt.msg) {
					return
				}
			}
			t.Errorf("want V5/V6 at %s containing %q; got %v", tt.where, tt.msg, findings)
		})
	}
}

func TestLifecyclePasses(t *testing.T) {
	fsys := validRepo()
	fsys["teams/platform/m.md"] = &fstest.MapFile{Data: []byte(
		"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: builtin:no-secrets\nsupersedes: PLT0@2026-11-01\n---\n\n- PLT9. A rule.\n")}
	fsys["decisions/superseded/PLT0-2026-11-01.md"] = &fstest.MapFile{Data: []byte(
		"---\nstatus: superseded\ndecided: 2026-12-04\nsuperseded_by: PLT9@2026-12-04\npin: false\n---\n\n# Superseded: PLT0\n\n- PLT0. The old rule.\n\nDecision: superseded.\n")}
	if f := run(t, fsys); len(f) != 0 {
		t.Fatalf("exactly 6 months, a builtin check and a superseded id must pass: %v", f)
	}
}
