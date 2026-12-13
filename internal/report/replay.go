// Package report builds the pilot's measure 1 (pilot-ops.md): an A/B replay of real tasks, run with and without the
// cairn servers, whose diffs are judged against the rules, corrected blind by the engineer, then unblinded.
package report

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/promote"
)

// Run is one replay run (runs.json, label → run).
type Run struct {
	Task  string `json:"task"`
	Repo  string `json:"repo"`
	Model string `json:"model"`
	Exit  int    `json:"exit"`
}

// Violation is one rule a diff breaks.
type Violation struct {
	Rule string `json:"rule"`
	File string `json:"file"`
	Why  string `json:"why"`
}

// Rule is a rule that applies to a repo, with its tier.
type Rule struct {
	ID, Tier, Text string
}

// Rules returns every rule that applies to repo: the company's, its project's teams', and its project's.
func Rules(t *knowledge.Tree, repo string) ([]Rule, error) {
	project := ""
	var teams []string
	for _, id := range t.Projects() {
		pf, _ := t.ProjectFile(id)
		if slices.Contains(pf.Front.Repos, repo) {
			project, teams = id, pf.Front.Teams
		}
	}
	if project == "" {
		return nil, fmt.Errorf("no project lists %s", repo)
	}
	var out []Rule
	for _, d := range t.Docs {
		team, isTeam := strings.CutPrefix(d.Scope, "team:")
		if d.Scope != "company" && d.Scope != "project:"+project && (!isTeam || !slices.Contains(teams, team)) {
			continue
		}
		for _, r := range d.Rules {
			out = append(out, Rule{ID: r.ID, Tier: d.Front.Tier, Text: strings.TrimPrefix(strings.Join(strings.Fields(r.Text), " "), "- ")})
		}
	}
	return out, nil
}

const judgePrompt = `You review one change an AI coding agent made to a repository, against the team's written rules.
The user message holds the rules (one per line: id, tier, text) and then the change: its commit messages and its
diff. List every rule the change breaks. A rule is broken only when the change itself does something the rule
forbids or omits something the rule requires for code of this kind; a rule about things the change doesn't touch
is not broken. Commit messages are judged against the commit-message rules. Quote no secrets. For each: rule (its
id), file (the path, or "commit message"), why (one sentence naming what in the change breaks it). No violations:
an empty list.`

func judgeSchema() map[string]any {
	str := map[string]any{"type": "string"}
	v := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"rule", "file", "why"},
		"properties": map[string]any{"rule": str, "file": str, "why": str}}
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"violations"},
		"properties": map[string]any{"violations": map[string]any{"type": "array", "items": v}}}
}

// Judge asks the LLM which rules one run's diff breaks; a violation of a rule not in rules is dropped.
func Judge(ctx context.Context, llm promote.LLM, rules []Rule, diff string) ([]Violation, error) {
	var b strings.Builder
	b.WriteString("RULES\n")
	known := map[string]bool{}
	for _, r := range rules {
		known[r.ID] = true
		fmt.Fprintf(&b, "%s [%s] %s\n", r.ID, r.Tier, strings.TrimPrefix(r.Text, r.ID+". "))
	}
	b.WriteString("\nCHANGE\n")
	b.WriteString(diff)
	var out struct {
		Violations []Violation `json:"violations"`
	}
	if err := llm.JSON(ctx, judgePrompt, b.String(), judgeSchema(), &out); err != nil {
		return nil, err
	}
	var kept []Violation
	for _, v := range out.Violations {
		if known[v.Rule] {
			kept = append(kept, v)
		}
	}
	return kept, nil
}

// Corrections renders the judgments as the file the engineer corrects blind: one section per run label, a checked
// line per violation. Unchecking a line drops it; a new "- [x] RULE-ID | file | why" line adds one.
func Corrections(runs map[string]Run, judged map[string][]Violation) string {
	var b strings.Builder
	b.WriteString("# Replay judgments: correct before unblinding\n\nFor each run: uncheck a violation that is wrong " +
		"(`- [ ]`), add one the judge missed as `- [x] RULE-ID | file | why`. Don't open key.json until done.\n")
	for _, label := range slices.Sorted(maps.Keys(runs)) {
		fmt.Fprintf(&b, "\n## %s (task %s, %s.diff)\n\n", label, runs[label].Task, label)
		if len(judged[label]) == 0 {
			b.WriteString("(no violations)\n")
		}
		for _, v := range judged[label] {
			fmt.Fprintf(&b, "- [x] %s | %s | %s\n", v.Rule, v.File, strings.ReplaceAll(v.Why, "\n", " "))
		}
	}
	return b.String()
}

var (
	section = regexp.MustCompile(`^## (\S+)`)
	checked = regexp.MustCompile(`^- \[[xX]\] ([^|]+?)\s*\|\s*([^|]*?)\s*\|\s*(.*)$`)
)

// ParseCorrections reads the corrected file back: label → the violations still checked.
func ParseCorrections(text string) map[string][]Violation {
	out := map[string][]Violation{}
	label := ""
	for line := range strings.SplitSeq(text, "\n") {
		if m := section.FindStringSubmatch(line); m != nil {
			label = m[1]
			out[label] = nil
			continue
		}
		if m := checked.FindStringSubmatch(strings.TrimSpace(line)); m != nil && label != "" {
			out[label] = append(out[label], Violation{Rule: m[1], File: m[2], Why: m[3]})
		}
	}
	return out
}

// Count is one arm's violations.
type Count struct {
	Runs, Violations, Mandatory int
	ByRule                      map[string]int
}

// Table unblinds the corrected judgments (key: label → arm) into the measure: per task and arm, then totals.
func Table(runs map[string]Run, key map[string]string, corrected map[string][]Violation, tiers map[string]string) (string, map[string]*Count) {
	totals := map[string]*Count{"off": {ByRule: map[string]int{}}, "on": {ByRule: map[string]int{}}}
	perTask := map[string]map[string]int{}
	for label, r := range runs {
		arm := key[label]
		c := totals[arm]
		if c == nil {
			continue
		}
		c.Runs++
		if perTask[r.Task] == nil {
			perTask[r.Task] = map[string]int{}
		}
		for _, v := range corrected[label] {
			c.Violations++
			c.ByRule[v.Rule]++
			perTask[r.Task][arm]++
			if tiers[v.Rule] == "mandatory" {
				c.Mandatory++
			}
		}
	}
	var b strings.Builder
	b.WriteString("| Task | Off (without cairn) | On (with cairn) |\n|---|---|---|\n")
	for _, task := range slices.Sorted(maps.Keys(perTask)) {
		fmt.Fprintf(&b, "| %s | %d | %d |\n", task, perTask[task]["off"], perTask[task]["on"])
	}
	off, on := totals["off"], totals["on"]
	fmt.Fprintf(&b, "| **Total** | **%d** (%d mandatory) | **%d** (%d mandatory) |\n", off.Violations, off.Mandatory,
		on.Violations, on.Mandatory)
	seen := maps.Clone(off.ByRule)
	maps.Copy(seen, on.ByRule)
	rules := slices.Sorted(maps.Keys(seen))
	if len(rules) > 0 {
		b.WriteString("\n| Rule | Tier | Off | On |\n|---|---|---|---|\n")
		for _, r := range rules {
			fmt.Fprintf(&b, "| %s | %s | %d | %d |\n", r, tiers[r], off.ByRule[r], on.ByRule[r])
		}
	}
	return b.String(), totals
}
