package review_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/review"
	"github.com/fikrimohammad/cairn/internal/validate"
)

var today = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func proposal(front, title, body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\n" + front + "---\n\n# " + title + "\n\n" + body + "\n\nEvidence: review of PR 42.\n")}
}

// fixture has one proposal for every row of the routing table, plus one still pending.
func fixture() fstest.MapFS {
	return fstest.MapFS{
		"README.md":                       {Data: []byte("# cairn\n")},
		"CODEOWNERS":                      {Data: []byte("* @owner\n")},
		"company/knowledge-precedence.md": {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n- KP1. Specific wins.\n- KP2. Memory is advisory.\n")},
		"teams/backend/go.md": {Data: []byte("---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n# Go\n\n" +
			"- BE1. Integration tests skip without their environment variable,\n  so go test stays hermetic.\n- BE2. No fire-and-forget goroutines.\n- BE3. No in-band sentinels.\n")},
		"teams/backend/style.md":  {Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Style\n\n- BE4. Mirror test files.\n\nSources: Go wiki.\n")},
		"projects/api/project.md": {Data: []byte("---\ntier: reference\ndecided: 2026-12-04\nteams: [backend]\nrepos: [owner/api]\n---\n\n# API\n")},

		"proposals/add-style.md": proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE9\ntier: recommended\nstatus: accepted\n",
			"Name test helpers", "- BE9. Test helpers call t.Helper()."),
		"proposals/add-db.md": proposal("kind: new\ntarget: teams/backend/db.md\nrule_id: BE10\ntier: mandatory\ncheck: agent\nstatus: accepted\n",
			"Database rules", "- BE10. Every query has a deadline."),
		"proposals/narrow-be1.md": proposal("kind: change\nrule_id: BE1\nnarrows: true\nstatus: accepted\n",
			"Narrow BE1", "- BE1. Integration tests skip without their environment variable."),
		"proposals/retire-be2.md": proposal("kind: retire\nrule_id: BE2\nstatus: accepted\n", "Retire BE2", ""),
		"proposals/reject-mocks.md": proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE11\ntier: recommended\nstatus: rejected\n"+
			"reason: \"EP8 already covers it: interfaces only for real seams\"\npin: true\nsupporters: [\"project:api\"]\n",
			"Interfaces for every dependency", "- BE11. Put an interface in front of every dependency for mocks."),
		"proposals/defer-otel.md": proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE12\ntier: recommended\nstatus: deferred\nrevisit: 2027-01-15\n",
			"Span names", "- BE12. Name spans after the operation."),
		"proposals/pending-x.md": proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE13\ntier: recommended\nstatus: pending\n",
			"Pending", "- BE13. Not decided yet."),
	}
}

