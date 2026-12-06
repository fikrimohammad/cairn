package validate

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestChainChecks(t *testing.T) {
	t.Run("V4 unindented continuation line", func(t *testing.T) {
		fsys := validRepo()
		fsys["teams/platform/m.md"] = &fstest.MapFile{Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n- PLT9. Build the notification first,\nthen move money.\n")}
		if !hasFinding(run(t, fsys), "V4", "teams/platform/m.md:8", "PLT9 is not pinned whole") {
			t.Error("V4 must catch a continuation line the parser drops")
		}
	})
	t.Run("V4 indented continuation passes", func(t *testing.T) {
		fsys := validRepo()
		fsys["teams/platform/m.md"] = &fstest.MapFile{Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n- PLT9. Build the notification first,\n  then move money.\n")}
		if f := run(t, fsys); len(f) != 0 {
			t.Errorf("findings: %v", f)
		}
	})
	t.Run("V3 over budget", func(t *testing.T) {
		fsys := validRepo()
		var b strings.Builder
		for i := 1; i <= 30; i++ {
			b.WriteString("- PLT" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ". " + strings.Repeat("long rule text ", 10) + "\n")
		}
		fsys["teams/platform/m.md"] = &fstest.MapFile{Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n" + b.String())}
		if !hasFinding(run(t, fsys), "V3", "projects/billing-api", "re-tier before release") {
			t.Error("V3 must fail a chain over 4,000 characters")
		}
	})
}

func hasFinding(findings []Finding, check, where, msg string) bool {
	for _, f := range findings {
		if f.Check == check && f.Where == where && strings.Contains(f.Msg, msg) {
			return true
		}
	}
	return false
}
