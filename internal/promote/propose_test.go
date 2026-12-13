package promote_test

import (
	"flag"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/promote"
	"github.com/fikrimohammad/cairn/internal/review"
	"github.com/fikrimohammad/cairn/internal/validate"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var today = time.Date(2027, 7, 1, 7, 0, 0, 0, time.UTC)

// release is the knowledge a run sees: a mandatory company document past review_by, a recommended team document,
// a project, and a rejection that used the id GO4.
func release() fstest.MapFS {
	return fstest.MapFS{
		"company/knowledge-precedence.md": {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\n---\n\n# Precedence\n\n- KP1. The more specific scope wins.\n- KP2. Memory is advisory.\n")},
		"teams/backend/go.md":             {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Go\n\n- GO1. Wrap errors with context.\n- GO2. Pass a context first.\n- GO3. Close what you open.\n")},
		"projects/api/project.md":         {Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nteams: [backend]\nrepos: [owner/api]\n---\n\n# API\n")},
		"decisions/rejected/mock.md":      {Data: []byte("---\nstatus: rejected\ndecided: 2026-12-05\nreason: x\npin: true\nsupporters: []\nkind: new\nrule_id: GO4\n---\n\n# Rejected: Mock everything\n\nDecision: rejected.\n")},
	}
}

func items() []promote.Item {
	newRule := func(title, text, target, tier, id string) promote.Item {
		return promote.Item{Type: "new_rule", Kind: "new", RuleID: id, Title: title, Text: text, Target: target, Tier: tier,
			Supporters: []string{"project:api"}, Evidence: "Seen in review.", Reason: "Stated as binding."}
	}
	stream := newRule("Stream rows", "Stream rows;\n  never load a whole file.", "teams/backend/go.md", "reference", "GO2")
	errs := newRule("Error codes", "Errors carry a stable code.", "projects/api/errors.md", "reference", "API1")
	money := newRule("Refund before notify", "Build the notification before moving money.", "teams/backend/go.md", "recommended", "GO9")
	money.Topics = []string{"money"}
	tabs := newRule("Indent with tabs", "Indent with tabs.", "teams/backend/style.md", "recommended", "ST1")
	spaces := tabs
	spaces.Text, spaces.Supporters = "Indent with four spaces.", []string{"project:web"}
	tabs.Type, spaces.Type = "open_contradiction", "open_contradiction"
	change := newRule("Wrap errors once", "Wrap an error once, where it is first returned.", "teams/backend/go.md", "recommended", "GO1")
	change.Kind = "change"
	var extra []promote.Item
	for _, n := range []string{"one", "two", "three"} {
		it := newRule("Company rule "+n, "Company rule "+n+".", "company/knowledge-precedence.md", "recommended", "KP9")
		extra = append(extra, it)
	}
	return append([]promote.Item{
		stream, errs, money, tabs, spaces, change,
		{Type: "new_rule", Kind: "retire", RuleID: "ZZ9", Title: "Retire a ghost", Target: "teams/backend/go.md", Reason: "Obsolete."},
		newRule("Nowhere", "x.", "docs/notes.md", "recommended", "NW1"),
		newRule("Unknown project", "x.", "projects/web/build.md", "recommended", "WB1"),
		newRule("Buffer 4 KB", "Keep the default writer buffer at 4 KB; larger ones hurt small writes.", "projects/api/project.md", "recommended", "APB1"),
		{Type: "already_covered", Title: "Specific wins", CoveredBy: "company/knowledge-precedence.md KP1", Reason: "KP1 says it."},
		{Type: "habit", Title: "Run the tests", Reason: "The agent's own practice."},
	}, extra...)
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs (go test -update to rewrite):\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func TestBuild(t *testing.T) {
	tree, err := knowledge.LoadTree(release())
	if err != nil {
		t.Fatal(err)
	}
	plan := promote.Build(tree, items(), today)

	ids := func(ps []promote.Proposal) (out []string) {
		for _, p := range ps {
			out = append(out, p.Item.RuleID+"@"+p.Path)
		}
		return out
	}
	if got := strings.Join(ids(plan.Auto), " "); got != "GO5@proposals/stream-rows.md API1@proposals/error-codes.md APB1@proposals/buffer-4-kb.md" {
		t.Errorf("auto = %s; want GO5 (GO2 is live, GO4 was rejected), API1 in a new file and APB1 beside project.md", got)
	}
	if got := plan.Auto[2].Item.Target; got != "projects/api/conventions.md" {
		t.Errorf("a rule aimed at project.md targets %s, want projects/api/conventions.md", got)
	}
	if got := strings.Join(ids(plan.Expert), " "); got != "GO6@proposals/refund-before-notify.md ST1@proposals/indent-with-tabs.md "+
		"ST2@proposals/indent-with-tabs-2.md GO1@proposals/wrap-errors-once.md KP3@proposals/company-rule-one.md" {
		t.Errorf("expert = %s", got)
	}
	if got := strings.Join(ids(plan.Waiting), " "); got != "KP4@proposals/company-rule-two.md KP5@proposals/company-rule-three.md" {
		t.Errorf("waiting = %s", got)
	}
	if plan.Auto[0].Item.Tier != "recommended" {
		t.Errorf("stream rows tier = %s, want the target's recommended", plan.Auto[0].Item.Tier)
	}
	if len(plan.Skipped) != 5 || len(plan.Due) != 1 || plan.Due[0].Path != "company/knowledge-precedence.md" {
		t.Errorf("skipped %d (want 5), due %+v", len(plan.Skipped), plan.Due)
	}

	golden(t, "auto-body.md", plan.AutoBody())
	golden(t, "expert-body.md", plan.ExpertBody())
	golden(t, "proposal-low.md", plan.Auto[0].Content)
	golden(t, "proposal-high.md", plan.Expert[0].Content)

	// The auto PR as the bot would open it: V15 passes before and after routing, and the routed tree validates.
	base, head := release(), maps.Clone(release())
	for _, p := range plan.Auto {
		head[p.Path] = &fstest.MapFile{Data: []byte(p.Content)}
	}
	baseTree, _ := knowledge.LoadTree(base)
	headTree, _ := knowledge.LoadTree(head)
	if f := validate.RunWith(headTree, validate.Options{AutoBase: baseTree}); hasV(f, "V11", "V14", "V15") {
		t.Errorf("the auto PR's first commit: %v", f)
	}
	ops, err := review.Route(headTree, today)
	if err != nil {
		t.Fatal(err)
	}
	routed := maps.Clone(head)
	for _, op := range ops {
		if op.From != "" {
			delete(routed, op.From)
		}
		if op.To != "" {
			routed[op.To] = &fstest.MapFile{Data: []byte(op.Content)}
		}
	}
	routedTree, _ := knowledge.LoadTree(routed)
	if f := validate.RunWith(routedTree, validate.Options{AutoBase: baseTree}); len(f) != 0 {
		t.Errorf("the routed auto PR: %v", f)
	}

	// The expert PR: valid pending proposals, every one high risk by V15's reading of the file.
	expert := maps.Clone(release())
	for _, p := range append(plan.Expert, plan.Waiting...) {
		expert[p.Path] = &fstest.MapFile{Data: []byte(p.Content)}
	}
	expertTree, _ := knowledge.LoadTree(expert)
	if f := validate.Run(expertTree); hasV(f, "V11", "V14") {
		t.Errorf("the expert PR's proposals: %v", f)
	}
	if f := validate.RunWith(expertTree, validate.Options{AutoBase: baseTree}); !hasV(f, "V15") {
		t.Error("V15 accepted the expert proposals in an auto PR")
	}
}

func TestBuildNothing(t *testing.T) {
	tree, _ := knowledge.LoadTree(release())
	plan := promote.Build(tree, []promote.Item{{Type: "habit", Title: "x", Reason: "y"}}, today)
	if !plan.Empty() {
		t.Errorf("a run with only a habit = %+v, want no PR", plan)
	}
}

func hasV(findings []validate.Finding, checks ...string) bool {
	for _, f := range findings {
		if slices.Contains(checks, f.Check) {
			return true
		}
	}
	return false
}
