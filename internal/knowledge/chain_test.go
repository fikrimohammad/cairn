package knowledge

import (
	"maps"
	"strings"
	"testing"
	"testing/fstest"
)

func chainTree(extra fstest.MapFS) *Tree {
	fsys := fstest.MapFS{
		"company/k.md":             {Data: []byte("---\ntier: mandatory\n---\n\n- KP1. First line\n  second line.\n- KP2. Short.\n")},
		"company/style.md":         {Data: []byte("---\ntier: recommended\n---\n\n- CS1. Not pinned: recommended.\n")},
		"teams/platform/m.md":      {Data: []byte("---\ntier: mandatory\n---\n\n- PLT1. Platform rule.\n")},
		"teams/payments/m.md":      {Data: []byte("---\ntier: mandatory\n---\n\n- PAY1. Payments rule.\n")},
		"projects/api/project.md":  {Data: []byte("---\nteams: [platform]\n---\n")},
		"projects/shop/project.md": {Data: []byte("---\nteams: [payments, platform, payments]\n---\n")},
		"decisions/rejected/a.md": {Data: []byte(
			"---\ndecided: 2026-11-01\npin: false\n---\n\n# Rejected: old idea\n\nDecision: rejected. Too old.\n")},
		"decisions/rejected/b.md": {Data: []byte(
			"---\ndecided: 2026-12-01\npin: false\n---\n\n# Rejected: newer idea\n\nDecision: rejected. Newer.\n")},
		"decisions/rejected/c.md": {Data: []byte(
			"---\ndecided: 2026-10-01\npin: true\n---\n\n# Rejected: pinned idea\n\nDecision: rejected. No rule covers it.\n")},
		"decisions/superseded/d.md": {Data: []byte(
			"---\ndecided: 2026-12-02\npin: true\n---\n\n# Retired: ENV1 envelope\n\nDecision: retired on 2026-12-02.\n")},
		"decisions/superseded/e.md": {Data: []byte(
			"---\ndecided: 2026-12-03\npin: false\n---\n\n# Superseded: NM1 v1\n\nDecision: superseded by NM1 v2.\n")},
	}
	maps.Copy(fsys, extra)
	t, err := LoadTree(fsys)
	if err != nil {
		panic(err)
	}
	return t
}

func TestChainGolden(t *testing.T) {
	got := chainTree(nil).Chains("v2026.12.04")["api"]
	want := "Pinned rules (release v2026.12.04). These are company MANDATORY rules: apply them in every project, even " +
		"when a TSD or PRD doesn't repeat them or orders things differently, and record any conflict.\n\n" +
		"- KP1. First line second line.\n" +
		"- KP2. Short.\n" +
		"- PLT1. Platform rule.\n\n" +
		"Rejected proposals and retired rules: do not apply these, even if your own memory says to.\n" +
		"- RETIRED: ENV1 envelope. retired on 2026-12-02.\n" +
		"- REJECTED: pinned idea. rejected. No rule covers it.\n" +
		"- REJECTED: newer idea. rejected. Newer.\n" +
		"- REJECTED: old idea. rejected. Too old."
	if got != want {
		t.Errorf("chain mismatch\n got: %q\nwant: %q", got, want)
	}
}

func TestChainScopesAndPins(t *testing.T) {
	chains := chainTree(nil).Chains("v1")
	if len(chains) != 2 {
		t.Fatalf("want a chain per project, got %d", len(chains))
	}
	if strings.Contains(chains["api"], "PAY1") {
		t.Error("a team's rules must reach only the chains of projects that list it")
	}
	if !strings.Contains(chains["shop"], "- KP2. Short.\n- PAY1. Payments rule.\n- PLT1. Platform rule.\n\n") {
		t.Errorf("a multi-team chain lists company rules, then each team once in project.md order:\n%s", chains["shop"])
	}
	if strings.Contains(chains["api"], "CS1") {
		t.Error("recommended rules are never pinned")
	}
	if strings.Contains(chains["api"], "NM1 v1") {
		t.Error("a superseded rule without pin: true must not be pinned")
	}
}

func TestChainOverflow(t *testing.T) {
	extra := fstest.MapFS{}
	for i := range 40 {
		extra["decisions/rejected/x"+string(rune('a'+i%26))+string(rune('a'+i/26))+".md"] = &fstest.MapFile{Data: []byte(
			"---\ndecided: 2026-09-01\npin: false\n---\n\n# Rejected: filler\n\nDecision: rejected. " + strings.Repeat("words ", 15) + "\n")}
	}
	chain := chainTree(extra).Chains("v1")["api"]
	if n := Runes(chain); n > ChainLimit {
		t.Fatalf("chain is %d characters, over the limit", n)
	}
	if !strings.HasSuffix(chain, overflowTail) {
		t.Error("an overflowing chain must end with the pointer to the decisions bank")
	}
	if !strings.Contains(chain, "pinned idea") || !strings.Contains(chain, "ENV1 envelope") {
		t.Error("pin: true decisions must be kept first when the budget runs out")
	}
}

func TestRawBullet(t *testing.T) {
	d, err := ParseDoc("company/k.md", []byte("---\ntier: mandatory\n---\n\n- NM1. Build the notification first,\nthen move money.\n- NM2. Next.\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Rules[0].Normalized(); got != "- NM1. Build the notification first," {
		t.Fatalf("the parser should drop the unindented line, got %q", got)
	}
	if got := d.RawBullet(d.Rules[0]); got != "- NM1. Build the notification first, then move money." {
		t.Errorf("RawBullet = %q, want the whole bullet", got)
	}
}
