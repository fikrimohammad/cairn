package promote

import (
	"slices"
	"strings"
)

// Item is one classified digest entry from the summarizer (promotion.md, "Summarizer output").
type Item struct {
	Type          string   `json:"type"` // one of Types
	Kind          string   `json:"kind"` // new, change or retire
	RuleID        string   `json:"rule_id"`
	Title         string   `json:"title"`
	Text          string   `json:"text"`
	Target        string   `json:"target"`
	Tier          string   `json:"tier"`
	Supporters    []string `json:"supporters"`
	ConflictsWith []string `json:"conflicts_with"`
	CoveredBy     string   `json:"covered_by"`
	Topics        []string `json:"topics"` // any of RiskTopics
	Evidence      string   `json:"evidence"`
	Reason        string   `json:"reason"`
}

// Types are the summarizer's classifications.
var Types = []string{"new_rule", "open_contradiction", "already_covered", "already_decided", "reopen", "resolved",
	"habit", "implementation_detail"}

// RiskTopics are the topics that make an item high risk.
var RiskTopics = []string{"security", "money", "privacy"}

// Proposes reports whether an item becomes a proposal; every other type goes to the expert PR's appendix.
func Proposes(it Item) bool {
	return it.Type == "new_rule" || it.Type == "open_contradiction" || it.Type == "reopen"
}

// Gate is the risk gate (promotion.md): high risk when any condition holds, with every reason; low risk otherwise.
// It is pure, and both cairn promote and validation (V15) use it.
func Gate(it Item) (risk string, reasons []string) {
	if it.Tier == "mandatory" {
		reasons = append(reasons, "tier is mandatory")
	}
	if strings.HasPrefix(it.Target, "company/") {
		reasons = append(reasons, "target is under company/")
	}
	if it.Type == "open_contradiction" || it.Type == "reopen" {
		reasons = append(reasons, "type is "+it.Type)
	}
	if it.Kind == "change" || it.Kind == "retire" {
		reasons = append(reasons, "kind is "+it.Kind)
	}
	if len(it.ConflictsWith) > 0 {
		reasons = append(reasons, "conflicts with "+strings.Join(it.ConflictsWith, ", "))
	}
	for _, t := range RiskTopics {
		if slices.Contains(it.Topics, t) {
			reasons = append(reasons, "topic is "+t)
		}
	}
	if len(reasons) > 0 {
		return "high", reasons
	}
	return "low", nil
}
