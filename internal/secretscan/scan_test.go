package secretscan

import (
	"strings"
	"testing"
)

// Fake values are assembled at runtime so no token-shaped string is ever committed (GitHub push protection, and
// good hygiene). None of them is a real credential.
func j(parts ...string) string { return strings.Join(parts, "") }

var r = strings.Repeat

func TestMustBlock(t *testing.T) {
	cases := []struct{ text, label string }{
		{j("-----BEGIN ", "OPENSSH PRIVATE KEY-----"), "private_key"},
		{j("-----BEGIN ", "RSA PRIVATE KEY-----"), "private_key"},
		{j("-----BEGIN ", "PUBLIC KEY-----"), "public_key"},
		{j("deploy key: ssh-ed25519 ", "AAAA", r("C3Nz", 10), " ci@host"), "ssh_public_key"},
		{j("token gh", "p_", r("a1B2", 9)), "github_token"},
		{j("github", "_pat_", r("11AB_cd", 7)), "github_token"},
		{j("sk", "_live_", r("4eC3", 6)), "stripe_key"},
		{j("xo", "xb-", "1234567890-", r("abc", 5)), "slack_token"},
		{j("AK", "IA", "IOSFODNN7EXAMPLE"), "aws_access_key"},
		{j("AI", "za", r("Sy1x", 8), "abc"), "google_api_key"},
		{j("sk", "-ant-", r("api03_", 5)), "llm_api_key"},
		{j("nt", "n_", r("Ab3", 12)), "notion_token"},
		{j("ey", "JhbGciOiJIUzI1NiJ9.", "ey", "JzdWIiOiIxMjMifQ.", "dozjgNryP4J3jVmNHl0w5N"), "jwt"},
		{j("DATABASE_URL=postgres://app:", "Hunter2x", "@db:5432/app"), "url_credentials"},
		{j("Authorization: ", "Bearer ", r("abc123", 3)), "authorization_header"},
		{j("Authorization: ", "Basic ", "dXNlcjpwYXNz"), "authorization_header"},
		{j("DB_PASS", "WORD=", "correcthorse"), "secret_assignment"},
		{j("api_", "key: ", "\"9f8e7d6c5b\""), "secret_assignment"},
		{j("JWT_SEC", "RET=", "supersecretvalue"), "secret_assignment"},
		{j("contact maria.santos", "@", "acme.example for access"), "email_address"},
		{j("call +62 ", "812-3456-7890"), "phone_international"},
		{j("call +1 ", "(415) 555 0142"), "phone_international"},
		{j("hubungi ", "0812-3456-7890."), "phone_national"},
		{j("call ", "(415) 555-0142"), "phone_national"},
		{j("call ", "415.555.0142 today"), "phone_national"},
		{j("wa ", "081234567890"), "phone_national"},
		{j("path /tmp/0371/x and call ", "0812-3456-7890"), "phone_national"}, // a path elsewhere on the line hides nothing
	}
	for _, c := range cases {
		hits := Scan(c.text)
		found := false
		for _, h := range hits {
			found = found || h.Label == c.label
		}
		if !found {
			t.Errorf("label %s not found in a must-block case (hits %v)", c.label, hits)
		}
	}
}

func TestMustPass(t *testing.T) {
	cases := []string{
		"- SEC2. Never commit secrets, API keys, passwords or tokens.",
		"Rotate the key when someone leaves; store it in the vault, not in the repo.",
		"request id 3f2b1c9e-7a4d-4e8b-9c1a-2b3c4d5e6f70",
		"commit 1600380a9b2c4d5e6f7a8b9c0d1e2f3a4b5c6d7e",
		"image digest sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"Hindsight 1.3.0, Go 1.26.5, decided 2026-12-04, review by 2027-06-04",
		"token_count: 1234 and max_tokens: 2000",
		"API_KEY=${CAIRN_LLM_API_KEY}",
		"password: <set in .env>",
		"Authorization: Bearer <token>",
		"Use the `X-API-Key` header for service calls.",
		"Timeouts are 30s; retries are 3 with backoff 0.5s, 1s.",
		"Release tags look like v2026.12.04.1.",
		"Order total 1234567 cents.",
		"S=/tmp/claude-1000/s/037178817774/scratchpad;",
		"cp apply.go /tmp/claude-1000/s/0371788177…",
		`C:\\Users\\dev\\081234567890\\notes.txt`,
		"https://example.com/u/+62-812-3456-7890",
	}
	for _, text := range cases {
		if hits := Scan(text); len(hits) != 0 {
			t.Errorf("must-pass case flagged %v: %q", hits, text)
		}
	}
}

func TestHitsCarryLineAndNoValue(t *testing.T) {
	text := "line one\n" + j("contact a.b", "@", "acme.example") + "\nline three"
	hits := Scan(text)
	if len(hits) != 1 || hits[0].Line != 2 || hits[0].Label != "email_address" {
		t.Fatalf("hits = %+v, want one email_address on line 2", hits)
	}
}
