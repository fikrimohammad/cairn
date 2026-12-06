package knowledge

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func bundleTree(t *testing.T) *Tree {
	t.Helper()
	tr, err := LoadTree(fstest.MapFS{
		"README.md": {Data: []byte("# cairn\n")},
		"company/knowledge-precedence.md": {Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n- KP1. Specific wins.\n- KP2. Memory is advisory.\n")},
		"company/security.md": {Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: builtin:no-secrets\n---\n\n- SEC2. No secrets in source.\n")},
		"teams/platform/rules/api.md": {Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: test\n---\n\n- PLT1. Notify before moving money.\n")},
		"projects/billing-api/project.md": {Data: []byte(
			"---\ntier: reference\ndecided: 2026-12-04\nteams: [platform]\nrepos: [owner/billing-api, owner/billing-worker]\n---\n\n# Billing API\n")},
		"teams/web/ui.md": {Data: []byte(
			"---\ntier: mandatory\ndecided: 2026-12-04\nreview_by: 2027-06-04\ncheck: agent\n---\n\n- WEB1. Use the design tokens.\n")},
		"projects/storefront/project.md": {Data: []byte(
			"---\ntier: reference\ndecided: 2026-12-04\nteams: [platform, web]\nrepos: [owner/storefront]\n---\n\n# Storefront\n")},
		"decisions/rejected/subject-ref.md": {Data: []byte(
			"---\nstatus: rejected\ndecided: 2026-12-04\nreason: r\npin: true\nsupporters: []\n---\n\n# Rejected: subject ref\n\nDecision: rejected.\n")},
		"proposals/new-rule.md": {Data: []byte("---\nstatus: pending\n---\n\n- PLT7. Not yet decided.\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func untar(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	out := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = b
	}
}

func TestBundle(t *testing.T) {
	data, m, err := bundleTree(t).Bundle("v2026.12.04", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	files := untar(t, data)

	wantBanks := map[string][]string{
		"org-company":             {"company__knowledge-precedence.md", "company__security.md"},
		"org-team-platform":       {"teams__platform__rules__api.md"},
		"org-project-billing-api": {"projects__billing-api__project.md"},
		"org-team-web":            {"teams__web__ui.md"},
		"org-project-storefront":  {"projects__storefront__project.md"},
		"org-decisions":           {"decisions__rejected__subject-ref.md"},
	}
	if m.Format != 1 || m.Tag != "v2026.12.04" || m.Commit != "abc123" || !maps.EqualFunc(m.Banks, wantBanks, slices.Equal[[]string]) {
		t.Errorf("manifest = %+v", m)
	}
	if !maps.Equal(m.Chains, map[string]string{"org-chain-billing-api": "chains/billing-api.md", "org-chain-storefront": "chains/storefront.md"}) {
		t.Errorf("chains = %v, want one per project", m.Chains)
	}
	if c := string(files["chains/storefront.md"]); !strings.Contains(c, "PLT1") || !strings.Contains(c, "WEB1") {
		t.Errorf("a project's chain must merge every listed team's mandatory rules:\n%s", c)
	}
	if c := string(files["chains/billing-api.md"]); strings.Contains(c, "WEB1") {
		t.Error("a team's rules must not reach a project that doesn't list it")
	}
	for name := range files {
		if strings.Contains(name, "proposals") {
			t.Errorf("a proposal was bundled: %s", name)
		}
	}
	var onDisk Manifest
	if err := json.Unmarshal(files["manifest.json"], &onDisk); err != nil || !sameManifest(onDisk, m) {
		t.Errorf("manifest.json differs from the returned manifest (%v)", err)
	}
	if len(m.SHA256) != len(files)-1 {
		t.Errorf("sha256 covers %d files, bundle has %d besides the manifest", len(m.SHA256), len(files)-1)
	}
	for p, want := range m.SHA256 {
		sum := sha256.Sum256(files[p])
		if hex.EncodeToString(sum[:]) != want {
			t.Errorf("sha256 mismatch for %s", p)
		}
	}

	var checks Checks
	if err := json.Unmarshal(files["checks.json"], &checks); err != nil {
		t.Fatal(err)
	}
	wantChecks := Checks{
		Rules: map[string]RuleCheck{"SEC2": {"builtin:no-secrets", "company"}, "PLT1": {"test", "team:platform"}},
		Repos: map[string]RepoScope{"owner/billing-api": {[]string{"platform"}, "billing-api"},
			"owner/billing-worker": {[]string{"platform"}, "billing-api"}, "owner/storefront": {[]string{"platform", "web"}, "storefront"}},
	}
	sameScope := func(a, b RepoScope) bool { return a.Project == b.Project && slices.Equal(a.Teams, b.Teams) }
	if !maps.Equal(checks.Rules, wantChecks.Rules) || !maps.EqualFunc(checks.Repos, wantChecks.Repos, sameScope) {
		t.Errorf("checks.json = %+v, want %+v (KP1/KP2 are check: agent, so absent)", checks, wantChecks)
	}
}

func sameManifest(a, b Manifest) bool {
	return a.Format == b.Format && a.Tag == b.Tag && a.Commit == b.Commit &&
		maps.EqualFunc(a.Banks, b.Banks, slices.Equal[[]string]) && maps.Equal(a.Chains, b.Chains) && maps.Equal(a.SHA256, b.SHA256)
}

func TestBundleIsDeterministic(t *testing.T) {
	a, _, err := bundleTree(t).Bundle("v2026.12.04.1", "abc")
	if err != nil {
		t.Fatal(err)
	}
	b, _, _ := bundleTree(t).Bundle("v2026.12.04.1", "abc")
	if !bytes.Equal(a, b) {
		t.Fatal("two builds of the same tree and tag differ")
	}
}

func TestBundleRejectsBadTag(t *testing.T) {
	for _, tag := range []string{"2026.12.04", "v1.2.3", "latest", "v2026.12.4"} {
		if _, _, err := bundleTree(t).Bundle(tag, ""); err == nil {
			t.Errorf("tag %q was accepted", tag)
		}
	}
}
