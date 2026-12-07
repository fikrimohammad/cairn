package review

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// Op is one file operation produced by routing: write To with Content, move From to To with Content, or delete From.
type Op struct {
	Kind    string // "write", "move" or "delete"
	From    string
	To      string
	Content string
}

const dateLayout = "2006-01-02"

// router holds the files routing has changed so far, so that several proposals can edit the same file.
type router struct {
	tree     *knowledge.Tree
	today    string
	reviewBy string
	files    map[string]string // path → new content
	created  map[string]bool
}

// Route turns every decided proposal into file operations: accepted rules land in their target with the dates set,
// replaced and retired versions go to decisions/superseded/, rejected and deferred proposals move under decisions/.
// Pending proposals are left alone. Routing a routed tree returns no operations.
func Route(t *knowledge.Tree, today time.Time) ([]Op, error) {
	r := &router{tree: t, today: today.Format(dateLayout), reviewBy: today.AddDate(0, 6, 0).Format(dateLayout),
		files: map[string]string{}, created: map[string]bool{}}
	var moves []Op
	for _, p := range Proposals(t) {
		var err error
		switch p.Status() {
		case Pending:
			continue
		case Accepted:
			err = r.accept(p)
			moves = append(moves, Op{Kind: "delete", From: p.Doc.Path})
		case Rejected:
			var op Op
			op, err = r.reject(p)
			moves = append(moves, op)
		case Deferred:
			var op Op
			op, err = r.deferral(p)
			moves = append(moves, op)
		default:
			err = fmt.Errorf("unknown status %q", p.Status())
		}
		if err != nil {
			return nil, fmt.Errorf("proposal %s: %w", p.Slug, err)
		}
	}
	ops := make([]Op, 0, len(r.files)+len(moves))
	for _, path := range slices.Sorted(maps.Keys(r.files)) {
		ops = append(ops, Op{Kind: "write", To: path, Content: r.files[path]})
	}
	return append(ops, moves...), nil
}

func (r *router) content(path string) (string, bool) {
	if c, ok := r.files[path]; ok {
		return c, true
	}
	for _, d := range r.tree.Docs {
		if d.Path == path {
			return d.Source, true
		}
	}
	return "", false
}

func (r *router) accept(p Proposal) error {
	f := p.Front()
	switch f.Kind {
	case KindNew:
		return r.acceptNew(p)
	case KindChange, KindRetire:
		return r.replace(p, f.Kind == KindRetire)
	default:
		return fmt.Errorf("kind is %q, want new, change or retire", f.Kind)
	}
}

func (r *router) acceptNew(p Proposal) error {
	f := p.Front()
	if p.Bullet == "" {
		return fmt.Errorf("no bullet for %s in the proposal", f.RuleID)
	}
	src, exists := r.content(f.Target)
	if !exists {
		var b strings.Builder
		b.WriteString("---\ntier: " + f.Tier + "\ndecided: " + r.today + "\n")
		if f.Tier == "mandatory" {
			if f.Check == "" {
				return errors.New("a new mandatory file needs check: in the proposal")
			}
			b.WriteString("review_by: " + r.reviewBy + "\ncheck: " + f.Check + "\n")
		}
		b.WriteString("---\n\n# " + p.Doc.Title + "\n\n" + p.Bullet + "\n")
		r.files[f.Target] = b.String()
		r.created[f.Target] = true
		return nil
	}
	target, err := knowledge.ParseDoc(f.Target, []byte(src))
	if err != nil {
		return err
	}
	if target.Front.Tier != f.Tier {
		return fmt.Errorf("%s is tier %s, the proposal is %s: pick a target of that tier", f.Target, target.Front.Tier, f.Tier)
	}
	lines := strings.Split(src, "\n")
	at := len(lines)
	for len(lines) > 0 && at > 0 && lines[at-1] == "" {
		at-- // before the trailing blank lines
	}
	insert := []string{"", p.Bullet}
	if n := len(target.Rules); n > 0 {
		last := target.Rules[n-1]
		at = last.Line - 1 + 1 + strings.Count(last.Text, "\n") // right after the last bullet
		insert = []string{p.Bullet}
	}
	lines = slices.Insert(lines, at, insert...)
	r.files[f.Target] = r.touch(strings.Join(lines, "\n"), target.Front.Tier)
	return nil
}

