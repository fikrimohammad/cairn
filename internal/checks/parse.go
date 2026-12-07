package checks

import (
	"bufio"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Each tool's output becomes findings named by the knowledge rule the tool enforces, with the tool's own rule in the
// message. Tool rules the knowledge repo hasn't adopted are dropped, so a tool never adds rules nobody decided.

var sdkcheckRules = map[string]string{"error-log-and-return": "GO1", "error-concrete-return": "GO3", "library-panic": "GO4", "test-message": "GO16"}

var hadolintRules = map[string]string{"DL3006": "INF1", "DL3007": "INF1", "DL3002": "CT1", "DL3025": "CT2"}

var squawkRules = map[string]string{
	"prefer-timestamptz": "PG1", "prefer-timestamp-tz": "PG1", "ban-char-field": "PG2", "prefer-text-field": "PG2", "prefer-identity": "PG4",
	"require-concurrent-index-creation": "PG21", "constraint-missing-not-valid": "PG21",
	"ban-concurrent-index-creation-in-transaction": "PG21",
}

// ParseGolangci reads golangci-lint's JSON (`--output.json.path=stdout`, the first line). Run it with
// `--path-mode abs`: v2 otherwise reports paths relative to the config file. root is the repo's absolute path; a
// relative path is taken as relative to dir, the module's path in the repo. Every linter in the shared config enforces
// BE7. A typecheck issue becomes a TOOL finding without a line, so it is always shown. The JSON also carries each finding's source line, which is never copied into a finding.
func ParseGolangci(out, dir, root string) ([]Finding, error) {
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if line == "" {
		return nil, nil
	}
	var r struct {
		Issues []struct {
			FromLinter string `json:"FromLinter"`
			Text       string `json:"Text"`
			Pos        struct {
				Filename string `json:"Filename"`
				Line     int    `json:"Line"`
			} `json:"Pos"`
		} `json:"Issues"`
	}
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		return nil, fmt.Errorf("golangci-lint output: %w", err)
	}
	out2 := make([]Finding, 0, len(r.Issues))
	for _, i := range r.Issues {
		file := path.Join(dir, i.Pos.Filename)
		if path.IsAbs(i.Pos.Filename) {
			file = strings.TrimPrefix(i.Pos.Filename, strings.TrimSuffix(root, "/")+"/")
		}
		if i.FromLinter == "typecheck" { // the package doesn't load: golangci-lint then drops every other finding in the module
			out2 = append(out2, Finding{Tool: Golangci, Rule: "TOOL", File: file, Message: fmt.Sprintf(
				"line %d doesn't type-check, so golangci-lint reported nothing else in this module: %s", i.Pos.Line, strings.TrimSpace(i.Text))})
			continue
		}
		out2 = append(out2, Finding{Tool: Golangci, Rule: "BE7", File: file, Line: i.Pos.Line,
			Message: "[" + i.FromLinter + "] " + i.Text})
	}
	return out2, nil
}

var sdkcheckLine = regexp.MustCompile(`^(.+?):(\d+):\d+: ([a-z-]+): (.*?)(?: \(https?://\S+\))?$`)

// ParseSDKCheck reads go-servicekit's sdkcheck output ("file:line:col: rule: message (guide)"); dir is the module's
// path in the repo.
func ParseSDKCheck(out, dir string) []Finding {
	var fs []Finding
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		m := sdkcheckLine.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil {
			continue
		}
		id, ok := sdkcheckRules[m[3]]
		if !ok {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		fs = append(fs, Finding{Tool: SDKCheck, Rule: id, File: path.Join(dir, path.Clean(m[1])), Line: n, Message: "[" + m[3] + "] " + m[4]})
	}
	return fs
}

// ParseGitleaks reads gitleaks' JSON report (run with --redact, so it carries no secret).
func ParseGitleaks(out string) ([]Finding, error) {
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	var r []struct {
		RuleID      string `json:"RuleID"`
		File        string `json:"File"`
		StartLine   int    `json:"StartLine"`
		Description string `json:"Description"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return nil, fmt.Errorf("gitleaks report: %w", err)
	}
	fs := make([]Finding, 0, len(r))
	for _, g := range r {
		fs = append(fs, Finding{Tool: Gitleaks, Rule: "SEC1", File: g.File, Line: g.StartLine,
			Message: "[" + g.RuleID + "] " + g.Description + " Remove it and rotate it: history keeps it."})
	}
	return fs, nil
}

var commitlintLine = regexp.MustCompile(`^✖\s+(.*?)\s+\[([a-z-]+)\]$`)

// ParseCommitlint reads commitlint's text output for the PR title. Output that holds no finding is a failure of
// commitlint itself (a passing title prints nothing), so it is an error, never a silent pass.
func ParseCommitlint(out string) ([]Finding, error) {
	var fs []Finding
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		m := commitlintLine.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if m == nil {
			continue
		}
		id := "CM1"
		switch {
		case strings.HasPrefix(m[2], "type-"):
			id = "CM2"
		case strings.HasPrefix(m[2], "scope-"):
			id = "CM3"
		case strings.HasPrefix(m[2], "body-"), strings.HasPrefix(m[2], "footer-"):
			id = "CM5"
		}
		fs = append(fs, Finding{Tool: Commitlint, Rule: id, File: "PR title", Message: "[" + m[2] + "] " + m[1]})
	}
	var other []string // anything that is neither a finding nor npm's own chatter
	for l := range strings.SplitSeq(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "npm notice") && !strings.HasPrefix(l, "npm warn") {
			other = append(other, l)
		}
	}
	if len(fs) == 0 && len(other) > 0 && !strings.Contains(out, "found 0 problems") {
		return nil, fmt.Errorf("commitlint printed no findings and no pass: %s", other[0])
	}
	return fs, nil
}

// ToolFailed is the finding for a tool that couldn't run: it is never a silent pass.
func ToolFailed(tool, why string) Finding {
	return Finding{Tool: tool, Rule: "TOOL", File: "(" + tool + ")", Message: "the tool failed, so this PR wasn't checked by it: " + why}
}

// ParseHadolint reads hadolint's JSON (`-f json`).
func ParseHadolint(out string) ([]Finding, error) {
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	var r []struct {
		Code    string `json:"code"`
		File    string `json:"file"`
		Line    int    `json:"line"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return nil, fmt.Errorf("hadolint output: %w", err)
	}
	var fs []Finding
	for _, h := range r {
		if id, ok := hadolintRules[h.Code]; ok {
			fs = append(fs, Finding{Tool: Hadolint, Rule: id, File: h.File, Line: h.Line, Message: "[" + h.Code + "] " + h.Message})
		}
	}
	return fs, nil
}

// ParseSquawk reads squawk's JSON (`--reporter json`); its lines count from 0.
func ParseSquawk(out string) ([]Finding, error) {
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	var r []struct {
		File     string `json:"file"`
		Line     int    `json:"line"`
		Message  string `json:"message"`
		RuleName string `json:"rule_name"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return nil, fmt.Errorf("squawk output: %w", err)
	}
	var fs []Finding
	for _, s := range r {
		if id, ok := squawkRules[s.RuleName]; ok {
			fs = append(fs, Finding{Tool: Squawk, Rule: id, File: s.File, Line: s.Line + 1, Message: "[" + s.RuleName + "] " + s.Message})
		}
	}
	return fs, nil
}
