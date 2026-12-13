// Package rules renders the rules that apply to one repo as text for an agent's session (cairn rules), in parts that
// each fit a session-start hook's output limit.
package rules

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/report"
)

// Limit is Claude Code's cap on one hook's output, less a margin: above 10,000 characters the session sees only a
// preview.
const Limit = 9500

const preamble = `# Rules for %s (knowledge release %s, part %d of %d)

These rules apply to this repository; they come from the organization's knowledge repo. Follow every mandatory rule.
Follow a recommended rule unless the code states why not; reference documents are background. When a choice in your
change depends on a rule, name the rule's id.
`

var tierOrder = map[string]int{"mandatory": 0, "recommended": 1, "reference": 2}

// Parts returns the rules for repo, mandatory documents first, split into parts of at most limit characters (a rule
// is never split); ok is false when no project lists repo.
func Parts(t *knowledge.Tree, repo, tag string, limit int) (parts []string, ok bool) {
	docs, ok := t.RepoDocs(repo)
	if !ok {
		return nil, false
	}
	slices.SortStableFunc(docs, func(a, b knowledge.Doc) int {
		return cmp.Compare(tierOrder[a.Front.Tier], tierOrder[b.Front.Tier])
	})
	room := limit - len(fmt.Sprintf(preamble, repo, tag, 99, 99))
	var bodies []string
	var cur strings.Builder
	for _, d := range docs {
		if len(d.Rules) == 0 {
			continue
		}
		header := fmt.Sprintf("\n## %s (%s, %s)\n", d.Title, d.Front.Tier, d.Path)
		for i, r := range d.Rules {
			line := "- " + report.OneLine(r.Text) + "\n"
			if i == 0 {
				line = header + line
			}
			if cur.Len() > 0 && cur.Len()+len(line) > room {
				bodies = append(bodies, cur.String())
				cur.Reset()
				if i > 0 {
					line = header[:len(header)-1] + " (continued)\n" + line
				}
			}
			cur.WriteString(line)
		}
	}
	if cur.Len() > 0 {
		bodies = append(bodies, cur.String())
	}
	for i, b := range bodies {
		parts = append(parts, fmt.Sprintf(preamble, repo, tag, i+1, len(bodies))+b)
	}
	return parts, true
}
