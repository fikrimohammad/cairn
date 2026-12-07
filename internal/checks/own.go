package checks

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/fikrimohammad/cairn/internal/secretscan"
)

// The rules cairn's own checks enforce (no maintained tool covers them).
const (
	RuleContactInLogs = "SEC2"
	RuleMigrations    = "PG19"
	RulePRSize        = "CH2"
	RuleDescription   = "CH10"
	RuleBash32        = "SH2"

	maxChangedLines = 400
)

// logCall matches the function names of logging and error construction: log.Printf, logger.Info, slog.ErrorContext,
// fmt.Errorf, errors.New (the last two only qualified, see isLogCall).
var logCall = regexp.MustCompile(`^(Print|Fatal|Panic|Info|Warn|Error|Debug|Trace|Log)\w*$`)

// ContactInLogs is SEC2: an email address or phone number in a string literal passed to a log or error call in Go.
func ContactInLogs(fsys fs.FS, goFiles []string) ([]Finding, error) {
	var out []Finding
	for _, name := range goFiles {
		src, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			continue // not our job to report syntax errors; the compiler does
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isLogCall(call) {
				return true
			}
			for _, arg := range call.Args {
				lit, ok := arg.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				text, err := strconv.Unquote(lit.Value)
				if err != nil {
					continue
				}
				for _, h := range secretscan.Scan(text) {
					if strings.HasPrefix(h.Label, "email") || strings.HasPrefix(h.Label, "phone") {
						out = append(out, Finding{Tool: Own, Rule: RuleContactInLogs, File: name, Line: fset.Position(lit.Pos()).Line,
							Message: fmt.Sprintf("a log or error message contains %s: log the user id instead", strings.ReplaceAll(h.Label, "_", " "))})
					}
				}
			}
			return true
		})
	}
	return out, nil
}

func isLogCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if pkg, ok := sel.X.(*ast.Ident); ok {
		if (pkg.Name == "fmt" && sel.Sel.Name == "Errorf") || (pkg.Name == "errors" && sel.Sel.Name == "New") {
			return true
		}
	}
	return logCall.MatchString(sel.Sel.Name)
}

// MigrationsImmutable is PG19: a PR may add migrations but not modify, delete or rename one. nameStatus is
// `git diff --name-status -M base...head`.
func MigrationsImmutable(nameStatus string) []Finding {
	var out []Finding
	for line := range strings.SplitSeq(nameStatus, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 || fields[0] == "" {
			continue
		}
		status, file := fields[0][:1], fields[1]
		if status == "A" || !isMigration(file) {
			continue
		}
		verb := map[string]string{"M": "modifies", "D": "deletes", "R": "renames", "C": "copies"}[status]
		if verb == "" {
			verb = "changes"
		}
		out = append(out, Finding{Tool: Own, Rule: RuleMigrations, File: file,
			Message: "this PR " + verb + " a migration that may already have run: add a new migration instead"})
	}
	return out
}

func isMigration(file string) bool {
	return strings.HasSuffix(file, ".sql") && path.Base(path.Dir(file)) == "migrations"
}

// generated files are left out of a PR's size.
var generated = regexp.MustCompile(`(^|/)(go\.sum|package-lock\.json|pnpm-lock\.yaml|yarn\.lock)$|_gen\.go$|\.pb\.go$|(^|/)(kitex_gen|gen|generated)/`)

// PRSize is CH2: a PR changes more than about 400 lines, generated files and lockfiles aside. numstat is
// `git diff --numstat base...head`.
func PRSize(numstat string) []Finding {
	total := 0
	for line := range strings.SplitSeq(numstat, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || generated.MatchString(fields[len(fields)-1]) {
			continue
		}
		add, _ := strconv.Atoi(fields[0]) // "-" for binary files counts as 0
		del, _ := strconv.Atoi(fields[1])
		total += add + del
	}
	if total <= maxChangedLines {
		return nil
	}
	return []Finding{{Tool: Own, Rule: RulePRSize, File: "PR",
		Message: fmt.Sprintf("%d changed lines (aim under %d, generated files aside): split it into a stack of PRs", total, maxChangedLines)}}
}

var headings = []string{"## What", "## Why", "## How it was verified", "## Risk and rollback"}

// PRDescription is CH10: the PR description has the four headings.
func PRDescription(body string) []Finding {
	var out []Finding
	for _, h := range headings {
		if !strings.Contains(body, h) {
			out = append(out, Finding{Tool: Own, Rule: RuleDescription, File: "PR description",
				Message: fmt.Sprintf("missing the %q section", strings.TrimPrefix(h, "## "))})
		}
	}
	return out
}

// bash4 lists bash features macOS's bash 3.2 lacks.
var bash4 = []struct {
	re   *regexp.Regexp
	what string
}{
	{regexp.MustCompile(`\bdeclare\s+-[a-zA-Z]*A`), "associative arrays (declare -A)"},
	{regexp.MustCompile(`\b(mapfile|readarray)\b`), "mapfile/readarray"},
	{regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*(,,|\^\^|,|\^)\}`), "case modification (${var,,})"},
	{regexp.MustCompile(`\|&`), "|& (pipe stderr)"},
	{regexp.MustCompile(`\bcoproc\b`), "coproc"},
}

// Bash32 is SH2: scripts use no bash 4 features.
func Bash32(fsys fs.FS, scripts []string) ([]Finding, error) {
	var out []Finding
	for _, name := range scripts {
		src, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(strings.NewReader(string(src)))
		for n := 1; sc.Scan(); n++ {
			line := sc.Text()
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			for _, b := range bash4 {
				if b.re.MatchString(line) {
					out = append(out, Finding{Tool: Own, Rule: RuleBash32, File: name, Line: n,
						Message: b.what + " needs bash 4; scripts must run on macOS's bash 3.2"})
				}
			}
		}
	}
	return out, nil
}
