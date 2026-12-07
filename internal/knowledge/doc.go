// Package knowledge parses the cairn tree: documents, their front matter and their rule bullets.
package knowledge

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Folder is the part of the tree a file belongs to.
type Folder int

// Folders, in the order String names them.
const (
	Other Folder = iota
	Company
	Team
	Project
	Decision
	Proposal
)

func (f Folder) String() string {
	return [...]string{"other", "company", "team", "project", "decision", "proposal"}[f]
}

// Front is the typed front matter. Fields not used by a folder stay empty; Raw keeps every key for unknown-field checks.
type Front struct {
	Tier         string   `yaml:"tier"`
	Decided      string   `yaml:"decided"`
	ReviewBy     string   `yaml:"review_by"`
	Supersedes   string   `yaml:"supersedes"`
	Status       string   `yaml:"status"`
	Reason       string   `yaml:"reason"`
	Pin          *bool    `yaml:"pin"`
	Supporters   []string `yaml:"supporters"`
	Revisit      string   `yaml:"revisit"`
	SupersededBy string   `yaml:"superseded_by"`
	Teams        []string `yaml:"teams"`
	Repos        []string `yaml:"repos"`

	// Proposal fields (proposals/*.md; see review-tooling.md).
	Kind          string   `yaml:"kind"`
	Target        string   `yaml:"target"`
	RuleID        string   `yaml:"rule_id"`
	Narrows       bool     `yaml:"narrows"`
	ConflictsWith []string `yaml:"conflicts_with"`
	Risk          string   `yaml:"risk"`
	RiskReasons   []string `yaml:"risk_reasons"`
	Type          string   `yaml:"type"`   // the summarizer's classification (promotion); V15 gates on it
	Topics        []string `yaml:"topics"` // security, money, privacy: the risk topics the summarizer found

	Raw map[string]any `yaml:"-"`
}

// Rule is one rule bullet: "- ID. text", with its continuation lines.
type Rule struct {
	ID    string // the token before the first ". "; may be malformed (validation reports it)
	Text  string // the bullet as written, continuation lines included, joined by "\n"
	Line  int    // 1-based line of the bullet in the file
	Valid bool   // ID matches IDPattern
}

// Doc is one Markdown file in the tree.
type Doc struct {
	Path     string // slash-separated, relative to the repo root
	Source   string // the whole file, line endings normalized to \n
	Folder   Folder
	Scope    string // "company", "team:<t>", "project:<p>", "decisions:<kind>", "proposals", or ""
	HasFront bool
	Front    Front
	Title    string // the first "# " heading
	Body     string // everything after the front matter
	BodyLine int    // number of file lines before Body (Body's first line is file line BodyLine+1)
	Rules    []Rule
}

// IDPattern is the shape of a rule id: letters, then optional dash, then digits (NM1, PLT7, LG-2).
var IDPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]*-?\d+$`)

// ruleStart matches a top-level bullet that opens a rule: a token with no spaces that contains a digit, then ". ".
var ruleStart = regexp.MustCompile(`^- (\S*\d\S*?)\. (.*)$`)

// ParseDoc parses one file. Missing front matter is not an error (validation reports it); malformed YAML is.
func ParseDoc(path string, data []byte) (Doc, error) {
	d := Doc{Path: path}
	d.Folder, d.Scope = classify(path)
	text := string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
	d.Source = text
	body := text
	if strings.HasPrefix(text, "---\n") {
		raw, rest, ok := splitFront(text[len("---\n"):])
		if !ok {
			return d, fmt.Errorf("%s: front matter has no closing ---", path)
		}
		if err := yaml.Unmarshal([]byte(raw), &d.Front); err != nil {
			return d, fmt.Errorf("%s: front matter: %w", path, err)
		}
		if err := yaml.Unmarshal([]byte(raw), &d.Front.Raw); err != nil {
			return d, fmt.Errorf("%s: front matter: %w", path, err)
		}
		d.HasFront = true
		body = rest
	}
	d.Body = body
	d.BodyLine = strings.Count(text[:len(text)-len(body)], "\n")
	d.Title, d.Rules = scanBody(body, d.BodyLine)
	return d, nil
}

// splitFront splits "yaml\n---\nrest" (the text after the opening ---) into the YAML and the rest.
func splitFront(s string) (raw, rest string, ok bool) {
	if s == "---" || strings.HasPrefix(s, "---\n") { // empty front matter
		return "", strings.TrimPrefix(strings.TrimPrefix(s, "---"), "\n"), true
	}
	if i := strings.Index(s, "\n---\n"); i >= 0 {
		return s[:i+1], s[i+len("\n---\n"):], true
	}
	if strings.HasSuffix(s, "\n---") { // closing --- is the last line, without a newline
		return s[:len(s)-len("---")], "", true
	}
	return "", "", false
}

// scanBody finds the title and the rule bullets, skipping fenced code blocks.
func scanBody(body string, offset int) (string, []Rule) {
	var title string
	var rules []Rule
	var cur *Rule
	fenced := false
	for i, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			cur = nil
			continue
		}
		if fenced {
			continue
		}
		if title == "" && strings.HasPrefix(line, "# ") {
			title = strings.TrimSpace(line[2:])
		}
		if cur != nil && strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "" {
			cur.Text += "\n" + line
			continue
		}
		cur = nil
		if m := ruleStart.FindStringSubmatch(line); m != nil {
			rules = append(rules, Rule{ID: m[1], Text: line, Line: offset + i + 1, Valid: IDPattern.MatchString(m[1])})
			cur = &rules[len(rules)-1]
		}
	}
	return title, rules
}

// Classify returns the folder and scope a repo path belongs to (as for documents), e.g. teams/x/y.md → Team, "team:x".
func Classify(path string) (Folder, string) { return classify(path) }

// classify maps a repo-relative path to its folder and scope.
func classify(path string) (Folder, string) {
	parts := strings.Split(path, "/")
	switch {
	case parts[0] == "company" && len(parts) > 1:
		return Company, "company"
	case parts[0] == "teams" && len(parts) > 2:
		return Team, "team:" + parts[1]
	case parts[0] == "projects" && len(parts) > 2:
		return Project, "project:" + parts[1]
	case parts[0] == "decisions" && len(parts) > 2:
		return Decision, "decisions:" + parts[1]
	case parts[0] == "proposals" && len(parts) > 1:
		return Proposal, "proposals"
	}
	return Other, ""
}

// Normalized is the rule text on one line, whitespace collapsed: the form pinned in a chain.
func (r Rule) Normalized() string {
	return strings.Join(strings.Fields(r.Text), " ")
}
