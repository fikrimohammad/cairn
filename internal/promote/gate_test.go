package promote_test

import (
	"slices"
	"testing"

	"github.com/fikrimohammad/cairn/internal/promote"
)

func TestGate(t *testing.T) {
	// allClear is an item that passes every condition: a new recommended team rule with no conflict or risky topic.
	allClear := func() promote.Item {
		return promote.Item{Type: "new_rule", Kind: "new", Tier: "recommended", Target: "teams/backend/go.md"}
	}
	with := func(f func(*promote.Item)) promote.Item { it := allClear(); f(&it); return it }
	tests := []struct {
		name string
		it   promote.Item
		want []string
	}{
		{"all clear", allClear(), nil},
		{"all clear at project scope, reference tier", with(func(it *promote.Item) { it.Target, it.Tier = "projects/api/notes.md", "reference" }), nil},
		{"mandatory tier", with(func(it *promote.Item) { it.Tier = "mandatory" }), []string{"tier is mandatory"}},
		{"company target", with(func(it *promote.Item) { it.Target = "company/security.md" }), []string{"target is under company/"}},
		{"open contradiction", with(func(it *promote.Item) { it.Type = "open_contradiction" }), []string{"type is open_contradiction"}},
		{"reopen", with(func(it *promote.Item) { it.Type = "reopen" }), []string{"type is reopen"}},
		{"change", with(func(it *promote.Item) { it.Kind = "change" }), []string{"kind is change"}},
		{"retire", with(func(it *promote.Item) { it.Kind = "retire" }), []string{"kind is retire"}},
		{"conflicts", with(func(it *promote.Item) { it.ConflictsWith = []string{"API1", "PR3"} }), []string{"conflicts with API1, PR3"}},
		{"security", with(func(it *promote.Item) { it.Topics = []string{"security"} }), []string{"topic is security"}},
		{"money", with(func(it *promote.Item) { it.Topics = []string{"money"} }), []string{"topic is money"}},
		{"privacy", with(func(it *promote.Item) { it.Topics = []string{"privacy"} }), []string{"topic is privacy"}},
		// the simulations' combinations
		{"a mandatory company rule", with(func(it *promote.Item) { it.Tier, it.Target = "mandatory", "company/eng.md" }),
			[]string{"tier is mandatory", "target is under company/"}},
		{"a contradiction with the specs it breaks", with(func(it *promote.Item) {
			it.Type, it.ConflictsWith = "open_contradiction", []string{"PR3", "PC3", "NTF5"}
		}), []string{"type is open_contradiction", "conflicts with PR3, PC3, NTF5"}},
		{"a money rule at team scope", with(func(it *promote.Item) { it.Topics = []string{"money", "security"} }),
			[]string{"topic is security", "topic is money"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			risk, reasons := promote.Gate(tt.it)
			wantRisk := "low"
			if tt.want != nil {
				wantRisk = "high"
			}
			if risk != wantRisk || !slices.Equal(reasons, tt.want) {
				t.Errorf("Gate() = %s %q, want %s %q", risk, reasons, wantRisk, tt.want)
			}
		})
	}
}