func load(t *testing.T, fsys fstest.MapFS) *knowledge.Tree {
	t.Helper()
	tr, err := knowledge.LoadTree(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// apply runs ops against a copy of fsys.
func apply(fsys fstest.MapFS, ops []review.Op) fstest.MapFS {
	out := maps.Clone(fsys)
	for _, op := range ops {
		switch op.Kind {
		case "write":
			out[op.To] = &fstest.MapFile{Data: []byte(op.Content)}
		case "move":
			delete(out, op.From)
			out[op.To] = &fstest.MapFile{Data: []byte(op.Content)}
		case "delete":
			delete(out, op.From)
		}
	}
	return out
}

func TestRouteEveryRow(t *testing.T) {
	ops, err := review.Route(load(t, fixture()), today)
	if err != nil {
		t.Fatal(err)
	}
	got := apply(fixture(), ops)
	file := func(p string) string {
		t.Helper()
		f, ok := got[p]
		if !ok {
			t.Fatalf("%s is missing; files: %v", p, slices.Sorted(maps.Keys(got)))
		}
		return string(f.Data)
	}

	if want := "---\ntier: recommended\ndecided: 2026-12-10\n---\n\n# Style\n\n- BE4. Mirror test files.\n- BE9. Test helpers call t.Helper().\n\nSources: Go wiki.\n"; file("teams/backend/style.md") != want {
		t.Errorf("accepted new into an existing file:\n%s\nwant:\n%s", file("teams/backend/style.md"), want)
	}
	if want := "---\ntier: mandatory\ndecided: 2026-12-10\nreview_by: 2027-06-10\ncheck: agent\n---\n\n# Database rules\n\n- BE10. Every query has a deadline.\n"; file("teams/backend/db.md") != want {
		t.Errorf("accepted new into a new mandatory file:\n%s\nwant:\n%s", file("teams/backend/db.md"), want)
	}
	if want := "---\ntier: mandatory\ndecided: 2026-12-10\nreview_by: 2027-06-10\ncheck: agent\nsupersedes: BE1@2026-12-04\n---\n\n# Go\n\n" +
		"- BE1. Integration tests skip without their environment variable.\n- BE3. No in-band sentinels.\n"; file("teams/backend/go.md") != want {
		t.Errorf("accepted change and retire:\n%s\nwant:\n%s", file("teams/backend/go.md"), want)
	}

	be1 := file("decisions/superseded/BE1-2026-12-04.md")
	for _, s := range []string{"superseded_by: BE1@2026-12-10", "pin: true", "rule_id: BE1", "# Retired: BE1 as decided 2026-12-04",
		"do not apply the old version: BE1. Integration tests skip without their environment variable, so go test stays hermetic."} {
		if !strings.Contains(be1, s) {
			t.Errorf("superseded BE1 record lacks %q:\n%s", s, be1)
		}
	}
	be2 := file("decisions/superseded/BE2-2026-12-04.md")
	for _, s := range []string{"superseded_by: none", "pin: true", "retired on 2026-12-10"} {
		if !strings.Contains(be2, s) {
			t.Errorf("retired BE2 record lacks %q:\n%s", s, be2)
		}
	}
	rej := file("decisions/rejected/reject-mocks.md")
	for _, s := range []string{"status: rejected", "decided: \"2026-12-10\"", "pin: true", "project:api", "# Rejected: Interfaces for every dependency",
		"Decision: rejected. EP8 already covers it", "Evidence: review of PR 42."} {
		if !strings.Contains(rej, s) {
			t.Errorf("rejected record lacks %q:\n%s", s, rej)
		}
	}
	if def := file("decisions/deferred/defer-otel.md"); !strings.Contains(def, "revisit: \"2027-01-15\"") || !strings.Contains(def, "Decision: deferred until 2027-01-15.") {
		t.Errorf("deferred record:\n%s", def)
	}

	var left []string
	for p := range got {
		if strings.HasPrefix(p, "proposals/") {
			left = append(left, p)
		}
	}
	if !slices.Equal(left, []string{"proposals/pending-x.md"}) {
		t.Errorf("proposals left = %v, want only the pending one", left)
	}

	routed := load(t, got)
	if findings := validate.Run(routed); len(findings) != 0 {
		t.Errorf("the routed tree fails validate: %v", findings)
	}
	if again, err := review.Route(routed, today.AddDate(0, 0, 1)); err != nil || len(again) != 0 {
		t.Errorf("routing a routed tree = %v, %v; want no operations", again, err)
	}
	chain := routed.Chains("v2026.12.10")["api"]
	for _, s := range []string{"- RETIRED: BE2 as decided 2026-12-04.", "- RETIRED: BE1 as decided 2026-12-04.", "- REJECTED: Interfaces for every dependency."} {
		if !strings.Contains(chain, s) {
			t.Errorf("chain lacks %q:\n%s", s, chain)
		}
	}
	if strings.Contains(chain, "BE2. No fire-and-forget") && !strings.Contains(chain, "RETIRED") {
		t.Error("the retired rule is still pinned as a rule")
	}
}

func TestRouteRefusals(t *testing.T) {
	tests := []struct {
		name     string
		proposal *fstest.MapFile
		want     string
	}{
		{"tier differs from the target file", proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE20\ntier: mandatory\nstatus: accepted\n", "T", "- BE20. x."),
			"is tier recommended, the proposal is mandatory"},
		{"new mandatory file without check", proposal("kind: new\ntarget: teams/backend/new.md\nrule_id: BE20\ntier: mandatory\nstatus: accepted\n", "T", "- BE20. x."),
			"needs check:"},
		{"change of an unknown rule", proposal("kind: change\nrule_id: ZZ9\nstatus: accepted\n", "T", "- ZZ9. x."), "no rule ZZ9"},
		{"rejected without a reason", proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE20\ntier: recommended\nstatus: rejected\n", "T", "- BE20. x."),
			"needs a reason"},
		{"deferred without a date", proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE20\ntier: recommended\nstatus: deferred\n", "T", "- BE20. x."),
			"revisit is"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fixture()
			for p := range fsys {
				if strings.HasPrefix(p, "proposals/") {
					delete(fsys, p)
				}
			}
			fsys["proposals/x.md"] = tt.proposal
			if _, err := review.Route(load(t, fsys), today); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Route() = %v, want an error mentioning %q", err, tt.want)
			}
		})
	}
}

