package knowledge

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const companyDoc = `---
tier: mandatory
decided: 2026-12-04
review_by: 2027-06-04
check: agent
pin: true
---

# Knowledge precedence — MANDATORY

- KP1. When company, team and project knowledge disagree, the more specific scope wins: project over team, team
  over company.
- KP2. Personal memory is advisory.

- Note: this bullet has no id, so it is prose.

` + "```" + `
- FAKE1. inside a code fence, not a rule
` + "```" + `
`

func TestParseDoc(t *testing.T) {
	d, err := ParseDoc("company/knowledge-precedence.md", []byte(companyDoc))
	if err != nil {
		t.Fatal(err)
	}
	if !d.HasFront || d.Front.Tier != "mandatory" || d.Front.Check != "agent" {
		t.Errorf("front = %+v", d.Front)
	}
	if d.Front.Decided != "2026-12-04" || d.Front.ReviewBy != "2027-06-04" {
		t.Errorf("unquoted dates should decode as written: decided=%q review_by=%q", d.Front.Decided, d.Front.ReviewBy)
	}
	if d.Front.Pin == nil || !*d.Front.Pin {
		t.Errorf("pin = %v, want true", d.Front.Pin)
	}
	if _, ok := d.Front.Raw["review_by"]; !ok {
		t.Errorf("Raw is missing review_by: %v", d.Front.Raw)
	}
	if d.Folder != Company || d.Scope != "company" {
		t.Errorf("folder, scope = %v, %q", d.Folder, d.Scope)
	}
	if d.Title != "Knowledge precedence — MANDATORY" {
		t.Errorf("title = %q", d.Title)
	}
	if len(d.Rules) != 2 {
		t.Fatalf("rules = %+v, want KP1 and KP2 only", d.Rules)
	}
	kp1 := d.Rules[0]
	if kp1.ID != "KP1" || !kp1.Valid || kp1.Line != 11 {
		t.Errorf("KP1 = %+v, want line 11", kp1)
	}
	if !strings.HasSuffix(kp1.Text, "\n  over company.") {
		t.Errorf("KP1 lost its continuation line: %q", kp1.Text)
	}
	want := "- KP1. When company, team and project knowledge disagree, the more specific scope wins: project over team, team over company."
	if kp1.Normalized() != want {
		t.Errorf("Normalized() = %q", kp1.Normalized())
	}
	if d.Rules[1].ID != "KP2" || d.Rules[1].Line != 13 {
		t.Errorf("KP2 = %+v, want line 13", d.Rules[1])
	}
}

func TestParseDocEdgeCases(t *testing.T) {
	tests := []struct {
		name      string
		data      string
		wantErr   string
		wantFront bool
		wantRules []string
		wantValid []bool
	}{
		{name: "no front matter", data: "# T\n\n- AB1. rule\n", wantFront: false, wantRules: []string{"AB1"}, wantValid: []bool{true}},
		{name: "empty front matter", data: "---\n---\n# T\n", wantFront: true},
		{name: "closing --- at end of file", data: "---\ntier: reference\n---", wantFront: true},
		{name: "CRLF line endings", data: "---\r\ntier: reference\r\n---\r\n- AB1. rule\r\n", wantFront: true, wantRules: []string{"AB1"}, wantValid: []bool{true}},
		{name: "malformed id", data: "---\ntier: reference\n---\n- nm1. lower case\n- LG-2. dashed\n", wantFront: true,
			wantRules: []string{"nm1", "LG-2"}, wantValid: []bool{false, true}},
		{name: "malformed yaml", data: "---\ntier: [oops\n---\n", wantErr: "front matter"},
		{name: "no closing ---", data: "---\ntier: reference\n# T\n", wantErr: "no closing ---"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := ParseDoc("teams/platform/x.md", []byte(tt.data))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "teams/platform/x.md") {
					t.Fatalf("err = %v, want one naming the file and %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if d.HasFront != tt.wantFront {
				t.Errorf("HasFront = %v, want %v", d.HasFront, tt.wantFront)
			}
			var ids []string
			var valid []bool
			for _, r := range d.Rules {
				ids, valid = append(ids, r.ID), append(valid, r.Valid)
			}
			if !slices.Equal(ids, tt.wantRules) || !slices.Equal(valid, tt.wantValid) {
				t.Errorf("rules = %v %v, want %v %v", ids, valid, tt.wantRules, tt.wantValid)
			}
		})
	}
}

func TestClassify(t *testing.T) {
	tests := []struct {
		path   string
		folder Folder
		scope  string
	}{
		{"company/a.md", Company, "company"},
		{"teams/platform/rules/a.md", Team, "team:platform"},
		{"projects/billing-api/project.md", Project, "project:billing-api"},
		{"decisions/rejected/x.md", Decision, "decisions:rejected"},
		{"proposals/x.md", Proposal, "proposals"},
		{"README.md", Other, ""},
		{"teams/loose.md", Other, ""},
	}
	for _, tt := range tests {
		if f, s := classify(tt.path); f != tt.folder || s != tt.scope {
			t.Errorf("classify(%q) = %v %q, want %v %q", tt.path, f, s, tt.folder, tt.scope)
		}
	}
}

func TestLoadTree(t *testing.T) {
	fsys := fstest.MapFS{
		"README.md":                       {Data: []byte("# cairn\n")},
		"company/k.md":                    {Data: []byte(companyDoc)},
		"teams/platform/api.md":           {Data: []byte("---\ntier: recommended\n---\n- PLT1. rule\n")},
		"projects/billing-api/project.md": {Data: []byte("---\ntier: reference\nteams: [platform]\nrepos: [o/billing-api]\n---\n")},
		"projects/billing-api/bad.md":     {Data: []byte("---\ntier: [\n---\n")},
		"dist/company/ignored.md":         {Data: []byte("# ignored")},
		".github/workflows/validate.yml":  {Data: []byte("name: v")},
		"teams/platform/diagram.png":      {Data: []byte{0x89}},
	}
	tr, err := LoadTree(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, d := range tr.Docs {
		paths = append(paths, d.Path)
	}
	wantDocs := []string{"README.md", "company/k.md", "projects/billing-api/bad.md", "projects/billing-api/project.md", "teams/platform/api.md"}
	if !slices.Equal(paths, wantDocs) {
		t.Errorf("docs = %v, want %v", paths, wantDocs)
	}
	if len(tr.Files) != 6 || tr.Files[len(tr.Files)-1] != "teams/platform/diagram.png" {
		t.Errorf("files = %v, want the 6 files outside dist/ and .github/", tr.Files)
	}
	if len(tr.ParseErrors) != 1 || !strings.Contains(tr.ParseErrors[0].Error(), "bad.md") {
		t.Errorf("parse errors = %v, want one for bad.md", tr.ParseErrors)
	}
	if got := tr.Teams(); !slices.Equal(got, []string{"platform"}) {
		t.Errorf("Teams() = %v", got)
	}
	if got := tr.Projects(); !slices.Equal(got, []string{"billing-api"}) {
		t.Errorf("Projects() = %v", got)
	}
	for _, d := range tr.Docs {
		if d.Path == "projects/billing-api/project.md" && (!slices.Equal(d.Front.Teams, []string{"platform"}) || !slices.Equal(d.Front.Repos, []string{"o/billing-api"})) {
			t.Errorf("project.md front = %+v", d.Front)
		}
	}
}
