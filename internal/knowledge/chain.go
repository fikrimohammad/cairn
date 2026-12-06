package knowledge

import (
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// ChainLimit is the most characters a team's pinned chain may hold (Hindsight's MCP server instructions limit).
const ChainLimit = 4000

const (
	chainHeader = "Pinned rules (release %s). These are company MANDATORY rules: apply them in every project, even when a " +
		"TSD or PRD doesn't repeat them or orders things differently, and record any conflict."
	decisionsIntro = "\n\nRejected proposals and retired rules: do not apply these, even if your own memory says to.\n"
	overflowTail   = "\nOlder rejections are in the org-decisions knowledge bank: search it before applying a lesson the org " +
		"may have rejected."
)

// MandatoryRules returns the rules pinned for a project of these teams: company mandatory rules, then each team's
// in the order given, each in path order.
func (t *Tree) MandatoryRules(teams []string) []Rule {
	var out []Rule
	scopes := []string{"company"}
	for _, team := range teams {
		if !slices.Contains(scopes, "team:"+team) {
			scopes = append(scopes, "team:"+team)
		}
	}
	for _, scope := range scopes {
		for _, d := range t.Docs {
			if d.Scope == scope && d.Front.Tier == "mandatory" {
				out = append(out, d.Rules...)
			}
		}
	}
	return out
}

// Chains builds every project's pinned chain for a release tag: header, mandatory rules whole, then pinned decisions
// while ChainLimit allows. A chain whose mandatory rules alone exceed the limit is returned anyway (V3 reports it).
func (t *Tree) Chains(tag string) map[string]string {
	decisions := t.pinnedDecisions()
	out := map[string]string{}
	for _, p := range t.Projects() {
		pf, _ := t.ProjectFile(p) // V6 reports a missing project.md; the chain then holds company rules only
		var b strings.Builder
		b.WriteString(strings.Replace(chainHeader, "%s", tag, 1))
		b.WriteString("\n\n")
		for i, r := range t.MandatoryRules(pf.Front.Teams) {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(r.Normalized())
		}
		chain := b.String()
		var lines []string
		for i, line := range decisions {
			tail := ""
			if i < len(decisions)-1 {
				tail = overflowTail // more would follow this one; reserve room for the tail
			}
			if runes(chain+decisionsIntro+strings.Join(append(lines, line), "\n")+tail) > ChainLimit {
				break
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			chain += decisionsIntro + strings.Join(lines, "\n")
			if len(lines) < len(decisions) {
				chain += overflowTail
			}
		}
		out[p] = chain
	}
	return out
}

// pinnedDecisions lists the decision lines eligible for a chain: every rejection and every superseded rule marked
// pin: true; pin: true first, then the newest decided, then path for a stable order.
func (t *Tree) pinnedDecisions() []string {
	type item struct {
		pin           bool
		decided, path string
		line          string
	}
	items := make([]item, 0, len(t.Docs))
	for _, d := range t.Docs {
		var label, prefix string
		switch d.Scope {
		case "decisions:rejected":
			label, prefix = "REJECTED", "Rejected: "
		case "decisions:superseded":
			if d.Front.Pin == nil || !*d.Front.Pin {
				continue // a newer version on the same topic displaces it
			}
			label, prefix = "RETIRED", "Retired: "
		default:
			continue
		}
		title := strings.TrimPrefix(d.Title, prefix)
		line := "- " + label + ": " + title + ". " + decisionText(d.Body)
		items = append(items, item{d.Front.Pin != nil && *d.Front.Pin, d.Front.Decided, d.Path, strings.TrimSpace(line)})
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.pin != b.pin {
			return a.pin
		}
		if a.decided != b.decided {
			return a.decided > b.decided
		}
		return a.path < b.path
	})
	lines := make([]string, len(items))
	for i, it := range items {
		lines[i] = it.line
	}
	return lines
}

// decisionText is the "Decision:" paragraph without its label, on one line.
func decisionText(body string) string {
	_, after, ok := strings.Cut(body, "Decision:")
	if !ok {
		return ""
	}
	para, _, _ := strings.Cut(after, "\n\n")
	return strings.Join(strings.Fields(para), " ")
}

// RawBullet re-reads a rule from the document's own lines, independently of the parser's continuation rule: the
// bullet runs until a blank line, the next bullet or a heading. V4 compares it with the chain.
func (d Doc) RawBullet(r Rule) string {
	lines := strings.Split(d.Body, "\n")
	start := r.Line - d.BodyLine - 1
	if start < 0 || start >= len(lines) {
		return r.Normalized()
	}
	parts := []string{lines[start]}
	for _, l := range lines[start+1:] {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" || strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "#") {
			break
		}
		parts = append(parts, l)
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

func runes(s string) int { return utf8.RuneCountInString(s) }

// Runes counts characters the way ChainLimit is measured.
func Runes(s string) int { return runes(s) }
