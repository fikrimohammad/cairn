package rules

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

func TestParts(t *testing.T) {
	long := strings.Repeat("word ", 30)
	fs := fstest.MapFS{
		"company/reliability.md":  {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Reliability\n\n- REL1. Every outbound call\n  runs under a deadline.\n")},
		"company/style.md":        {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Style\n\n- ST1. " + long + "\n- ST2. " + long + "\n- ST3. " + long + "\n")},
		"teams/web/ui.md":         {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# UI\n\n- UI1. Use semantic HTML.\n")},
		"projects/api/project.md": {Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nteams: [backend]\nrepos: [owner/api]\n---\n\n# API\n")},
		"projects/api/limits.md":  {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Limits\n\n- APL1. Page size is at most 100.\n")},
	}
	tree, err := knowledge.LoadTree(fs)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Parts(tree, "owner/other", "v1", Limit); ok {
		t.Error("an unmapped repo has rules")
	}

	all, _ := Parts(tree, "owner/api", "v1", Limit)
	if len(all) != 1 {
		t.Fatalf("got %d parts, want 1", len(all))
	}
	text := all[0]
	for _, want := range []string{"# Rules for owner/api (knowledge release v1, part 1 of 1)",
		"## Reliability (mandatory, company/reliability.md)\n- REL1. Every outbound call runs under a deadline.\n",
		"## Limits (recommended, projects/api/limits.md)\n- APL1. Page size is at most 100.\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("rules lack %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "UI1") || strings.Contains(text, "## API") {
		t.Errorf("another team's rules, or a document without rules:\n%s", text)
	}
	if strings.Index(text, "REL1") > strings.Index(text, "ST1") {
		t.Error("the mandatory document isn't first")
	}

	// A small limit splits between rules, repeats the document's heading, and numbers the parts.
	parts, _ := Parts(tree, "owner/api", "v1", 900)
	if len(parts) < 2 {
		t.Fatalf("got %d parts at limit 900, want several", len(parts))
	}
	joined := strings.Join(parts, "")
	for _, r := range []string{"REL1.", "ST1.", "ST2.", "ST3.", "APL1."} {
		if strings.Count(joined, "- "+r) != 1 {
			t.Errorf("%s appears %d times across the parts, want once", r, strings.Count(joined, "- "+r))
		}
	}
	for i, p := range parts {
		if len(p) > 900 {
			t.Errorf("part %d is %d characters, over the limit", i+1, len(p))
		}
		if !strings.Contains(p, "part "+string(rune('1'+i))+" of ") {
			t.Errorf("part %d isn't numbered:\n%s", i+1, p)
		}
	}
	if !strings.Contains(joined, "(continued)") {
		t.Errorf("a document split across parts doesn't repeat its heading:\n%s", joined)
	}
}
