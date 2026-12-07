// Package validate runs the checks every cairn PR must pass (V1–V15, see docs/specs/org-pilot/).
package validate

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// Finding is one problem: which check, where, and what is wrong. It never carries a secret's value.
type Finding struct {
	Check string // "V1" … "V15"
	Where string // file, file:line, rule id or team
	Msg   string
}

func (f Finding) String() string { return fmt.Sprintf("%s %s: %s", f.Check, f.Where, f.Msg) }

// Check inspects the whole tree and returns its findings.
type Check func(t *knowledge.Tree) []Finding

// checks run in this order; later tasks append V3–V6, V8, V9 and V11–V15.
var checks = []Check{frontMatter, ruleIDs, precedenceRules, allowedPaths}

// Options changes what Run checks.
type Options struct {
	// RequireDecided adds V12: no proposal may be pending. validate.yml sets it on PRs labelled "proposals".
	RequireDecided bool
	// AutoBase adds V15 for a PR labelled "auto": the tree as it was on the PR's base, to compare against.
	AutoBase *knowledge.Tree
}

// Run returns every finding, sorted by check, then location.
func Run(t *knowledge.Tree) []Finding { return RunWith(t, Options{}) }

// RunWith is Run with options.
func RunWith(t *knowledge.Tree, o Options) []Finding {
	out := make([]Finding, 0, len(checks))
	for _, c := range checks {
		out = append(out, c(t)...)
	}
	if o.RequireDecided {
		out = append(out, undecided(t)...)
	}
	if o.AutoBase != nil {
		out = append(out, auto(t, o.AutoBase)...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := checkNum(out[i].Check), checkNum(out[j].Check); a != b {
			return a < b
		}
		return out[i].Where < out[j].Where
	})
	return out
}

func checkNum(id string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "V"))
	if err != nil {
		return 0
	}
	return n
}
