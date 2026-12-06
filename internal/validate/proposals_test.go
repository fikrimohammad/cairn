package validate

import (
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

func prop(front, body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\n" + front + "---\n\n# A proposal\n\n" + body + "\n")}
}

const goodNew = "kind: new\ntarget: teams/platform/api.md\nrule_id: PLT2\ntier: recommended\nstatus: pending\n"

func TestProposalChecks(t *testing.T) {
	tests := []struct {
		name   string
		files  map[string]*fstest.MapFile
		check  string
		where  string
		msg    string
		passes bool
	}{
		{name: "a valid pending proposal passes", passes: true,
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(goodNew, "- PLT2. Handlers log the request id.")}},
		{name: "a valid retire passes", passes: true,
			files: map[string]*fstest.MapFile{"proposals/a.md": prop("kind: retire\nrule_id: PLT1\nstatus: pending\n", "")}},
		{name: "V11 unknown kind", check: "V11", where: "proposals/a.md", msg: `kind is "add"`,
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(strings.Replace(goodNew, "kind: new", "kind: add", 1), "- PLT2. x.")}},
		{name: "V11 target outside the knowledge folders", check: "V11", where: "proposals/a.md", msg: "must be a .md file under",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(strings.Replace(goodNew, "teams/platform/api.md", "notes/api.md", 1), "- PLT2. x.")}},
		{name: "V11 no bullet for the rule id", check: "V11", where: "proposals/a.md", msg: "no rule bullet with id PLT2",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(goodNew, "- PLT3. Wrong id.")}},
		{name: "V11 rejected without a reason", check: "V11", where: "proposals/a.md", msg: "needs a reason",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(strings.Replace(goodNew, "pending", "rejected", 1), "- PLT2. x.")}},
		{name: "V11 deferred without a date", check: "V11", where: "proposals/a.md", msg: "needs revisit",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(strings.Replace(goodNew, "pending", "deferred", 1), "- PLT2. x.")}},
		{name: "V13 decided but not routed", check: "V13", where: "proposals/a.md", msg: "accepted but not routed",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(strings.Replace(goodNew, "pending", "accepted", 1), "- PLT2. x.")}},
		{name: "V14 change of an unknown rule", check: "V14", where: "proposals/a.md", msg: "change ZZ1: no such rule",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop("kind: change\nrule_id: ZZ1\nstatus: pending\n", "- ZZ1. x.")}},
		{name: "V14 new reuses a live id", check: "V14", where: "proposals/a.md", msg: "already used in teams/platform/api.md",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(strings.Replace(goodNew, "PLT2", "PLT1", 1), "- PLT1. x.")}},
		{name: "V14 new reuses a retired id", check: "V14", where: "proposals/a.md", msg: "already used in decisions/superseded/PLT5-2026-12-01.md",
			files: map[string]*fstest.MapFile{
				"proposals/a.md": prop(strings.Replace(goodNew, "PLT2", "PLT5", 1), "- PLT5. x."),
				"decisions/superseded/PLT5-2026-12-01.md": {Data: []byte("---\nstatus: superseded\ndecided: 2026-12-02\nsuperseded_by: none\npin: true\nrule_id: PLT5\n---\n\n# Retired: PLT5\n\nDecision: retired.\n")},
			}},
		{name: "V14 two proposals with one new id", check: "V14", where: "proposals/b.md", msg: "proposals/a.md proposes the same id",
			files: map[string]*fstest.MapFile{"proposals/a.md": prop(goodNew, "- PLT2. x."), "proposals/b.md": prop(goodNew, "- PLT2. y.")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := validRepo()
			maps.Copy(fsys, tt.files)
			findings := run(t, fsys)
			if tt.passes {
				if len(findings) != 0 {
					t.Errorf("findings: %v", findings)
				}
				return
			}
			if !hasFinding(findings, tt.check, tt.where, tt.msg) {
				t.Errorf("want %s at %s mentioning %q, got %v", tt.check, tt.where, tt.msg, findings)
			}
		})
	}
}

func TestUndecidedOnlyWhenRequired(t *testing.T) {
	fsys := validRepo()
	fsys["proposals/a.md"] = prop(goodNew, "- PLT2. x.")
	tr, err := knowledge.LoadTree(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if f := Run(tr); len(f) != 0 {
		t.Errorf("a pending proposal outside a proposals PR is fine, got %v", f)
	}
	if f := RunWith(tr, Options{RequireDecided: true}); !hasFinding(f, "V12", "proposals/a.md", "undecided proposal: a") {
		t.Errorf("RequireDecided: want V12, got %v", f)
	}
}
