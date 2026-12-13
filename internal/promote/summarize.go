package promote

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// summarizerPrompt is the promotion simulation's v3 summarizer, with projects as supporters and the fields the
// risk gate and the proposal files need.
const summarizerPrompt = `You are the summarizer in a lesson-promotion pipeline. The user message holds the existing
knowledge (every document of the latest release, by path: company/ is company-wide, teams/<team>/ a team's,
projects/<project>/ a project's, decisions/ past rejections, deferrals and supersessions) and then the %s team's
weekly digest of conventions its projects proposed. Classify EVERY digest item (each proposed convention and each
listed contradiction) as exactly one type:
- new_rule: a rule stated as binding on future work, not already in the existing knowledge
- open_contradiction: DIFFERENT projects propose incompatible versions of the same thing and nobody has settled it.
  Two documents that disagree where the precedence rules already decide the winner are resolved, not open
- already_covered: the existing knowledge already says this (name the file and rule id in covered_by)
- already_decided: decisions/ already rejected or deferred it (name the decision file in covered_by)
- reopen: it argues, with new evidence, against a rejection or supersession in decisions/ (name it in covered_by)
- resolved: a past conflict that was already settled; nobody still argues for the losing side
- habit: the agent's own working practice (checking code, writing tests, reporting), not a team convention
- implementation_detail: a fact about one project's current code (a type, a file layout, a signature, a constant)
  that states no rule for future work; the code already records it
Keep one entry per distinct item; merge only items that state the same rule, and list all their supporters. Never
merge two different versions of a contested thing: each version is its own open_contradiction entry with the same
title. A rule with one supporting project is still a new_rule if it was stated as binding. A choice that binds one
project's future work (a default, a limit, a layout, a tool and why) is a new_rule for that project, targeted at
projects/<project>/.
For every entry:
- kind: new for a new rule; change or retire when it changes or removes an existing rule (rule_id is that rule's id)
- rule_id: for new, an id never used in the knowledge, with the prefix of the rules in the target file (for a new
  file, a new short uppercase prefix)
- title: a short name; text: the rule in one or two sentences, as it would be written
- target: the .md file under company/, teams/<team>/ or projects/<project>/ where the rule belongs: an existing one
  on the same subject, else a new file named for the subject in that team's or project's folder (never project.md,
  which describes the project); company/ only when it binds every team
- tier: mandatory only when breaking it is an incident; recommended for team practice; reference for background
- supporters: the project tags (project:<id>) behind it
- conflicts_with: the ids of existing rules (any scope, projects included) this entry would contradict, else []
- covered_by: as above, else ""
- topics: each of security, money, privacy the rule touches, else []
- evidence: the incidents or requests behind it, short; reason: one sentence why this type`

// itemSchema is the strict JSON schema of the summarizer's answer.
func itemSchema() map[string]any {
	str := map[string]any{"type": "string"}
	strs := map[string]any{"type": "array", "items": str}
	enum := func(v ...string) map[string]any { return map[string]any{"type": "string", "enum": v} }
	props := map[string]any{
		"type": enum(Types...), "kind": enum("new", "change", "retire"), "rule_id": str, "title": str, "text": str,
		"target": str, "tier": enum("mandatory", "recommended", "reference"), "supporters": strs, "conflicts_with": strs,
		"covered_by": str, "topics": map[string]any{"type": "array", "items": enum(RiskTopics...)}, "evidence": str,
		"reason": str,
	}
	item := map[string]any{"type": "object", "additionalProperties": false, "required": slices.Sorted(maps.Keys(props)),
		"properties": props}
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"items"},
		"properties": map[string]any{"items": map[string]any{"type": "array", "items": item}}}
}

// Summarize classifies every digest entry against the release's documents in one LLM call.
func Summarize(ctx context.Context, llm LLM, team, digest string, docs []knowledge.Doc) ([]Item, error) {
	var b strings.Builder
	b.WriteString("EXISTING KNOWLEDGE\n")
	for _, d := range docs {
		fmt.Fprintf(&b, "\n===== %s\n%s\n", d.Path, strings.TrimSpace(d.Source))
	}
	fmt.Fprintf(&b, "\n\nDIGEST\n\n%s\n", strings.TrimSpace(digest))
	var out struct {
		Items []Item `json:"items"`
	}
	if err := llm.JSON(ctx, fmt.Sprintf(summarizerPrompt, team), b.String(), itemSchema(), &out); err != nil {
		return nil, err
	}
	for i, it := range out.Items {
		if !slices.Contains(Types, it.Type) {
			return nil, fmt.Errorf("summarizer item %d: type %q", i+1, it.Type)
		}
	}
	return out.Items, nil
}
