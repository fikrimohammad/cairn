package review

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// Result is what a comment's commands did: the file operations, and one reply line per command.
type Result struct {
	Ops     []Op
	Replies []string
}

var (
	acceptRe = regexp.MustCompile(`^/accept\s+(\S+)((?:\s+(?:tier|target)=\S+)*)\s*$`)
	rejectRe = regexp.MustCompile(`^/reject\s+(\S+)\s+reason:\s*(.*?)(\s+pin)?\s*$`)
	deferRe  = regexp.MustCompile(`^/defer\s+(\S+)\s+until:\s*(\d{4}-\d{2}-\d{2})\s*$`)
	retireRe = regexp.MustCompile(`^/retire\s+(\S+)\s+reason:\s*(.+?)\s*$`)
)

// Owners returns the GitHub logins named in a CODEOWNERS file (teams, written @org/team, are ignored).
func Owners(codeowners string) []string {
	var out []string
	for line := range strings.SplitSeq(codeowners, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		for f := range strings.FieldsSeq(line) {
			if strings.HasPrefix(f, "@") && !strings.Contains(f, "/") {
				out = append(out, strings.TrimPrefix(f, "@"))
			}
		}
	}
	return out
}

// Commands applies every slash command in a PR comment by author. Only CODEOWNERS may decide; every command gets a
// reply, a refusal included. The result's operations edit proposal files; Route then moves them.
func Commands(t *knowledge.Tree, author string, owners []string, body string, today time.Time) Result {
	var res Result
	var cmds []string
	for line := range strings.SplitSeq(body, "\n") {
		if l := strings.TrimSpace(line); strings.HasPrefix(l, "/") {
			cmds = append(cmds, l)
		}
	}
	if len(cmds) == 0 {
		return res
	}
	allowed := false
	for _, o := range owners {
		if strings.EqualFold(o, author) {
			allowed = true
		}
	}
	if !allowed {
		res.Replies = append(res.Replies, fmt.Sprintf("Refused: @%s is not in CODEOWNERS, so these commands were not applied.", author))
		return res
	}
	edited := map[string]string{} // proposal path → content after the commands so far
	for _, c := range cmds {
		res.Replies = append(res.Replies, apply(t, edited, c, today))
	}
	for _, p := range slices.Sorted(maps.Keys(edited)) {
		res.Ops = append(res.Ops, Op{Kind: "write", To: p, Content: edited[p]})
	}
	return res
}

func apply(t *knowledge.Tree, edited map[string]string, cmd string, today time.Time) string {
	switch {
	case acceptRe.MatchString(cmd):
		m := acceptRe.FindStringSubmatch(cmd)
		path, content, ok := proposalFile(t, edited, m[1])
		if !ok {
			return fmt.Sprintf("Refused %#q: no proposal %q.", cmd, m[1])
		}
		content = setFront(content, "status", Accepted)
		var changes []string
		for opt := range strings.FieldsSeq(m[2]) {
			k, v, _ := strings.Cut(opt, "=")
			if k == "tier" && v != "mandatory" && v != "recommended" && v != "reference" {
				return fmt.Sprintf("Refused %#q: tier must be mandatory, recommended or reference.", cmd)
			}
			content = setFront(content, k, v)
			changes = append(changes, k+"="+v)
		}
		edited[path] = content
		if len(changes) > 0 {
			return fmt.Sprintf("Accepted %s (%s).", m[1], strings.Join(changes, ", "))
		}
		return fmt.Sprintf("Accepted %s.", m[1])
	case rejectRe.MatchString(cmd):
		m := rejectRe.FindStringSubmatch(cmd)
		if strings.TrimSpace(m[2]) == "" {
			return fmt.Sprintf("Refused %#q: a rejection needs a reason.", cmd)
		}
		path, content, ok := proposalFile(t, edited, m[1])
		if !ok {
			return fmt.Sprintf("Refused %#q: no proposal %q.", cmd, m[1])
		}
		pin := strings.TrimSpace(m[3]) == "pin"
		content = setFront(setFront(setFront(content, "status", Rejected), "reason", quote(m[2])), "pin", strconv.FormatBool(pin))
		edited[path] = content
		if pin {
			return fmt.Sprintf("Rejected %s (pinned): %s", m[1], m[2])
		}
		return fmt.Sprintf("Rejected %s: %s", m[1], m[2])
	case deferRe.MatchString(cmd):
		m := deferRe.FindStringSubmatch(cmd)
		d, err := time.Parse(dateLayout, m[2])
		if err != nil || !d.After(today) {
			return fmt.Sprintf("Refused %#q: until must be a future date (YYYY-MM-DD).", cmd)
		}
		path, content, ok := proposalFile(t, edited, m[1])
		if !ok {
			return fmt.Sprintf("Refused %#q: no proposal %q.", cmd, m[1])
		}
		edited[path] = setFront(setFront(content, "status", Deferred), "revisit", m[2])
		return fmt.Sprintf("Deferred %s until %s.", m[1], m[2])
	case retireRe.MatchString(cmd):
		m := retireRe.FindStringSubmatch(cmd)
		if !ruleExists(t, m[1]) {
			return fmt.Sprintf("Refused %#q: no rule %s in company/, teams/ or projects/.", cmd, m[1])
		}
		path := "proposals/retire-" + strings.ToLower(m[1]) + ".md"
		edited[path] = "---\nkind: retire\nrule_id: " + m[1] + "\nstatus: accepted\nreason: " + quote(m[2]) +
			"\n---\n\n# Retire " + m[1] + "\n\nRequested in the PR: " + m[2] + "\n"
		return fmt.Sprintf("Retiring %s: %s", m[1], m[2])
	case strings.HasPrefix(cmd, "/accept"), strings.HasPrefix(cmd, "/reject"), strings.HasPrefix(cmd, "/defer"), strings.HasPrefix(cmd, "/retire"):
		return fmt.Sprintf("Refused %#q: expected `/accept <slug> [tier=…] [target=…]`, `/reject <slug> reason: <text> [pin]`, "+
			"`/defer <slug> until: YYYY-MM-DD` or `/retire <RULE-ID> reason: <text>`.", cmd)
	default:
		return fmt.Sprintf("Ignored %#q: not a cairn command.", cmd)
	}
}

// proposalFile returns a proposal's path and current content (after earlier commands in the same comment).
func proposalFile(t *knowledge.Tree, edited map[string]string, slug string) (path, content string, ok bool) {
	path = "proposals/" + slug + ".md"
	if c, found := edited[path]; found {
		return path, c, true
	}
	for _, d := range t.Docs {
		if d.Path == path {
			return path, d.Source, true
		}
	}
	return "", "", false
}

func ruleExists(t *knowledge.Tree, id string) bool {
	for _, d := range t.Docs {
		if d.Folder == knowledge.Company || d.Folder == knowledge.Team || d.Folder == knowledge.Project {
			for _, r := range d.Rules {
				if r.ID == id {
					return true
				}
			}
		}
	}
	return false
}

// quote makes text safe as a YAML scalar.
func quote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), `\`, `\\`), `"`, `\"`) + `"`
}
