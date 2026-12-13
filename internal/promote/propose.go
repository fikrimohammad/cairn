package promote

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// ExpertCap is the most proposals one expert PR holds; the rest wait for next week.
const ExpertCap = 5

// Proposal is one proposals/<slug>.md file built from a summarizer item.
type Proposal struct {
	Item    Item // after the builder's fixes: rule id assigned, tier taken from an existing target
	Risk    string
	Reasons []string
	Path    string
	Content string
}

// Skipped is a digest item that becomes no proposal, with why.
type Skipped struct {
	Item   Item
	Reason string
}

// Due is a mandatory document past its review_by date.
type Due struct {
	Path, ReviewBy string
	Rules          []string
}

// Plan is one promotion run's two PRs before publishing.
type Plan struct {
	Auto    []Proposal // low risk: accepted, merged by the bot
	Expert  []Proposal // high risk: pending, at most ExpertCap
	Waiting []Proposal // high risk beyond the cap: listed, proposed again next week
	Skipped []Skipped  // the expert PR's Not proposed appendix
	Due     []Due
}

var idParts = regexp.MustCompile(`^([A-Z][A-Z0-9]*?-?)(\d+)$`)

// Build turns classified items into proposals against the release tree: it assigns each new rule an id never
// used (the target file's prefix, else the summarizer's), takes the tier of an existing target (routing refuses
// any other), gates every proposal, caps the expert PR and lists the mandatory documents due for review.
func Build(t *knowledge.Tree, items []Item, today time.Time) Plan {
	docs := map[string]knowledge.Doc{}
	dirs := map[string]bool{} // folders holding a document: the teams and projects that exist
	live := map[string]bool{}
	next := map[string]int{} // id prefix → highest number used
	for _, d := range t.Docs {
		docs[d.Path] = d
		dirs[path.Dir(d.Path)] = true
		ids := []string{d.Front.RuleID}
		if d.Folder != knowledge.Decision {
			ids = nil
			for _, r := range d.Rules {
				ids = append(ids, r.ID)
				live[r.ID] = true
			}
		}
		for _, id := range ids {
			if m := idParts.FindStringSubmatch(id); m != nil {
				n, _ := strconv.Atoi(m[2])
				next[m[1]] = max(next[m[1]], n)
			}
		}
	}
	var plan Plan
	slugs := map[string]bool{}
	for _, it := range items {
		if !Proposes(it) {
			plan.Skipped = append(plan.Skipped, Skipped{it, it.Reason})
			continue
		}
		it.Text = strings.Join(strings.Fields(it.Text), " ")
		if folder, _ := knowledge.Classify(it.Target); (folder != knowledge.Company && folder != knowledge.Team &&
			folder != knowledge.Project) || !strings.HasSuffix(it.Target, ".md") {
			plan.Skipped = append(plan.Skipped, Skipped{it, fmt.Sprintf("no valid target (%q); %s", it.Target, it.Reason)})
			continue
		}
		if path.Base(it.Target) == "project.md" { // describes the project; its rules go in a file beside it
			it.Target = path.Join(path.Dir(it.Target), "conventions.md")
		}
		target, exists := docs[it.Target]
		if !exists && !dirs[path.Dir(it.Target)] {
			plan.Skipped = append(plan.Skipped, Skipped{it, fmt.Sprintf("no such team or project (%q); %s", it.Target, it.Reason)})
			continue
		}
		if exists {
			it.Tier = target.Front.Tier
		}
		switch it.Kind {
		case "change", "retire":
			if !live[it.RuleID] {
				plan.Skipped = append(plan.Skipped, Skipped{it, fmt.Sprintf("%s of %q, which is no rule; %s", it.Kind, it.RuleID, it.Reason)})
				continue
			}
		default:
			it.Kind = "new"
			prefix := ""
			if m := idParts.FindStringSubmatch(it.RuleID); m != nil {
				prefix = m[1]
			}
			if exists && len(target.Rules) > 0 {
				if m := idParts.FindStringSubmatch(target.Rules[0].ID); m != nil {
					prefix = m[1]
				}
			}
			if prefix == "" {
				plan.Skipped = append(plan.Skipped, Skipped{it, "no rule id prefix for " + it.Target + "; " + it.Reason})
				continue
			}
			next[prefix]++
			it.RuleID = prefix + strconv.Itoa(next[prefix])
		}
		risk, reasons := Gate(it)
		p := Proposal{Item: it, Risk: risk, Reasons: reasons, Path: "proposals/" + slug(it.Title, slugs) + ".md"}
		p.Content = content(p)
		switch {
		case risk == "low":
			plan.Auto = append(plan.Auto, p)
		case len(plan.Expert) < ExpertCap:
			plan.Expert = append(plan.Expert, p)
		default:
			plan.Waiting = append(plan.Waiting, p)
		}
	}
	day := today.Format("2006-01-02")
	for _, d := range t.Docs {
		if d.Front.Tier == "mandatory" && d.Front.ReviewBy != "" && d.Front.ReviewBy < day {
			due := Due{Path: d.Path, ReviewBy: d.Front.ReviewBy}
			for _, r := range d.Rules {
				due.Rules = append(due.Rules, r.ID)
			}
			plan.Due = append(plan.Due, due)
		}
	}
	return plan
}

// Empty reports whether the run has nothing to propose: no PR opens.
func (p Plan) Empty() bool { return len(p.Auto) == 0 && len(p.Expert) == 0 }

// content is the proposal file in review-tooling's format.
func content(p Proposal) string {
	it := p.Item
	status := "pending"
	if p.Risk == "low" {
		status = "accepted"
	}
	front, _ := yaml.Marshal(struct {
		Kind          string   `yaml:"kind"`
		Type          string   `yaml:"type"`
		Target        string   `yaml:"target,omitempty"`
		RuleID        string   `yaml:"rule_id"`
		Tier          string   `yaml:"tier,omitempty"`
		Supporters    []string `yaml:"supporters,flow"`
		ConflictsWith []string `yaml:"conflicts_with,flow"`
		Topics        []string `yaml:"topics,flow"`
		Risk          string   `yaml:"risk"`
		RiskReasons   []string `yaml:"risk_reasons,flow"`
		Status        string   `yaml:"status"`
	}{it.Kind, it.Type, it.Target, it.RuleID, it.Tier, it.Supporters, it.ConflictsWith, it.Topics, p.Risk, p.Reasons,
		status})
	var b strings.Builder
	fmt.Fprintf(&b, "---\n%s---\n\n# %s\n\n", front, strings.TrimSpace(it.Title))
	if it.Kind != "retire" {
		fmt.Fprintf(&b, "- %s. %s\n\n", it.RuleID, it.Text)
	} else if it.Text != "" {
		fmt.Fprintf(&b, "%s\n\n", it.Text)
	}
	if it.Evidence != "" {
		fmt.Fprintf(&b, "Evidence: %s\n", strings.Join(strings.Fields(it.Evidence), " "))
	}
	return b.String()
}

// slug is a short kebab-case file name for title, unique among taken.
func slug(title string, taken map[string]bool) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		if b.Len()+len(w) > 50 {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('-')
		}
		b.WriteString(w)
	}
	base := b.String()
	if base == "" {
		base = "proposal"
	}
	s := base
	for i := 2; taken[s]; i++ {
		s = base + "-" + strconv.Itoa(i)
	}
	taken[s] = true
	return s
}
