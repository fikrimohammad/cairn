package validate

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestContentChecks(t *testing.T) {
	t.Run("V8 broken link", func(t *testing.T) {
		fsys := validRepo()
		fsys["teams/platform/api.md"] = &fstest.MapFile{Data: []byte(
			"---\ntier: recommended\ndecided: 2026-12-04\n---\n\nSee [the precedence rules](../../company/missing.md).\n")}
		if !hasFinding(run(t, fsys), "V8", "teams/platform/api.md:6", "points at no file") {
			t.Error("V8 must fail a broken relative link")
		}
	})
	t.Run("V8 valid, external and anchor links pass", func(t *testing.T) {
		fsys := validRepo()
		fsys["teams/platform/api.md"] = &fstest.MapFile{Data: []byte("---\ntier: recommended\ndecided: 2026-12-04\n---\n\n" +
			"See [KP](../../company/knowledge-precedence.md#kp1), [docs](https://example.org/x) and [below](#rules).\n")}
		if f := run(t, fsys); len(f) != 0 {
			t.Errorf("findings: %v", f)
		}
	})
	t.Run("V9 email in a rule", func(t *testing.T) {
		fsys := validRepo()
		email := strings.Join([]string{"ops", "@", "acme.example"}, "")
		fsys["teams/platform/api.md"] = &fstest.MapFile{Data: []byte(
			"---\ntier: recommended\ndecided: 2026-12-04\n---\n\n- PLT1. Escalate to " + email + ".\n")}
		findings := run(t, fsys)
		if !hasFinding(findings, "V9", "teams/platform/api.md:6", "email address") {
			t.Fatalf("V9 must catch an email address: %v", findings)
		}
		for _, f := range findings {
			if strings.Contains(f.String(), email) {
				t.Errorf("a finding printed the matched value: %s", f)
			}
		}
	})
}
