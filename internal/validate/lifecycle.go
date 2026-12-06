package validate

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// reviewWindowMonths is how long a mandatory rule stays binding before its expert must re-confirm it.
const reviewWindowMonths = 6

// Builtins are the static checks `cairn check` implements (rule-checks.md); a mandatory rule may name one.
var Builtins = map[string]bool{"no-secrets": true, "no-contact-in-logs": true}

var supersedesPattern = regexp.MustCompile(`^([A-Z][A-Z0-9]*-?\d+)@(\d{4}-\d{2}-\d{2})$`)
var repoPattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

func init() { checks = append(checks, reviewDates, checkValues) }

// reviewDates is V5: review_by is after decided and at most 6 months later; supersedes names a known rule.
func reviewDates(t *knowledge.Tree) []Finding {
	var out []Finding
	known := map[string]bool{}
	for _, d := range t.Docs {
		if isRuleDoc(d) || d.Scope == "decisions:superseded" {
			for _, r := range d.Rules {
				known[r.ID] = true
			}
		}
	}
	for _, d := range t.Docs {
		if !isRuleDoc(d) {
			continue
		}
		f := d.Front
		if f.ReviewBy != "" {
			decided, err1 := time.Parse("2006-01-02", f.Decided)
			review, err2 := time.Parse("2006-01-02", f.ReviewBy)
			if err1 == nil && err2 == nil { // V1 reports unparseable dates
				limit := decided.AddDate(0, reviewWindowMonths, 0)
				switch {
				case !review.After(decided):
					out = append(out, Finding{"V5", d.Path, fmt.Sprintf("review_by %s must be after decided %s", f.ReviewBy, f.Decided)})
				case review.After(limit):
					out = append(out, Finding{"V5", d.Path, fmt.Sprintf("review_by %s is more than %d months after decided %s (latest %s)",
						f.ReviewBy, reviewWindowMonths, f.Decided, limit.Format("2006-01-02"))})
				}
			}
		}
		if f.Supersedes != "" {
			m := supersedesPattern.FindStringSubmatch(f.Supersedes)
			switch {
			case m == nil:
				out = append(out, Finding{"V5", d.Path, fmt.Sprintf("supersedes is %q, want <RULE-ID>@YYYY-MM-DD", f.Supersedes)})
			case !known[m[1]]:
				out = append(out, Finding{"V5", d.Path, fmt.Sprintf("supersedes names %s, which is neither a current nor a superseded rule", m[1])})
			}
		}
	}
	return out
}

// checkValues is V6: every mandatory document names a valid check; every project folder has a project.md naming
// existing teams and its repos.
func checkValues(t *knowledge.Tree) []Finding {
	var out []Finding
	for _, d := range t.Docs {
		if !isRuleDoc(d) || d.Front.Tier != "mandatory" || d.Front.Check == "" { // V1 reports a missing check
			continue
		}
		c := d.Front.Check
		name, isBuiltin := strings.CutPrefix(c, "builtin:")
		if c != "test" && c != "agent" && !(isBuiltin && Builtins[name]) {
			out = append(out, Finding{"V6", d.Path, fmt.Sprintf("check is %q, want test, agent or builtin:<%s>", c, strings.Join(sortedBuiltins(), "|"))})
		}
	}
	teams := map[string]bool{}
	for _, id := range t.Teams() {
		teams[id] = true
	}
	for _, p := range t.Projects() {
		d, ok := t.ProjectFile(p)
		where := "projects/" + p
		switch {
		case !ok:
			out = append(out, Finding{"V6", where, "needs a project.md naming its teams and repos"})
		case len(d.Front.Teams) == 0:
			out = append(out, Finding{"V6", d.Path, "teams lists no team"})
		case len(d.Front.Repos) == 0:
			out = append(out, Finding{"V6", d.Path, "repos lists no product repo (owner/name)"})
		default:
			for _, team := range d.Front.Teams {
				if !teams[team] {
					out = append(out, Finding{"V6", d.Path, fmt.Sprintf("team %q has no folder under teams/", team)})
				}
			}
			for _, r := range d.Front.Repos {
				if !repoPattern.MatchString(r) {
					out = append(out, Finding{"V6", d.Path, fmt.Sprintf("repo %q, want owner/name", r)})
				}
			}
		}
	}
	return out
}

func isRuleDoc(d knowledge.Doc) bool {
	return d.Folder == knowledge.Company || d.Folder == knowledge.Team || d.Folder == knowledge.Project
}

func sortedBuiltins() []string {
	names := make([]string, 0, len(Builtins))
	for n := range Builtins {
		names = append(names, n)
	}
	sortStrings(names)
	return names
}
