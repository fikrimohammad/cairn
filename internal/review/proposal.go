// Package review turns decided proposals into file operations (routing) and parses the PR comment commands that
// decide them (see review-tooling.md).
package review

import (
	"path"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// Proposal statuses and kinds.
const (
	Pending  = "pending"
	Accepted = "accepted"
	Rejected = "rejected"
	Deferred = "deferred"

	KindNew    = "new"
	KindChange = "change"
	KindRetire = "retire"
)

// Proposal is one proposals/<slug>.md file.
type Proposal struct {
	Doc    knowledge.Doc
	Slug   string
	Bullet string // the raw lines of the bullet whose id is rule_id, or "" when the file has none
	Rest   string // the body after the title line, trimmed
}

// Front is the proposal's front matter.
func (p Proposal) Front() knowledge.Front { return p.Doc.Front }

// Status is the proposal's status; an empty status counts as pending.
func (p Proposal) Status() string {
	if p.Doc.Front.Status == "" {
		return Pending
	}
	return p.Doc.Front.Status
}

// Proposals returns every file under proposals/, in path order.
func Proposals(t *knowledge.Tree) []Proposal {
	var out []Proposal
	for _, d := range t.Docs {
		if d.Folder == knowledge.Proposal {
			out = append(out, FromDoc(d))
		}
	}
	return out
}

// FromDoc reads a proposal from its parsed document.
func FromDoc(d knowledge.Doc) Proposal {
	p := Proposal{Doc: d, Slug: strings.TrimSuffix(path.Base(d.Path), ".md")}
	for _, r := range d.Rules {
		if r.ID == d.Front.RuleID {
			p.Bullet = bulletLines(d.Source, r)
			break
		}
	}
	lines := strings.Split(d.Body, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "# ") {
			p.Rest = strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			return p
		}
	}
	p.Rest = strings.TrimSpace(d.Body)
	return p
}

// bulletLines returns a rule's raw lines from its document's source: the bullet line and its continuation lines.
func bulletLines(source string, r knowledge.Rule) string {
	lines := strings.Split(source, "\n")
	start := r.Line - 1
	n := 1 + strings.Count(r.Text, "\n")
	if start < 0 || start+n > len(lines) {
		return r.Normalized()
	}
	return strings.Join(lines[start:start+n], "\n")
}