// replace changes (or, when retire is true, removes) an existing rule and records the old version.
func (r *router) replace(p Proposal, retire bool) error {
	f := p.Front()
	path, doc, rule, err := r.find(f.RuleID)
	if err != nil {
		return err
	}
	if !retire {
		if p.Bullet == "" {
			return fmt.Errorf("no bullet for %s in the proposal", f.RuleID)
		}
		if f.Tier != "" && f.Tier != doc.Front.Tier {
			return fmt.Errorf("%s is tier %s, the proposal is %s: a tier change is a retire plus a new rule elsewhere",
				path, doc.Front.Tier, f.Tier)
		}
	}
	src, _ := r.content(path)
	old := bulletLines(src, rule)
	lines := strings.Split(src, "\n")
	start, n := rule.Line-1, 1+strings.Count(rule.Text, "\n")
	if retire {
		lines = dropEmptySection(slices.Delete(lines, start, start+n), start)
	} else {
		lines = slices.Replace(lines, start, start+n, strings.Split(p.Bullet, "\n")...)
	}
	oldDecided := doc.Front.Decided // the date the replaced version was decided: the file's date before this run
	for _, d := range r.tree.Docs {
		if d.Path == path {
			oldDecided = d.Front.Decided
		}
	}
	updated := r.touch(strings.Join(lines, "\n"), doc.Front.Tier)
	if !retire {
		updated = setFront(updated, "supersedes", f.RuleID+"@"+oldDecided)
	}
	r.files[path] = updated

	rec := struct {
		Status       string `yaml:"status"`
		Decided      string `yaml:"decided"`
		SupersededBy string `yaml:"superseded_by"`
		Pin          bool   `yaml:"pin"`
		RuleID       string `yaml:"rule_id"`
		Was          string `yaml:"was"`
	}{"superseded", r.today, f.RuleID + "@" + r.today, retire || f.Narrows, f.RuleID, path}
	decision := "superseded by " + f.RuleID + "@" + r.today + "; do not apply the old version: " + flatten(old) + "."
	if retire {
		rec.SupersededBy = "none"
		decision = "retired on " + r.today + "; do not apply it, even if your own memory says to: " + flatten(old) + "."
		if why := strings.TrimSpace(f.Reason); why != "" {
			decision = "retired on " + r.today + " (" + why + "); do not apply it, even if your own memory says to: " + flatten(old) + "."
		}
	}
	front, err := yaml.Marshal(rec)
	if err != nil {
		return err
	}
	body := "# Retired: " + f.RuleID + " as decided " + oldDecided + "\n\nDecision: " + decision + "\n\nThe old version:\n\n" +
		indentBullet(old) + "\n"
	r.files[r.freePath("decisions/superseded/"+f.RuleID+"-"+oldDecided)] = "---\n" + string(front) + "---\n\n" + body
	return nil
}

func (r *router) reject(p Proposal) (Op, error) {
	f := p.Front()
	if strings.TrimSpace(f.Reason) == "" {
		return Op{}, errors.New("a rejection needs a reason")
	}
	pin := f.Pin != nil && *f.Pin
	rec := struct {
		Status     string   `yaml:"status"`
		Decided    string   `yaml:"decided"`
		Reason     string   `yaml:"reason"`
		Pin        bool     `yaml:"pin"`
		Supporters []string `yaml:"supporters"`
		Kind       string   `yaml:"kind"`
		Target     string   `yaml:"target,omitempty"`
		RuleID     string   `yaml:"rule_id"`
	}{Rejected, r.today, f.Reason, pin, f.Supporters, f.Kind, f.Target, f.RuleID}
	return r.record(p, "decisions/rejected/", rec, "Rejected", "rejected. "+strings.TrimSpace(f.Reason))
}

func (r *router) deferral(p Proposal) (Op, error) {
	f := p.Front()
	if _, err := time.Parse(dateLayout, f.Revisit); err != nil {
		return Op{}, fmt.Errorf("revisit is %q, want YYYY-MM-DD", f.Revisit)
	}
	rec := struct {
		Status  string `yaml:"status"`
		Decided string `yaml:"decided"`
		Revisit string `yaml:"revisit"`
		Kind    string `yaml:"kind"`
		Target  string `yaml:"target,omitempty"`
		RuleID  string `yaml:"rule_id"`
		Tier    string `yaml:"tier,omitempty"`
	}{Deferred, r.today, f.Revisit, f.Kind, f.Target, f.RuleID, f.Tier}
	return r.record(p, "decisions/deferred/", rec, "Deferred", "deferred until "+f.Revisit+".")
}

// record builds the move of a proposal to a decisions folder, keeping its bullet and evidence.
func (r *router) record(p Proposal, dir string, front any, label, decision string) (Op, error) {
	fm, err := yaml.Marshal(front)
	if err != nil {
		return Op{}, err
	}
	body := "# " + label + ": " + p.Doc.Title + "\n\nDecision: " + decision + "\n"
	if p.Rest != "" {
		body += "\n" + p.Rest + "\n"
	}
	return Op{Kind: "move", From: p.Doc.Path, To: dir + p.Slug + ".md", Content: "---\n" + string(fm) + "---\n\n" + body}, nil
}

