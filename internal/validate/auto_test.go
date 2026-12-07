package validate

import (
	"maps"
	"testing"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// autoBase is main before an auto PR: a recommended team document, a mandatory one, and the company rules.
func autoBase() fstest.MapFS {
	return fstest.MapFS{
		"company/eng.md":         {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Eng\n\n- ENG1. Specific wins.\n")},
		"teams/backend/go.md":    {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Go\n\n- GO1. Wrap errors.\n")},
		"teams/backend/rules.md": {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Rules\n\n- BR1. Never log secrets.\n")},
	}
}

const lowRisk = "kind: new\ntype: new_rule\ntarget: teams/backend/go.md\nrule_id: GO2\ntier: recommended\nrisk: low\ntopics: []\nconflicts_with: []\nstatus: accepted\n"

func TestAuto(t *testing.T) {
	base, err := knowledge.LoadTree(autoBase())
	if err != nil {
		t.Fatal(err)
	}
	with := func(changes map[string]string) fstest.MapFS {
		fsys := maps.Clone(autoBase())
		for p, data := range changes {
			if data == "" {
				delete(fsys, p)
				continue
			}
			fsys[p] = &fstest.MapFile{Data: []byte(data)}
		}
		return fsys
	}
	proposal := func(front string) string { return "---\n" + front + "---\n\n# Stream rows\n\n- GO2. Stream rows.\n" }
	routed := "---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Go\n\n- GO1. Wrap errors.\n- GO2. Stream rows.\n"
	tests := []struct {
		name       string
		head       fstest.MapFS
		where, msg string // "" where: no V15 finding
	}{
		{"a low-risk accepted proposal", with(map[string]string{"proposals/rows.md": proposal(lowRisk)}), "", ""},
		{"routed: the rule added to its target", with(map[string]string{"teams/backend/go.md": routed}), "", ""},
		{"a money topic", with(map[string]string{"proposals/rows.md": proposal(
			"kind: new\ntype: new_rule\ntarget: teams/backend/go.md\nrule_id: GO2\ntier: recommended\nrisk: low\ntopics: [money]\nstatus: accepted\n")}),
			"proposals/rows.md", "high risk by the gate (topic is money)"},
		{"a contradiction", with(map[string]string{"proposals/rows.md": proposal(
			"kind: new\ntype: open_contradiction\ntarget: teams/backend/go.md\nrule_id: GO2\ntier: recommended\nrisk: low\nconflicts_with: [GO1]\nstatus: accepted\n")}),
			"proposals/rows.md", "high risk by the gate (type is open_contradiction; conflicts with GO1)"},
		{"a pending proposal", with(map[string]string{"proposals/rows.md": proposal(
			"kind: new\ntype: new_rule\ntarget: teams/backend/go.md\nrule_id: GO2\ntier: recommended\nrisk: low\nstatus: pending\n")}),
			"proposals/rows.md", `only accepted, risk: low proposals (status "pending"`},
		{"a company target", with(map[string]string{"proposals/rows.md": proposal(
			"kind: new\ntype: new_rule\ntarget: company/eng.md\nrule_id: ENG2\ntier: recommended\nrisk: low\nstatus: accepted\n")}),
			"proposals/rows.md", `targets teams/ or projects/, not "company/eng.md"`},
		{"a company document changed", with(map[string]string{"company/eng.md": "---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Eng\n\n- ENG1. Specific wins.\n- ENG2. New.\n"}),
			"company/eng.md", "changes only proposals/ and documents under teams/ and projects/"},
		{"a rule added to a mandatory document", with(map[string]string{"teams/backend/rules.md": "---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Rules\n\n- BR1. Never log secrets.\n- BR2. New.\n"}),
			"teams/backend/rules.md", "never changes a mandatory document"},
		{"an existing rule edited", with(map[string]string{"teams/backend/go.md": "---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Go\n\n- GO1. Wrap errors twice.\n"}),
			"teams/backend/go.md", "GO1 was changed or removed"},
		{"a document deleted", with(map[string]string{"teams/backend/go.md": ""}), "teams/backend/go.md", "never deletes a document"},
		{"a tier raised to mandatory", with(map[string]string{"teams/backend/go.md": "---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Go\n\n- GO1. Wrap errors.\n"}),
			"teams/backend/go.md", "never changes a mandatory document"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			head, err := knowledge.LoadTree(tt.head)
			if err != nil {
				t.Fatal(err)
			}
			var v15 []Finding
			for _, f := range RunWith(head, Options{AutoBase: base}) {
				if f.Check == "V15" {
					v15 = append(v15, f)
				}
			}
			if tt.where == "" {
				if len(v15) != 0 {
					t.Errorf("unexpected V15 findings: %v", v15)
				}
				return
			}
			if !hasFinding(v15, "V15", tt.where, tt.msg) {
				t.Errorf("want V15 %s: %q, got %v", tt.where, tt.msg, v15)
			}
			for _, f := range RunWith(head, Options{}) {
				if f.Check == "V15" {
					t.Errorf("V15 ran without AutoBase: %v", f)
				}
			}
		})
	}
}
