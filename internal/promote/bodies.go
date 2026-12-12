package promote

import (
	"fmt"
	"strings"
)

// AutoBody is the auto PR's description: the rules going live.
func (p Plan) AutoBody() string {
	var b strings.Builder
	b.WriteString("Low-risk rules from this week's promotion. They are accepted already: the cairn bot merges this PR " +
		"once validate passes and tags a release. Retire one later with `/retire <RULE-ID> reason: <text>` on the expert PR.\n\n")
	for _, pr := range p.Auto {
		fmt.Fprintf(&b, "- %s\n", line(pr))
	}
	return b.String()
}

// ExpertBody is the expert PR's description. A section with nothing in it is left out.
func (p Plan) ExpertBody() string {
	var b strings.Builder
	section := func(title, intro string, lines []string) {
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(&b, "## %s\n\n", title)
		if intro != "" {
			fmt.Fprintf(&b, "%s\n\n", intro)
		}
		for _, l := range lines {
			fmt.Fprintf(&b, "- %s\n", l)
		}
		b.WriteString("\n")
	}
	lines := func(ps []Proposal, suffix func(Proposal) string) []string {
		out := make([]string, 0, len(ps))
		for _, pr := range ps {
			out = append(out, line(pr)+suffix(pr))
		}
		return out
	}
	none := func(Proposal) string { return "" }
	section("Proposals", "Decide each one: edit its `status`, or comment `/accept <slug>`, `/reject <slug> reason: …` or "+
		"`/defer <slug> until: YYYY-MM-DD`.", lines(p.Expert, func(pr Proposal) string {
		return " High risk: " + strings.Join(pr.Reasons, "; ") + "."
	}))
	section("Waiting for next week", fmt.Sprintf("Over this PR's cap of %d; proposed again next week.", ExpertCap), lines(p.Waiting, none))
	section("Auto-accepted this week", "Merged by the bot in the auto PR. Retire one with `/retire <RULE-ID> reason: <text>` here.",
		lines(p.Auto, none))
	due := make([]string, 0, len(p.Due))
	for _, d := range p.Due {
		due = append(due, fmt.Sprintf("%#q: review_by %s (%s)", d.Path, d.ReviewBy, strings.Join(d.Rules, ", ")))
	}
	section("Due for review", "Mandatory rules past `review_by`: re-confirm by bumping `review_by`, or change or retire "+
		"the rule, by editing it in this PR.", due)
	skipped := make([]string, 0, len(p.Skipped))
	for _, s := range p.Skipped {
		l := fmt.Sprintf("%s (%s): %s", s.Item.Title, s.Item.Type, strings.TrimSpace(s.Reason))
		if s.Item.CoveredBy != "" {
			l += " Covered by " + s.Item.CoveredBy + "."
		}
		skipped = append(skipped, l)
	}
	section("Not proposed", "Every other digest item, with the summarizer's reason.", skipped)
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// line is one proposal in a PR body.
func line(pr Proposal) string {
	it := pr.Item
	l := fmt.Sprintf("%#q: %s %s, %s in %#q.", pr.Path, it.Kind, it.RuleID, it.Tier, it.Target)
	if it.Kind != "retire" {
		l += " " + it.Text
	}
	if len(it.Supporters) > 0 {
		l += " Supported by " + strings.Join(it.Supporters, ", ") + "."
	}
	return l
}
