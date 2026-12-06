package validate

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

var tiers = map[string]bool{"mandatory": true, "recommended": true, "reference": true}

// documentKeys are the front-matter keys a knowledge document may carry; anything else is likely a typo.
var documentKeys = map[string]bool{"tier": true, "decided": true, "review_by": true, "supersedes": true, "check": true,
	"teams": true, "repos": true}

// decisionKeys lists, per decisions/ subfolder, the keys that must be present (any others are allowed).
var decisionKeys = map[string][]string{
	"rejected":   {"status", "decided", "reason", "pin", "supporters"},
	"deferred":   {"status", "decided", "revisit"},
	"superseded": {"status", "decided", "superseded_by", "pin"},
}

// frontMatter is V1: every document has valid front matter for its folder and tier.
func frontMatter(t *knowledge.Tree) []Finding {
	var out []Finding
	add := func(where, format string, a ...any) {
		out = append(out, Finding{"V1", where, fmt.Sprintf(format, a...)})
	}
	for _, err := range t.ParseErrors {
		add(strings.SplitN(err.Error(), ":", 2)[0], "%s", strings.TrimSpace(strings.SplitN(err.Error(), ":", 2)[1]))
	}
	for _, d := range t.Docs {
		switch d.Folder {
		case knowledge.Company, knowledge.Team, knowledge.Project:
			if !d.HasFront {
				add(d.Path, "missing front matter (--- … ---) with at least tier and decided")
				continue
			}
			f := d.Front
			if !tiers[f.Tier] {
				add(d.Path, "tier is %q, want mandatory, recommended or reference", f.Tier)
			}
			checkDate(add, d.Path, "decided", f.Decided, true)
			checkDate(add, d.Path, "review_by", f.ReviewBy, f.Tier == "mandatory")
			if f.Tier == "mandatory" && f.Check == "" {
				add(d.Path, "a mandatory document needs check: builtin:<name>, test or agent")
			}
			for _, k := range sortedKeys(f.Raw) {
				if !documentKeys[k] {
					add(d.Path, "unknown front-matter key %q", k)
				}
			}
		case knowledge.Decision:
			kind := strings.TrimPrefix(d.Scope, "decisions:")
			want, known := decisionKeys[kind]
			if !known {
				continue // V10 reports unknown decision folders
			}
			if !d.HasFront {
				add(d.Path, "missing front matter")
				continue
			}
			for _, k := range want {
				if _, ok := d.Front.Raw[k]; !ok {
					add(d.Path, "a %s decision needs %q", kind, k)
				}
			}
			checkDate(add, d.Path, "decided", d.Front.Decided, true)
			if kind == "deferred" {
				checkDate(add, d.Path, "revisit", d.Front.Revisit, true)
			}
			if !strings.Contains(d.Body, "Decision:") {
				add(d.Path, "a decision needs a \"Decision:\" paragraph")
			}
		}
	}
	return out
}

func checkDate(add func(string, string, ...any), path, key, value string, required bool) {
	if value == "" {
		if required {
			add(path, "missing %s (YYYY-MM-DD)", key)
		}
		return
	}
	if _, err := time.Parse("2006-01-02", value); err != nil {
		add(path, "%s is %q, want YYYY-MM-DD", key, value)
	}
}

// ruleIDs is V2: every rule bullet in company, team and project documents has a well-formed, unique id.
func ruleIDs(t *knowledge.Tree) []Finding {
	var out []Finding
	first := map[string]string{}
	for _, d := range t.Docs {
		if d.Folder != knowledge.Company && d.Folder != knowledge.Team && d.Folder != knowledge.Project {
			continue
		}
		for _, r := range d.Rules {
			where := fmt.Sprintf("%s:%d", d.Path, r.Line)
			if !r.Valid {
				out = append(out, Finding{"V2", where, fmt.Sprintf("rule id %q must look like NM1, PLT7 or LG-2", r.ID)})
				continue
			}
			if prev, dup := first[r.ID]; dup {
				out = append(out, Finding{"V2", where, fmt.Sprintf("rule id %s is already used at %s", r.ID, prev)})
				continue
			}
			first[r.ID] = where
		}
	}
	return out
}

// precedenceRules is V7: KP1 and KP2 exist, at tier mandatory, in company/knowledge-precedence.md.
func precedenceRules(t *knowledge.Tree) []Finding {
	const path = "company/knowledge-precedence.md"
	for _, d := range t.Docs {
		if d.Path != path {
			continue
		}
		var out []Finding
		if d.Front.Tier != "mandatory" {
			out = append(out, Finding{"V7", path, "must be tier mandatory"})
		}
		has := map[string]bool{}
		for _, r := range d.Rules {
			has[r.ID] = true
		}
		for _, id := range []string{"KP1", "KP2"} {
			if !has[id] {
				out = append(out, Finding{"V7", path, id + " is missing"})
			}
		}
		return out
	}
	return []Finding{{"V7", path, "missing: KP1 and KP2 must be pinned for every agent"}}
}

// rootFiles may sit at the repo root besides the knowledge folders.
var rootFiles = map[string]bool{"README.md": true, "CODEOWNERS": true, ".gitignore": true}

// allowedPaths is V10: knowledge lives only in company/, teams/<team>/, projects/<project>/, proposals/ and
// decisions/{rejected,deferred,superseded}/, as Markdown; tools/, deploy/ and .github/ are skipped by the tree walk.
func allowedPaths(t *knowledge.Tree) []Finding {
	var out []Finding
	for _, p := range t.Files {
		if !strings.Contains(p, "/") {
			if !rootFiles[p] {
				out = append(out, Finding{"V10", p, "unexpected file at the repo root"})
			}
			continue
		}
		parts := strings.Split(p, "/")
		ok := false
		switch parts[0] {
		case "company", "proposals":
			ok = true
		case "teams", "projects":
			ok = len(parts) > 2
		case "decisions":
			_, known := decisionKeys[parts[1]]
			ok = len(parts) > 2 && known
		}
		switch {
		case !ok:
			out = append(out, Finding{"V10", p, "outside company/, teams/<team>/, projects/<project>/, proposals/ and decisions/{rejected,deferred,superseded}/"})
		case !strings.HasSuffix(p, ".md"):
			out = append(out, Finding{"V10", p, "only Markdown documents belong in the knowledge folders"})
		}
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortStrings(s []string) { sort.Strings(s) }