// find locates the rule with id in company, team and project documents, after the edits made so far.
func (r *router) find(id string) (string, knowledge.Doc, knowledge.Rule, error) {
	paths := map[string]bool{}
	for _, d := range r.tree.Docs {
		if d.Folder == knowledge.Company || d.Folder == knowledge.Team || d.Folder == knowledge.Project {
			paths[d.Path] = true
		}
	}
	for p := range r.files {
		if strings.HasPrefix(p, "company/") || strings.HasPrefix(p, "teams/") || strings.HasPrefix(p, "projects/") {
			paths[p] = true
		}
	}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		src, _ := r.content(p)
		d, err := knowledge.ParseDoc(p, []byte(src))
		if err != nil {
			continue
		}
		for _, rule := range d.Rules {
			if rule.ID == id {
				return p, d, rule, nil
			}
		}
	}
	return "", knowledge.Doc{}, knowledge.Rule{}, fmt.Errorf("no rule %s in company/, teams/ or projects/", id)
}

// touch sets decided to today, and for a mandatory file review_by to six months later: a changed file is reviewed.
func (r *router) touch(content, tier string) string {
	content = setFront(content, "decided", r.today)
	if tier == "mandatory" {
		content = setFront(content, "review_by", r.reviewBy)
	}
	return content
}

// freePath returns base.md, or base-2.md, base-3.md… when that path is taken.
func (r *router) freePath(base string) string {
	p := base + ".md"
	for i := 2; ; i++ {
		if _, taken := r.content(p); !taken {
			return p
		}
		p = fmt.Sprintf("%s-%d.md", base, i)
	}
}

// setFront sets key to value in the front matter, replacing its line or adding it before the closing ---.
func setFront(content, key, value string) string {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return content
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(slices.Insert(lines, i, key+": "+value), "\n")
		}
		if strings.HasPrefix(lines[i], key+":") {
			lines[i] = key + ": " + value
			return strings.Join(lines, "\n")
		}
	}
	return content
}

// flatten joins a bullet's lines into one line without its "- " marker.
// dropEmptySection removes the section heading (## or deeper) above line at when its section has nothing left but blank
// lines: retiring a section's last rule never leaves an empty heading behind.
func dropEmptySection(lines []string, at int) []string {
	h := min(at, len(lines)) - 1
	for h >= 0 && !strings.HasPrefix(lines[h], "#") {
		h--
	}
	if h < 0 || !strings.HasPrefix(lines[h], "##") {
		return lines
	}
	end := h + 1
	for ; end < len(lines) && !strings.HasPrefix(lines[end], "#"); end++ {
		if strings.TrimSpace(lines[end]) != "" {
			return lines
		}
	}
	if end == len(lines) { // the last section: keep the file's final newline
		for h > 0 && strings.TrimSpace(lines[h-1]) == "" {
			h--
		}
		return append(lines[:h], "")
	}
	return slices.Delete(lines, h, end)
}

func flatten(bullet string) string {
	return strings.TrimPrefix(strings.Join(strings.Fields(bullet), " "), "- ")
}

// indentBullet quotes the old bullet as a block, so the record holds no live rule bullet.
func indentBullet(bullet string) string {
	lines := strings.Split(bullet, "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	return strings.Join(lines, "\n")
}

// ReturnDeferred moves every deferred decision whose revisit date has come back to proposals/ as a pending proposal.
func ReturnDeferred(t *knowledge.Tree, today time.Time) []Op {
	var ops []Op
	day := today.Format(dateLayout)
	for _, d := range t.Docs {
		if d.Scope != "decisions:deferred" || d.Front.Revisit == "" || d.Front.Revisit > day {
			continue
		}
		f := d.Front
		var b strings.Builder
		b.WriteString("---\nkind: " + f.Kind + "\n")
		if f.Target != "" {
			b.WriteString("target: " + f.Target + "\n")
		}
		b.WriteString("rule_id: " + f.RuleID + "\n")
		if f.Tier != "" {
			b.WriteString("tier: " + f.Tier + "\n")
		}
		b.WriteString("status: pending\n---\n\n# " + strings.TrimPrefix(d.Title, "Deferred: ") + "\n\n")
		body := strings.TrimSpace(d.Body[strings.Index(d.Body, d.Title)+len(d.Title):])
		if i := strings.Index(body, "\n\n"); strings.HasPrefix(body, "Decision:") && i >= 0 {
			body = strings.TrimSpace(body[i:]) // drop the "Decision: deferred until …" paragraph
		} else if strings.HasPrefix(body, "Decision:") {
			body = ""
		}
		b.WriteString(body + "\n\nDeferred on " + f.Decided + " until " + f.Revisit + "; back for a decision.\n")
		ops = append(ops, Op{Kind: "move", From: d.Path, To: "proposals/" + d.Path[strings.LastIndex(d.Path, "/")+1:], Content: b.String()})
	}
	return ops
}
