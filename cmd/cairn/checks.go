package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/fikrimohammad/cairn/internal/checks"
)

// runChecks is `cairn checks plan|report` (rule-checks.md): which tools apply to a checkout, and the report of their
// findings on the lines a pull request changed.
func runChecks(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "plan" && args[0] != "report" && args[0] != "own" && args[0] != "parse") {
		sayf(stderr, "usage: cairn checks plan [--root dir] | own --base <ref> [--pr-body-file f] | report --base <ref> --findings <file> [...]\n")
		return 2
	}
	fs := flag.NewFlagSet("checks "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "the product repo checkout")
	base := fs.String("base", "", "report: the PR's base commit")
	full := fs.Bool("full", false, "report: keep findings on every line, not only changed ones")
	mode := fs.String("mode", checks.ModeReport, "report: report (never fails) or block")
	prBody := fs.String("pr-body-file", "", "own: a file holding the PR description")
	in := fs.String("in", "", "parse: the tool's output file")
	dir := fs.String("dir", ".", "parse: the module directory the tool ran in (golangci-lint, sdkcheck)")
	var files multiFlag
	fs.Var(&files, "findings", "report: a findings file (JSON lines); repeatable")
	flags, tool := args[1:], ""
	if args[0] == "parse" && len(args) > 1 { // `parse <tool> --in f`: the tool comes before the flags
		tool, flags = args[1], args[2:]
	}
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if args[0] == "own" {
		return runOwnChecks(*root, *base, *prBody, stdout, stderr)
	}
	if args[0] == "parse" {
		if tool == "" || fs.NArg() != 0 {
			sayf(stderr, "usage: cairn checks parse <golangci-lint|sdkcheck|gitleaks|commitlint|hadolint|squawk> --in <file> [--dir d]\n")
			return 2
		}
		return runParse(tool, *in, *dir, *root, stdout, stderr)
	}
	if args[0] == "plan" {
		p, err := checks.PlanFor(os.DirFS(*root))
		if err != nil {
			sayf(stderr, "cairn checks plan: %v\n", err)
			return 2
		}
		out, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			sayf(stderr, "cairn checks plan: %v\n", err)
			return 2
		}
		sayf(stdout, "%s\n", out)
		return 0
	}
	if *mode != checks.ModeReport && *mode != checks.ModeBlock {
		sayf(stderr, "cairn checks report: --mode is report or block\n")
		return 2
	}
	var all []checks.Finding
	for _, f := range files {
		r, err := os.Open(f)
		if err != nil {
			sayf(stderr, "cairn checks report: %v\n", err)
			return 2
		}
		fs, err := checks.ReadFindings(r)
		_ = r.Close()
		if err != nil {
			sayf(stderr, "cairn checks report: %s: %v\n", f, err)
			return 2
		}
		all = append(all, fs...)
	}
	changed := checks.Changed{}
	if !*full {
		if *base == "" {
			sayf(stderr, "cairn checks report: --base is required unless --full\n")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		out, err := exec.CommandContext(ctx, "git", "-C", *root, "diff", "-U0", "--no-color", "-M", *base+"...HEAD").Output()
		if err != nil {
			sayf(stderr, "cairn checks report: git diff: %v\n", err)
			return 2
		}
		if changed, err = checks.ParseDiff(string(out)); err != nil {
			sayf(stderr, "cairn checks report: %v\n", err)
			return 2
		}
	}
	rep := checks.Filter(all, changed, *full, *mode)
	for _, f := range rep.Kept {
		sayf(stdout, "%s\n", f)
	}
	summary := rep.Summary(*mode)
	sayf(stdout, "\n%s", summary)
	if p := os.Getenv("GITHUB_STEP_SUMMARY"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.WriteString(summary)
			_ = f.Close()
		}
	}
	if rep.Fail {
		return 1
	}
	return 0
}

// multiFlag collects a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }

func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

// runOwnChecks runs cairn's own checks and writes their findings as JSON lines.
func runOwnChecks(root, base, prBody string, stdout, stderr io.Writer) int {
	if base == "" {
		sayf(stderr, "cairn checks own: --base is required\n")
		return 2
	}
	fsys := os.DirFS(root)
	p, err := checks.PlanFor(fsys)
	if err != nil {
		sayf(stderr, "cairn checks own: %v\n", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	gitOut := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...).Output()
		return string(out), err
	}
	var all []checks.Finding
	found, err := checks.ContactInLogs(fsys, p.GoFiles)
	if err != nil {
		sayf(stderr, "cairn checks own: %v\n", err)
		return 2
	}
	all = append(all, found...)
	if found, err = checks.Bash32(fsys, p.Scripts); err != nil {
		sayf(stderr, "cairn checks own: %v\n", err)
		return 2
	}
	all = append(all, found...)
	ns, err := gitOut("diff", "--name-status", "-M", base+"...HEAD")
	if err != nil {
		sayf(stderr, "cairn checks own: git diff: %v\n", err)
		return 2
	}
	all = append(all, checks.MigrationsImmutable(ns)...)
	numstat, err := gitOut("diff", "--numstat", "-M", base+"...HEAD")
	if err != nil {
		sayf(stderr, "cairn checks own: git diff: %v\n", err)
		return 2
	}
	all = append(all, checks.PRSize(numstat)...)
	if prBody != "" {
		body, err := os.ReadFile(prBody)
		if err != nil {
			sayf(stderr, "cairn checks own: %v\n", err)
			return 2
		}
		all = append(all, checks.PRDescription(string(body))...)
	}
	if err := checks.WriteFindings(stdout, all); err != nil {
		sayf(stderr, "cairn checks own: %v\n", err)
		return 2
	}
	return 0
}

// runParse converts one tool's output into findings (JSON lines). Output it can't read becomes a TOOL finding.
func runParse(tool, in, dir, root string, stdout, stderr io.Writer) int {
	raw, err := os.ReadFile(in)
	if err != nil {
		found := []checks.Finding{checks.ToolFailed(tool, "no output file: "+err.Error())}
		if werr := checks.WriteFindings(stdout, found); werr != nil {
			sayf(stderr, "cairn checks parse: %v\n", werr)
			return 2
		}
		return 0
	}
	out := string(raw)
	var found []checks.Finding
	switch tool {
	case checks.Golangci:
		abs, absErr := filepath.Abs(root)
		if absErr != nil {
			sayf(stderr, "cairn checks parse: %v\n", absErr)
			return 2
		}
		found, err = checks.ParseGolangci(out, dir, abs)
	case checks.SDKCheck:
		found = checks.ParseSDKCheck(out, dir)
	case checks.Gitleaks:
		found, err = checks.ParseGitleaks(out)
	case checks.Commitlint:
		found, err = checks.ParseCommitlint(out)
	case checks.Hadolint:
		found, err = checks.ParseHadolint(out)
	case checks.Squawk:
		found, err = checks.ParseSquawk(out)
	default:
		sayf(stderr, "cairn checks parse: unknown tool %q\n", tool)
		return 2
	}
	if err != nil { // unreadable output means the tool failed: report that, never a silent pass
		found = []checks.Finding{checks.ToolFailed(tool, err.Error())}
	}
	if err := checks.WriteFindings(stdout, found); err != nil {
		sayf(stderr, "cairn checks parse: %v\n", err)
		return 2
	}
	return 0
}
