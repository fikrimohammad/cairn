package validate

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// budgetTag is as long as the longest release tag (vYYYY.MM.DD.NN), so the budget check is never optimistic.
const budgetTag = "v0000.00.00.00"

func init() { checks = append(checks, chainBudget, pinnedWhole) }

// chainBudget is V3: each project's pinned chain fits the MCP server instructions limit.
func chainBudget(t *knowledge.Tree) []Finding {
	var out []Finding
	for p, chain := range t.Chains(budgetTag) {
		if n := knowledge.Runes(chain); n > knowledge.ChainLimit {
			out = append(out, Finding{"V3", "projects/" + p, fmt.Sprintf(
				"pinned chain is %d characters (limit %d): re-tier before release", n, knowledge.ChainLimit)})
		}
	}
	return out
}

// pinnedWhole is V4: every mandatory rule appears in its chains whole, as read from the document's own lines.
func pinnedWhole(t *knowledge.Tree) []Finding {
	var out []Finding
	chains := t.Chains(budgetTag)
	reported := map[string]bool{}
	for _, d := range t.Docs {
		if d.Front.Tier != "mandatory" || (d.Folder != knowledge.Company && d.Folder != knowledge.Team) {
			continue
		}
		for _, r := range d.Rules {
			raw := d.RawBullet(r)
			for p, chain := range chains {
				pf, _ := t.ProjectFile(p)
				if d.Folder == knowledge.Team && !slices.Contains(pf.Front.Teams, strings.TrimPrefix(d.Scope, "team:")) {
					continue // this project's chain doesn't carry that team's rules
				}
				if !strings.Contains(chain, raw) && !reported[r.ID] {
					reported[r.ID] = true
					out = append(out, Finding{"V4", d.Path + ":" + strconv.Itoa(r.Line), r.ID + " is not pinned whole: indent its continuation lines by two spaces"})
				}
			}
		}
	}
	return out
}
