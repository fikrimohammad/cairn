package validate

import (
	"fmt"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/review"
)

func init() { checks = append(checks, proposalFront, unrouted, proposalIDs) }

var statuses = map[string]bool{"": true, review.Pending: true, review.Accepted: true, review.Rejected: true, review.Deferred: true}

// proposalFront is V11: every file under proposals/ has valid proposal front matter.
func proposalFront(t *knowledge.Tree) []Finding {
	var out []Finding
	for _, p := range review.Proposals(t) {
		f, where := p.Front(), p.Doc.Path
		add := func(format string, a ...any) { out = append(out, Finding{"V11", where, fmt.Sprintf(format, a...)}) }
		if !p.Doc.HasFront {
			add("missing front matter")
			continue
		}
		switch f.Kind {
		case review.KindNew, review.KindChange, review.KindRetire:
		default:
			add("kind is %q, want new, change or retire", f.Kind)
		}
		if !knowledge.IDPattern.MatchString(f.RuleID) {
			add("rule_id %q is not a rule id", f.RuleID)
		}
		if !statuses[f.Status] {
			add("status is %q, want pending, accepted, rejected or deferred", f.Status)
		}
		if f.Kind == review.KindNew {
			if folder, _ := knowledge.Classify(f.Target); (folder != knowledge.Company && folder != knowledge.Team &&
				folder != knowledge.Project) || !strings.HasSuffix(f.Target, ".md") {
				add("target %q must be a .md file under company/, teams/<team>/ or projects/<project>/", f.Target)
			}
			if !tiers[f.Tier] {
				add("tier is %q, want mandatory, recommended or reference", f.Tier)
			}
		}
		if f.Kind != review.KindRetire && p.Bullet == "" {
			add("no rule bullet with id %s in the body", f.RuleID)
		}
		if f.Status == review.Rejected && strings.TrimSpace(f.Reason) == "" {
			add("a rejected proposal needs a reason")
		}
		if f.Status == review.Deferred {
			if _, err := time.Parse("2006-01-02", f.Revisit); err != nil {
				add("a deferred proposal needs revisit: YYYY-MM-DD, got %q", f.Revisit)
			}
		}
	}
	return out
}

// undecided is V12 (only with Options.RequireDecided): no proposal is still pending.
func undecided(t *knowledge.Tree) []Finding {
	var out []Finding
	for _, p := range review.Proposals(t) {
		if p.Status() == review.Pending {
			out = append(out, Finding{"V12", p.Doc.Path, "undecided proposal: " + p.Slug +
				" (set status:, or comment /accept, /reject or /defer)"})
		}
	}
	return out
}

// unrouted is V13: a decided proposal has been routed out of proposals/.
func unrouted(t *knowledge.Tree) []Finding {
	var out []Finding
	for _, p := range review.Proposals(t) {
		if s := p.Status(); s != review.Pending {
			out = append(out, Finding{"V13", p.Doc.Path, s + " but not routed yet: run cairn route (the route workflow does it in the PR)"})
		}
	}
	return out
}

// proposalIDs is V14: change and retire name an existing rule; new uses an id never used before.
func proposalIDs(t *knowledge.Tree) []Finding {
	live := map[string]bool{}
	used := map[string]string{} // id → where it is (or was) used
	for _, d := range t.Docs {
		switch d.Folder {
		case knowledge.Company, knowledge.Team, knowledge.Project:
			for _, r := range d.Rules {
				live[r.ID], used[r.ID] = true, d.Path
			}
		case knowledge.Decision:
			if id := d.Front.RuleID; id != "" {
				used[id] = d.Path
			}
		}
	}
	var out []Finding
	newIDs := map[string]string{}
	for _, p := range review.Proposals(t) {
		f := p.Front()
		switch f.Kind {
		case review.KindChange, review.KindRetire:
			if !live[f.RuleID] {
				out = append(out, Finding{"V14", p.Doc.Path, fmt.Sprintf("%s %s: no such rule in company/, teams/ or projects/", f.Kind, f.RuleID)})
			}
		case review.KindNew:
			if where, ok := used[f.RuleID]; ok {
				out = append(out, Finding{"V14", p.Doc.Path, fmt.Sprintf("new %s: the id is already used in %s; ids are never reused", f.RuleID, where)})
			} else if other, ok := newIDs[f.RuleID]; ok {
				out = append(out, Finding{"V14", p.Doc.Path, fmt.Sprintf("new %s: %s proposes the same id", f.RuleID, other)})
			}
			newIDs[f.RuleID] = p.Doc.Path
		}
	}
	return out
}
