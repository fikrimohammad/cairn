// Package checks runs the deterministic tools that enforce the knowledge repo's tool-checkable rules on a product
// repo's pull request (see rule-checks.md): it decides which tools apply, which lines the PR changed, and which
// findings to report.
package checks

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Finding is one problem a tool or a cairn check reported. Line 0 means the finding is about the PR or the whole file
// (a PR title, a PR's size), so it is never filtered by the changed lines.
type Finding struct {
	Tool    string `json:"tool"`
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func (f Finding) String() string {
	where := f.File
	if f.Line > 0 {
		where = fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return fmt.Sprintf("%s %s %s %s", f.Tool, f.Rule, where, f.Message)
}

// ReadFindings reads findings written one JSON object per line, skipping blank lines.
func ReadFindings(r io.Reader) ([]Finding, error) {
	var out []Finding
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var f Finding
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			return nil, fmt.Errorf("findings line %d: %w", n, err)
		}
		out = append(out, f)
	}
	return out, sc.Err()
}

// WriteFindings writes findings one JSON object per line.
func WriteFindings(w io.Writer, fs []Finding) error {
	enc := json.NewEncoder(w)
	for _, f := range fs {
		if err := enc.Encode(f); err != nil {
			return err
		}
	}
	return nil
}

// sortFindings orders findings by file, line, tool and rule.
func sortFindings(fs []Finding) {
	slices.SortStableFunc(fs, func(a, b Finding) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		if c := strings.Compare(a.Tool, b.Tool); c != 0 {
			return c
		}
		return strings.Compare(a.Rule, b.Rule)
	})
}
