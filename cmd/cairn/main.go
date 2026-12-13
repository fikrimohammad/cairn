// Command cairn validates, bundles and syncs the cairn knowledge repo, and runs its scheduled jobs.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/validate"
)

// version is set at build time: go build -ldflags "-X main.version=<tag or commit>".
var version = "dev"

const usage = `usage: cairn <command> [flags]

commands:
  validate  check the knowledge tree (V1–V15); exit 1 on any finding
  bundle    validate, then build bundle-<tag>.tar.gz and its .sha256
  sync      apply the latest release (or --tag) to Hindsight; --verify-only checks without changing anything
  run       run the scheduled jobs (sync every 10 minutes) until SIGTERM
  route     move decided proposals where their decision puts them; --dry-run prints only
  command   apply the slash commands in a PR comment (--author, --body-file) and print the replies
  bot       bot check|token|comment|tag --repo owner/name: act as the cairn bot App
  promote   run the weekly promotion now; --dry-run prints the PRs it would open and opens nothing
  report    replay --dir D [--unblind]: judge an A/B replay's diffs against the rules; then unblind the corrected file
  rules     --repo owner/name [--part N]: the rules that apply to a repo, for an agent's session start
  scan      [--bank B]...: scan the banks for secrets and contact details; reports labels and ids, never values;
            --reviewed marks the last scan's hits as reviewed by the engineer
  status    one screen: release, sync, promotion, proposals PRs, scan, Hindsight; "!" needs the engineer
  version   print the version
  help      print this help
`

// commands maps each subcommand to its handler; later tasks add scan, status and report.
var commands = map[string]func(args []string, stdout, stderr io.Writer) int{
	"validate": runValidate,
	"bundle":   runBundle,
	"sync":     runSync,
	"run":      runScheduled,
	"route":    runRoute,
	"bot":      runBot,
	"command":  runCommand,
	"promote":  runPromote,
	"report":   runReport,
	"rules":    runRules,
	"scan":     runScan,
	"status":   runStatus,
	"version": func(_ []string, stdout, _ io.Writer) int {
		sayf(stdout, "%s\n", version)
		return 0
	},
	"help": func(_ []string, stdout, _ io.Writer) int {
		sayf(stdout, "%s", usage)
		return 0
	},
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repo root")
	requireDecided := fs.Bool("require-decided", false, "also fail on pending proposals (V12; for PRs labelled proposals)")
	autoBase := fs.String("auto-base", "", "the PR's base checkout: add V15 for a PR labelled auto")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	opts := validate.Options{RequireDecided: *requireDecided}
	if *autoBase != "" {
		base, err := knowledge.LoadTree(os.DirFS(*autoBase))
		if err != nil {
			sayf(stderr, "cairn validate: --auto-base: %v\n", err)
			return 2
		}
		opts.AutoBase = base
	}
	tree, err := knowledge.LoadTree(os.DirFS(*root))
	if err != nil {
		sayf(stderr, "cairn validate: %v\n", err)
		return 2
	}
	findings := validate.RunWith(tree, opts)
	for _, f := range findings {
		sayf(stdout, "%s\n", f)
	}
	if len(findings) > 0 {
		sayf(stdout, "\n%d finding(s)\n", len(findings))
		return 1
	}
	rules := 0
	for _, d := range tree.Docs {
		rules += len(d.Rules)
	}
	sayf(stdout, "ok: %d documents, %d rules\n", len(tree.Docs), rules)
	return 0
}

func runBundle(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bundle", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repo root")
	tag := fs.String("tag", "", "release tag, e.g. v2026.12.04")
	out := fs.String("out", "dist", "output directory")
	commit := fs.String("commit", os.Getenv("GITHUB_SHA"), "commit the release is built from")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	tree, err := knowledge.LoadTree(os.DirFS(*root))
	if err != nil {
		sayf(stderr, "cairn bundle: %v\n", err)
		return 2
	}
	if findings := validate.Run(tree); len(findings) > 0 {
		for _, f := range findings {
			sayf(stdout, "%s\n", f)
		}
		sayf(stderr, "cairn bundle: %d validation finding(s); no bundle built\n", len(findings))
		return 1
	}
	data, m, err := tree.Bundle(*tag, *commit)
	if err != nil {
		sayf(stderr, "cairn bundle: %v\n", err)
		return 2
	}
	name := "bundle-" + *tag + ".tar.gz"
	sum := sha256.Sum256(data)
	if err := os.MkdirAll(*out, 0o755); err != nil {
		sayf(stderr, "cairn bundle: %v\n", err)
		return 2
	}
	if err := os.WriteFile(filepath.Join(*out, name), data, 0o644); err != nil {
		sayf(stderr, "cairn bundle: %v\n", err)
		return 2
	}
	// sha256sum format, so `sha256sum -c` verifies the download.
	line := hex.EncodeToString(sum[:]) + "  " + name + "\n"
	if err := os.WriteFile(filepath.Join(*out, name+".sha256"), []byte(line), 0o644); err != nil {
		sayf(stderr, "cairn bundle: %v\n", err)
		return 2
	}
	docs := 0
	for _, ids := range m.Banks {
		docs += len(ids)
	}
	sayf(stdout, "%s: %d banks, %d documents, %d chains\n", name, len(m.Banks), docs, len(m.Chains))
	return 0
}

// sayf writes CLI output. A command cannot do anything useful when writing to its own stdout or stderr fails, so the
// error is deliberately dropped here, in one place.
func sayf(w io.Writer, format string, a ...any) {
	_, _ = fmt.Fprintf(w, format, a...)
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		sayf(stderr, "%s", usage)
		return 2
	}
	cmd, ok := commands[args[0]]
	if !ok {
		sayf(stderr, "cairn: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	return cmd(args[1:], stdout, stderr)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
