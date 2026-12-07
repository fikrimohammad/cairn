package validate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/promote"
	"github.com/fikrimohammad/cairn/internal/review"
)

// auto is V15, for a PR labelled auto (the bot merges it unreviewed): every proposal still in the tree is accepted,
// low risk by the gate and aimed at teams/ or projects/; and compared with base, the PR changes only proposals/ and
// non-mandatory teams/ and projects/ documents, and only by adding rules. Routing moves accepted proposals into
// their targets, so after it the second half is what still holds the PR to low risk.
func auto(t, base *knowledge.Tree) []Finding {
	var out []Finding
	add := func(where, format string, a ...any) {
		out = append(out, Finding{"V15", where, fmt.Sprintf(format, a...)})
	}
	for _, p := range review.Proposals(t) {
		f := p.Front()
		if p.Status() != review.Accepted || f.Risk != "low" {
			add(p.Doc.Path, "an auto PR holds only accepted, risk: low proposals (status %q, risk %q)", p.Status(), f.Risk)
		}
		if !strings.HasPrefix(f.Target, "teams/") && !strings.HasPrefix(f.Target, "projects/") {
			add(p.Doc.Path, "an auto proposal targets teams/ or projects/, not %q", f.Target)
		}
		if risk, reasons := promote.Gate(promote.Item{Type: f.Type, Kind: f.Kind, Tier: f.Tier, Target: f.Target,
			ConflictsWith: f.ConflictsWith, Topics: f.Topics}); risk != "low" {
			add(p.Doc.Path, "high risk by the gate (%s): it needs the expert PR", strings.Join(reasons, "; "))
		}
	}
	docs := func(tr *knowledge.Tree) map[string]knowledge.Doc {
		m := map[string]knowledge.Doc{}
		for _, d := range tr.Docs {
			m[d.Path] = d
		}
		return m
	}
	before, after := docs(base), docs(t)
	changed := map[string]bool{}
	inBase, inHead := map[string]bool{}, map[string]bool{}
	for _, f := range base.Files {
		inBase[f], changed[f] = true, true
	}
	for _, f := range t.Files {
		inHead[f] = true
		changed[f] = !inBase[f] || before[f].Source != after[f].Source // non-.md files: only adding or removing counts
	}
	for _, f := range slices.Sorted(maps.Keys(changed)) {
		if !changed[f] {
			continue
		}
		b, a := before[f], after[f]
		switch {
		case strings.HasPrefix(f, "proposals/"):
		case !strings.HasPrefix(f, "teams/") && !strings.HasPrefix(f, "projects/") || !strings.HasSuffix(f, ".md"):
			add(f, "an auto PR changes only proposals/ and documents under teams/ and projects/")
		case !inHead[f]:
			add(f, "an auto PR never deletes a document")
		case a.Front.Tier == "mandatory" || inBase[f] && b.Front.Tier == "mandatory":
			add(f, "an auto PR never changes a mandatory document")
		case inBase[f]:
			for _, r := range b.Rules {
				if !slices.ContainsFunc(a.Rules, func(n knowledge.Rule) bool { return n.ID == r.ID && n.Text == r.Text }) {
					add(f, "an auto PR only adds rules; %s was changed or removed", r.ID)
				}
			}
		}
	}
	return out
}
