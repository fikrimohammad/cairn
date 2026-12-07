package promote

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/fikrimohammad/cairn/internal/hindsight"
)

// digestQuery builds the inbox's proposed-conventions model: every proposal with its supporting projects, and
// contradictions side by side (the promotion simulation's digest question, with projects as supporters).
const digestQuery = "List every convention proposed for this team. For each: the rule exactly as proposed, which " +
	"projects support it (by project tag), and the incidents or requests behind it. Then, in a separate section, list " +
	"every contradiction between projects' proposals side by side, with which project proposed each version. Never " +
	"merge contradicting versions into one rule and never drop a proposal."

const inboxInstructions = "Team inbox: standing lessons cairn exports each week from every project, and the " +
	"proposed-conventions digest built from them. Proposals only, never rules: written rules are in the cairn banks."

// Inbox is the team's inbox bank.
func (p *Promoter) Inbox() string { return "org-inbox-" + p.Team }

// Digest retains each export into the inbox, one document per project per ISO week (a rerun in the same week
// replaces it), waits for consolidation, then creates or refreshes the inbox's proposed-conventions model and
// returns its text.
func (p *Promoter) Digest(ctx context.Context, exports map[string]string) (string, error) {
	inbox := p.Inbox()
	if err := p.Hindsight.SetInstructions(ctx, inbox, inboxInstructions); err != nil { // creates the bank if missing
		return "", err
	}
	now := p.Now().UTC()
	year, week := now.ISOWeek()
	var items []hindsight.Memory
	for _, id := range slices.Sorted(maps.Keys(exports)) {
		items = append(items, hindsight.Memory{
			Content:    fmt.Sprintf("Standing lessons exported from project:%s (week %d-W%02d):\n\n%s", id, year, week, exports[id]),
			Context:    "standing lessons cairn exported from project:" + id + "'s captured sessions",
			DocumentID: fmt.Sprintf("%s-%d-W%02d", id, year, week),
			Tags:       []string{"project:" + id},
			Timestamp:  now,
		})
	}
	if err := p.Hindsight.Retain(ctx, inbox, items); err != nil {
		return "", err
	}
	if err := p.wait(ctx, func(ctx context.Context) (bool, error) {
		n, err := p.Hindsight.Pending(ctx, inbox)
		return n == 0, err
	}); err != nil {
		return "", fmt.Errorf("%s consolidation: %w", inbox, err)
	}
	return p.build(ctx, inbox, hindsight.MentalModel{ID: "proposed-conventions", Name: "Proposed conventions", SourceQuery: digestQuery})
}
