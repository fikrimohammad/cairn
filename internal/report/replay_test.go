package report

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

func tree(t *testing.T) *knowledge.Tree {
	t.Helper()
	tr, err := knowledge.LoadTree(fstest.MapFS{
		"company/security.md":     {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Security\n\n- SEC1. Check the caller may access the object.\n")},
		"company/commits.md":      {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Commits\n\n- CM1. Use conventional commits.\n")},
		"teams/backend/go.md":     {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Go\n\n- GO1. Wrap errors\n  with context.\n")},
		"teams/frontend/web.md":   {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Web\n\n- WEB1. Use semantic HTML.\n")},
		"projects/api/project.md": {Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nteams: [backend]\nrepos: [owner/api]\n---\n\n# API\n")},
		"projects/api/limits.md":  {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Limits\n\n- APL1. Page size is at most 100.\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestRules(t *testing.T) {
	rules, err := Rules(tree(t), "owner/api")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rules {
		ids = append(ids, r.ID+"/"+r.Tier)
	}
	if want := []string{"CM1/recommended", "SEC1/mandatory", "APL1/recommended", "GO1/recommended"}; !slices.Equal(ids, want) {
		t.Errorf("rules = %v, want %v (no frontend rule)", ids, want)
	}
	if rules[3].Text != "GO1. Wrap errors with context." {
		t.Errorf("a continued bullet = %q", rules[3].Text)
	}
	if _, err := Rules(tree(t), "owner/unknown"); err == nil {
		t.Error("a repo no project lists has rules")
	}
}

// recorded is an LLM that answers each diff with a recorded judgment, keyed by a marker in the diff.
type recorded struct {
	answers map[string]string
	prompts []string
}

func (r *recorded) JSON(_ context.Context, _, user string, _ map[string]any, out any) error {
	r.prompts = append(r.prompts, user)
	for marker, answer := range r.answers {
		if strings.Contains(user, marker) {
			return json.Unmarshal([]byte(answer), out)
		}
	}
	return json.Unmarshal([]byte(`{"violations": []}`), out)
}

// TestReplayContract runs the whole measure on recorded judgments: four runs of two tasks, the judge's violations
// (one of them for a rule that doesn't exist), the engineer's blind corrections, and the unblinded counts.
func TestReplayContract(t *testing.T) {
	rules, _ := Rules(tree(t), "owner/api")
	llm := &recorded{answers: map[string]string{
		"run-a1": `{"violations": [{"rule": "SEC1", "file": "rpc/delete.go", "why": "deletes any build by id"},
			{"rule": "GO1", "file": "rpc/delete.go", "why": "returns the bare error"},
			{"rule": "NOPE9", "file": "x.go", "why": "invented"}]}`,
		"run-a2": `{"violations": [{"rule": "CM1", "file": "commit message", "why": "no type prefix"}]}`,
		"run-b1": `{"violations": [{"rule": "APL1", "file": "rpc/list.go", "why": "page size 500"}]}`,
	}}
	runs := map[string]Run{
		"a1": {Task: "delete", Repo: "owner/api"}, "a2": {Task: "delete", Repo: "owner/api"},
		"b1": {Task: "list", Repo: "owner/api"}, "b2": {Task: "list", Repo: "owner/api"},
	}
	key := map[string]string{"a1": "off", "a2": "on", "b1": "off", "b2": "on"}
	judged := map[string][]Violation{}
	for _, label := range []string{"a1", "a2", "b1", "b2"} {
		v, err := Judge(t.Context(), llm, rules, "# task, run-"+label+"\n+code")
		if err != nil {
			t.Fatal(err)
		}
		judged[label] = v
	}
	if len(judged["a1"]) != 2 {
		t.Errorf("a1 kept %v, want the invented rule dropped", judged["a1"])
	}
	if p := llm.prompts[0]; !strings.Contains(p, "SEC1 [mandatory] Check the caller may access the object.") ||
		!strings.Contains(p, "CHANGE\n# task, run-a1") || strings.Contains(p, "WEB1") {
		t.Errorf("judge prompt:\n%s", p)
	}

	file := Corrections(runs, judged)
	if !strings.Contains(file, "## a1 (task delete, a1.diff)") || !strings.Contains(file, "## b2 (task list, b2.diff)\n\n(no violations)") ||
		strings.Contains(file, "off") {
		t.Errorf("corrections file (must not reveal the arm):\n%s", file)
	}
	// The engineer, blind: GO1 in a1 is wrong (the error is wrapped two lines up); b2 missed a page-size violation.
	file = strings.Replace(file, "- [x] GO1 | rpc/delete.go", "- [ ] GO1 | rpc/delete.go", 1)
	file = strings.Replace(file, "## b2 (task list, b2.diff)\n\n(no violations)", "## b2 (task list, b2.diff)\n\n- [x] APL1 | rpc/list.go | page size 200", 1)

	tiers := map[string]string{}
	for _, r := range rules {
		tiers[r.ID] = r.Tier
	}
	table, totals := Table(runs, key, ParseCorrections(file), tiers)
	off, on := totals["off"], totals["on"]
	if off.Runs != 2 || off.Violations != 2 || off.Mandatory != 1 || on.Violations != 2 || on.Mandatory != 0 {
		t.Errorf("off %+v, on %+v; want off 2 violations (1 mandatory), on 2 (0 mandatory)", off, on)
	}
	for _, want := range []string{"| delete | 1 | 1 |", "| list | 1 | 1 |", "| **Total** | **2** (1 mandatory) | **2** (0 mandatory) |",
		"| APL1 | recommended | 1 | 1 |", "| SEC1 | mandatory | 1 | 0 |"} {
		if !strings.Contains(table, want) {
			t.Errorf("table lacks %q:\n%s", want, table)
		}
	}
}
