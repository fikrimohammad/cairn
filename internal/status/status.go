// Package status builds `cairn status`: one read-only screen of the pilot's moving parts, each line flagged when it
// needs the engineer (pilot-ops.md, day-to-day status). Build is pure; the command gathers its inputs.
package status

import (
	"fmt"
	"strings"
	"time"
)

// LastRun is /cairn/state/last-<job>.json, written by `cairn run` after each scheduled run.
type LastRun struct {
	Job   string    `json:"job"`
	At    time.Time `json:"at"`
	Line  string    `json:"line"`
	Error string    `json:"error,omitempty"`
}

// PR is an open promotion PR.
type PR struct {
	URL     string
	Created time.Time
	Auto    bool
}

// Inputs is everything the screen shows. A nil pointer is "never happened"; an Err is "couldn't find out".
type Inputs struct {
	Now time.Time

	AppliedTag string    // applied.json; "" when nothing was applied
	AppliedAt  time.Time //
	LatestTag  string    // the knowledge repo's latest release
	LatestAt   time.Time // its publication
	LatestErr  error

	Sync, Promote, Scan *LastRun

	PRs   []PR // open PRs labelled proposals
	PRErr error

	Hits, Unreviewed int // the last scan's hits, and those not marked reviewed
	ScanErr          error

	HealthErr error
}

// Line is one row of the screen.
type Line struct {
	Name      string
	Value     string
	Attention bool
}

// Thresholds (pilot-ops.md): a release may wait 30 min to be applied, a sync runs every 10 min, promotion and the
// scan weekly, and an expert PR is reviewed within 7 days.
const (
	ApplyGrace  = 30 * time.Minute
	SyncStale   = 30 * time.Minute
	WeeklyStale = 8 * 24 * time.Hour
	ExpertStale = 7 * 24 * time.Hour
)

// Build turns the inputs into the screen's lines, in order.
func Build(in Inputs) []Line {
	ago := func(t time.Time) string {
		switch d := in.Now.Sub(t); {
		case d < time.Hour:
			return fmt.Sprintf("%dm ago", int(d.Minutes()))
		case d < 48*time.Hour:
			return fmt.Sprintf("%dh ago", int(d.Hours()))
		default:
			return fmt.Sprintf("%dd ago", int(d.Hours()/24))
		}
	}
	var out []Line
	add := func(name string, attention bool, format string, a ...any) {
		out = append(out, Line{name, fmt.Sprintf(format, a...), attention})
	}

	switch {
	case in.LatestErr != nil:
		add("release", true, "applied %s; latest unknown: %v", or(in.AppliedTag, "nothing"), in.LatestErr)
	case in.AppliedTag == "":
		add("release", true, "nothing applied; latest %s", in.LatestTag)
	case in.AppliedTag != in.LatestTag:
		add("release", in.Now.Sub(in.LatestAt) > ApplyGrace, "applied %s (%s); latest %s, published %s",
			in.AppliedTag, ago(in.AppliedAt), in.LatestTag, ago(in.LatestAt))
	default:
		add("release", false, "%s, applied %s", in.AppliedTag, ago(in.AppliedAt))
	}

	job := func(name string, r *LastRun, stale time.Duration, ok func(string) bool) {
		switch {
		case r == nil:
			add(name, true, "no run recorded")
		case r.Error != "":
			add(name, true, "failed %s: %s", ago(r.At), r.Error)
		default:
			add(name, in.Now.Sub(r.At) > stale || !ok(r.Line), "%s: %s", ago(r.At), r.Line)
		}
	}
	job("sync", in.Sync, SyncStale, func(l string) bool {
		return strings.Contains(l, `result="up to date"`) || strings.Contains(l, `result="applied"`)
	})
	job("promotion", in.Promote, WeeklyStale, func(string) bool { return true })

	var expert []string
	stuck := false
	for _, p := range in.PRs {
		if p.Auto { // the bot merges an auto PR in minutes: one still open failed a check
			stuck = true
			expert = append(expert, fmt.Sprintf("auto %s open %s", p.URL, ago(p.Created)))
			continue
		}
		stuck = stuck || in.Now.Sub(p.Created) > ExpertStale
		expert = append(expert, fmt.Sprintf("%s open %s", p.URL, ago(p.Created)))
	}
	switch {
	case in.PRErr != nil:
		add("proposals", true, "unknown: %v", in.PRErr)
	case len(expert) == 0:
		add("proposals", false, "no open PR")
	default:
		add("proposals", stuck, "%s", strings.Join(expert, "; "))
	}

	switch {
	case in.ScanErr != nil:
		add("scan", true, "unknown: %v", in.ScanErr)
	default:
		job("scan", in.Scan, WeeklyStale, func(string) bool { return in.Unreviewed == 0 })
		if in.Scan != nil && in.Scan.Error == "" {
			out[len(out)-1].Value += fmt.Sprintf(" (%d unreviewed of %d hits)", in.Unreviewed, in.Hits)
		}
	}

	if in.HealthErr != nil {
		add("hindsight", true, "not healthy: %v", in.HealthErr)
	} else {
		add("hindsight", false, "healthy")
	}
	return out
}

// Render is the screen: "!" marks a line that needs the engineer.
func Render(lines []Line) string {
	var b strings.Builder
	for _, l := range lines {
		mark := " "
		if l.Attention {
			mark = "!"
		}
		fmt.Fprintf(&b, "%s %-10s %s\n", mark, l.Name, l.Value)
	}
	return b.String()
}

// Attention reports whether any line needs the engineer.
func Attention(lines []Line) bool {
	for _, l := range lines {
		if l.Attention {
			return true
		}
	}
	return false
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}
