// Package secretscan finds secrets and contact details in text, bluntly: it blocks a PR rather than redacting, so a
// false positive costs one reword and the patterns carry one exclusion: a phone-shaped number in a path (beside a
// slash or backslash) is an id, not a phone. It is independent of the Hindsight redactor.
package secretscan

import (
	"regexp"
	"strings"
)

// Hit is one finding: where and what kind. It never carries the matched value.
type Hit struct {
	Line  int // 1-based
	Label string
}

type pattern struct {
	label string
	re    *regexp.Regexp
}

// pathSafe labels skip a match beside a slash or backslash: a path segment, not a hit.
var pathSafe = map[string]bool{"phone_international": true, "phone_national": true}

// patterns are Go RE2; order only decides the order of hits on one line.
var patterns = []pattern{
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY( BLOCK)?-----`)},
	{"public_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PUBLIC KEY( BLOCK)?-----`)},
	{"ssh_public_key", regexp.MustCompile(`\b(?:ssh-(?:rsa|ed25519|dss)|ecdsa-sha2-nistp\d+|sk-(?:ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com) AAAA[A-Za-z0-9+/]{20,}`)},
	{"github_token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})`)},
	{"stripe_key", regexp.MustCompile(`\b(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{16,}`)},
	{"slack_token", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`)},
	{"aws_access_key", regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`)},
	{"google_api_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`)},
	{"llm_api_key", regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}`)},
	{"notion_token", regexp.MustCompile(`\b(?:ntn_[A-Za-z0-9]{30,}|secret_[A-Za-z0-9]{40,})`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)},
	{"url_credentials", regexp.MustCompile(`\b[a-z][a-z0-9+.-]*://[^/\s:@]+:[^/\s@]+@`)},
	{"authorization_header", regexp.MustCompile(`(?i)\bauthorization\s*:\s*(?:bearer|basic|token)\s+[A-Za-z0-9._~+/=-]{8,}`)},
	{"secret_assignment", regexp.MustCompile(`(?i)\b[\w.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)[\w.-]*["']?\s*[:=]\s*["']?[^\s"'<>{}$*]{6,}`)},
	{"email_address", regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}\b`)},
	{"phone_international", regexp.MustCompile(`\+\d{1,3}[\s.-]?\(?\d{1,4}\)?(?:[\s.-]?\d{2,4}){2,4}\b`)},
	{"phone_national", regexp.MustCompile(`\b0\d{2,3}[\s.-]?\d{3,4}[\s.-]?\d{3,4}\b|\(\d{3}\)\s?\d{3}[\s.-]\d{4}\b|\b\d{3}[.-]\d{3}[.-]\d{4}\b`)},
}

// Labels lists every label the scan can report.
func Labels() []string {
	out := make([]string, len(patterns))
	for i, p := range patterns {
		out[i] = p.label
	}
	return out
}

// Scan returns one hit per label per line.
func Scan(text string) []Hit {
	var hits []Hit
	for i, line := range strings.Split(text, "\n") {
		for _, p := range patterns {
			if p.matches(line) {
				hits = append(hits, Hit{Line: i + 1, Label: p.label})
			}
		}
	}
	return hits
}

func (p pattern) matches(line string) bool {
	if !pathSafe[p.label] {
		return p.re.MatchString(line)
	}
	slash := func(i int) bool { return i >= 0 && i < len(line) && (line[i] == '/' || line[i] == '\\') }
	for _, m := range p.re.FindAllStringIndex(line, -1) {
		if !slash(m[0]-1) && !slash(m[1]) {
			return true
		}
	}
	return false
}
