package status

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

// healthy is a fixture where nothing needs the engineer.
func healthy() Inputs {
	return Inputs{
		Now:        now,
		AppliedTag: "v2026.12.14", AppliedAt: now.Add(-6 * 24 * time.Hour),
		LatestTag: "v2026.12.14", LatestAt: now.Add(-6 * 24 * time.Hour),
		Sync:    &LastRun{Job: "sync", At: now.Add(-4 * time.Minute), Line: `tag=v2026.12.14 result="up to date" ingested=0`},
		Promote: &LastRun{Job: "promote", At: now.Add(-26 * time.Hour), Line: "release v2026.12.14; nothing new: no PR"},
		Scan:    &LastRun{Job: "scan", At: now.Add(-27 * time.Hour), Line: "13 banks, 1300 facts, 40 documents, 2 hits"},
		Hits:    2,
		PRs:     []PR{{URL: "https://github.com/o/k/pull/30", Created: now.Add(-3 * 24 * time.Hour)}},
	}
}

func flagged(in Inputs) map[string]bool {
	out := map[string]bool{}
	for _, l := range Build(in) {
		if l.Attention {
			out[l.Name] = true
		}
	}
	return out
}

func TestHealthyIsQuiet(t *testing.T) {
	lines := Build(healthy())
	if Attention(lines) {
		t.Errorf("a healthy state needs attention:\n%s", Render(lines))
	}
	if len(lines) != 6 {
		t.Errorf("%d lines, want 6:\n%s", len(lines), Render(lines))
	}
	// A new release inside its grace period is not yet late.
	in := healthy()
	in.LatestTag, in.LatestAt = "v2026.12.21", now.Add(-10*time.Minute)
	if f := flagged(in); f["release"] {
		t.Error("a release published 10 min ago is flagged")
	}
}

func TestEachConditionTriggers(t *testing.T) {
	for _, tt := range []struct {
		line string
		set  func(*Inputs)
	}{
		{"release", func(in *Inputs) { in.LatestTag, in.LatestAt = "v2026.12.21", now.Add(-31*time.Minute) }},
		{"release", func(in *Inputs) { in.AppliedTag = "" }},
		{"release", func(in *Inputs) { in.LatestErr = errors.New("GitHub 503") }},
		{"sync", func(in *Inputs) { in.Sync.Line = `tag=v2026.12.14 result="drift repaired"` }},
		{"sync", func(in *Inputs) { in.Sync.Error = "verify: 2 differences" }},
		{"sync", func(in *Inputs) { in.Sync.At = now.Add(-31 * time.Minute) }},
		{"sync", func(in *Inputs) { in.Sync = nil }},
		{"promotion", func(in *Inputs) { in.Promote.At = now.Add(-8*24*time.Hour - time.Minute) }},
		{"promotion", func(in *Inputs) { in.Promote.Error = "summarize: 502" }},
		{"proposals", func(in *Inputs) { in.PRs[0].Created = now.Add(-7*24*time.Hour - time.Minute) }},
		{"proposals", func(in *Inputs) { in.PRs = append(in.PRs, PR{URL: "u", Created: now.Add(-time.Hour), Auto: true}) }},
		{"proposals", func(in *Inputs) { in.PRErr = errors.New("GitHub 403") }},
		{"scan", func(in *Inputs) { in.Unreviewed = 1 }},
		{"scan", func(in *Inputs) { in.Scan = nil }},
		{"scan", func(in *Inputs) { in.ScanErr = errors.New("scan.json: bad JSON") }},
		{"hindsight", func(in *Inputs) { in.HealthErr = errors.New("connection refused") }},
	} {
		in := healthy()
		tt.set(&in)
		f := flagged(in)
		if !f[tt.line] || len(f) != 1 {
			t.Errorf("%s: flagged %v, want only %s:\n%s", tt.line, f, tt.line, Render(Build(in)))
		}
	}
}

func TestRender(t *testing.T) {
	in := healthy()
	in.Unreviewed = 1
	got := Render(Build(in))
	for _, want := range []string{"  release    v2026.12.14, applied 6d ago\n", "! scan       27h ago: 13 banks",
		"(1 unreviewed of 2 hits)", "  hindsight  healthy\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("render lacks %q:\n%s", want, got)
		}
	}
}
