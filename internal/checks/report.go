package checks

import (
	"fmt"
	"strings"
)

// Modes: report shows findings and never fails (each repo's first week); block fails on any kept finding.
const (
	ModeReport = "report"
	ModeBlock  = "block"
)

// Report is the outcome of a run: the findings kept (on changed lines, or all with full), how many were left out as
// old, and whether the check fails.
type Report struct {
	Kept    []Finding
	Ignored int
	Fail    bool
}

// Filter keeps the findings on lines the PR changed (every finding when full is true, and always those without a
// line), and decides whether the check fails in mode.
func Filter(all []Finding, changed Changed, full bool, mode string) Report {
	var r Report
	for _, f := range all {
		if full || f.Line == 0 || changed.Has(f.File, f.Line) {
			r.Kept = append(r.Kept, f)
		} else {
			r.Ignored++
		}
	}
	sortFindings(r.Kept)
	r.Fail = mode == ModeBlock && len(r.Kept) > 0
	return r
}

// Summary renders the report as Markdown for the job summary.
func (r Report) Summary(mode string) string {
	var b strings.Builder
	switch {
	case len(r.Kept) == 0:
		b.WriteString("### cairn checks: no findings on the lines this PR changed\n")
	case mode == ModeReport:
		fmt.Fprintf(&b, "### cairn checks: %d finding(s) (report-only: this check does not fail yet)\n", len(r.Kept))
	default:
		fmt.Fprintf(&b, "### cairn checks: %d finding(s)\n", len(r.Kept))
	}
	if r.Ignored > 0 {
		fmt.Fprintf(&b, "\n%d older finding(s) on lines this PR didn't touch are not reported.\n", r.Ignored)
	}
	if len(r.Kept) > 0 {
		b.WriteString("\n| Tool | Rule | Where | Finding |\n|---|---|---|---|\n")
		for _, f := range r.Kept {
			where := "`" + f.File + "`"
			if f.Line > 0 {
				where = fmt.Sprintf("`%s:%d`", f.File, f.Line)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", f.Tool, f.Rule, where, strings.ReplaceAll(f.Message, "|", `\|`))
		}
	}
	return b.String()
}
