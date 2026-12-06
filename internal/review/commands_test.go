package review_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/review"
	"github.com/fikrimohammad/cairn/internal/validate"
)

// pendingFixture is the routing fixture with three undecided proposals in place of the decided ones.
func pendingFixture() fstest.MapFS {
	fsys := fixture()
	for p := range fsys {
		if strings.HasPrefix(p, "proposals/") {
			delete(fsys, p)
		}
	}
	fsys["proposals/helpers.md"] = proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE9\ntier: reference\nstatus: pending\n",
		"Name test helpers", "- BE9. Test helpers call t.Helper().")
	fsys["proposals/mocks.md"] = proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE11\ntier: recommended\nstatus: pending\nsupporters: [\"project:api\"]\n",
		"Interfaces for every dependency", "- BE11. Put an interface in front of every dependency for mocks.")
	fsys["proposals/spans.md"] = proposal("kind: new\ntarget: teams/backend/style.md\nrule_id: BE12\ntier: recommended\nstatus: pending\n",
		"Span names", "- BE12. Name spans after the operation.")
	return fsys
}

func TestOwners(t *testing.T) {
	got := review.Owners("# owners\n* @alice @org/platform-team\ndocs/ @bob # docs\n")
	if !slices.Equal(got, []string{"alice", "bob"}) {
		t.Errorf("Owners() = %v", got)
	}
}

func TestCommandsThenRoute(t *testing.T) {
	fsys := pendingFixture()
	body := "Looks good overall.\n" +
		"/accept helpers tier=recommended\n" +
		"/reject mocks reason: EP8 covers it: interfaces only for real seams pin\n" +
		"/defer spans until: 2027-01-15\n" +
		"/retire BE2 reason: replaced by the errgroup convention\n"
	res := review.Commands(load(t, fsys), "owner", []string{"owner"}, body, today)
	want := []string{"Accepted helpers (tier=recommended).", "Rejected mocks (pinned): EP8 covers it: interfaces only for real seams",
		"Deferred spans until 2027-01-15.", "Retiring BE2: replaced by the errgroup convention"}
	if !slices.Equal(res.Replies, want) {
		t.Fatalf("replies = %q\nwant %q", res.Replies, want)
	}
	commanded := apply(fsys, res.Ops)
	if f := validate.RunWith(load(t, commanded), validate.Options{RequireDecided: true}); hasCheck(f, "V12") {
		t.Errorf("a proposal is still pending after the commands: %v", f)
	}

	ops, err := review.Route(load(t, commanded), today)
	if err != nil {
		t.Fatal(err)
	}
	routed := apply(commanded, ops)
	tree := load(t, routed)
	if f := validate.Run(tree); len(f) != 0 {
		t.Errorf("routed tree fails validate: %v", f)
	}
	if style := string(routed["teams/backend/style.md"].Data); !strings.Contains(style, "- BE9. Test helpers call t.Helper().") {
		t.Errorf("accepted rule missing:\n%s", style)
	}
	if rej := string(routed["decisions/rejected/mocks.md"].Data); !strings.Contains(rej, "pin: true") || !strings.Contains(rej, "EP8 covers it") {
		t.Errorf("rejected record:\n%s", rej)
	}
	if _, ok := routed["decisions/deferred/spans.md"]; !ok {
		t.Error("deferred record missing")
	}
	chain := tree.Chains("v2026.12.10")["api"]
	for _, s := range []string{"- REJECTED: Interfaces for every dependency. rejected. EP8 covers it",
		"- RETIRED: BE2 as decided 2026-12-04. retired on 2026-12-10 (replaced by the errgroup convention)"} {
		if !strings.Contains(chain, s) {
			t.Errorf("chain lacks %q:\n%s", s, chain)
		}
	}
}

func TestCommandRefusals(t *testing.T) {
	tree := load(t, pendingFixture())
	tests := []struct {
		name, author, body, want string
	}{
		{"commenter not in CODEOWNERS", "mallory", "/accept helpers", "Refused: @mallory is not in CODEOWNERS"},
		{"unknown slug", "owner", "/accept nope", `no proposal "nope"`},
		{"bad tier", "owner", "/accept helpers tier=optional", "tier must be mandatory, recommended or reference"},
		{"reject without a reason", "owner", "/reject mocks reason: ", "needs a reason"},
		{"defer to a past date", "owner", "/defer spans until: 2026-01-01", "until must be a future date"},
		{"retire an unknown rule", "owner", "/retire ZZ9 reason: x", "no rule ZZ9"},
		{"malformed command", "owner", "/reject mocks because it's wrong", "expected `/accept"},
		{"not a cairn command", "owner", "/lgtm", "not a cairn command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := review.Commands(tree, tt.author, []string{"owner"}, tt.body, today)
			if len(res.Replies) != 1 || !strings.Contains(res.Replies[0], tt.want) {
				t.Errorf("replies = %q, want one mentioning %q", res.Replies, tt.want)
			}
			if len(res.Ops) != 0 {
				t.Errorf("a refused command changed files: %v", res.Ops)
			}
		})
	}
	if res := review.Commands(tree, "owner", []string{"owner"}, "Just a review comment.", today); len(res.Replies) != 0 || len(res.Ops) != 0 {
		t.Errorf("a comment without commands = %+v, want nothing", res)
	}
}

func hasCheck(findings []validate.Finding, check string) bool {
	for _, f := range findings {
		if f.Check == check {
			return true
		}
	}
	return false
}