func TestRejectWithoutSupportersStillValidates(t *testing.T) {
	fsys := fixture()
	for p := range fsys {
		if strings.HasPrefix(p, "proposals/") {
			delete(fsys, p)
		}
	}
	fsys["proposals/solo.md"] = proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE30\ntier: recommended\nstatus: rejected\nreason: duplicate of BE4\n",
		"Solo idea", "- BE30. Something.")
	ops, err := review.Route(load(t, fsys), today)
	if err != nil {
		t.Fatal(err)
	}
	got := apply(fsys, ops)
	if rec := string(got["decisions/rejected/solo.md"].Data); !strings.Contains(rec, "supporters: []") || !strings.Contains(rec, "pin: false") {
		t.Errorf("record must carry supporters: [] and pin: false:\n%s", rec)
	}
	if f := validate.Run(load(t, got)); len(f) != 0 {
		t.Errorf("routed tree fails validate: %v", f)
	}
}

func TestReturnDeferred(t *testing.T) {
	ops, err := review.Route(load(t, fixture()), today)
	if err != nil {
		t.Fatal(err)
	}
	routed := apply(fixture(), ops) // holds decisions/deferred/defer-otel.md, revisit 2027-01-15
	if got := review.ReturnDeferred(load(t, routed), time.Date(2027, 1, 14, 0, 0, 0, 0, time.UTC)); len(got) != 0 {
		t.Errorf("before the revisit date: %v, want nothing", got)
	}
	back := review.ReturnDeferred(load(t, routed), time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC))
	if len(back) != 1 || back[0].From != "decisions/deferred/defer-otel.md" || back[0].To != "proposals/defer-otel.md" {
		t.Fatalf("on the revisit date: %+v", back)
	}
	returned := apply(routed, back)
	p := string(returned["proposals/defer-otel.md"].Data)
	for _, s := range []string{"status: pending", "rule_id: BE12", "# Span names", "- BE12. Name spans after the operation.", "Evidence: review of PR 42."} {
		if !strings.Contains(p, s) {
			t.Errorf("returned proposal lacks %q:\n%s", s, p)
		}
	}
	if strings.Contains(p, "Decision: deferred") {
		t.Errorf("the deferral decision came back with the proposal:\n%s", p)
	}
	if f := validate.Run(load(t, returned)); len(f) != 0 {
		t.Errorf("returned tree fails validate: %v", f)
	}
}

// TestRetireDropsEmptySection: retiring a section's last rule removes its heading; a section with rules or text left keeps it.
func TestRetireDropsEmptySection(t *testing.T) {
	doc := "---\ntier: recommended\ndecided: 2026-12-04\n---\n\n# Go\n\nIntro.\n\n" +
		"## Lint\n- BE5. Lint clean,\n  with no nolint.\n\n" +
		"## Errors\n- BE6. Handle once.\n- BE8. Wrap with care.\n\n" +
		"## Notes\n- BE9. Note.\n\nSources: Go wiki.\n\n" +
		"## Tail\n- BE7. Last.\n"
	fsys := fstest.MapFS{
		"README.md":           {Data: []byte("# cairn\n")},
		"CODEOWNERS":          {Data: []byte("* @owner\n")},
		"teams/backend/go.md": {Data: []byte(doc)},
	}
	for _, id := range []string{"BE5", "BE6", "BE9", "BE7"} {
		fsys["proposals/retire-"+strings.ToLower(id)+".md"] = proposal("kind: retire\nrule_id: "+id+"\nstatus: accepted\n", "Retire "+id, "")
	}
	ops, err := review.Route(load(t, fsys), today)
	if err != nil {
		t.Fatal(err)
	}
	got := string(apply(fsys, ops)["teams/backend/go.md"].Data)
	want := "---\ntier: recommended\ndecided: 2026-12-10\n---\n\n# Go\n\nIntro.\n\n" +
		"## Errors\n- BE8. Wrap with care.\n\n" +
		"## Notes\n\nSources: Go wiki.\n"
	if got != want {
		t.Errorf("after retiring BE5, BE6, BE9 and BE7:\n%s\nwant:\n%s", got, want)
	}
}
