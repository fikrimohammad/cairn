package main

import (
	"context"
	"flag"
	"io"
	"os/signal"
	"strings"
	"syscall"

	"github.com/fikrimohammad/cairn/internal/rules"
)

// runRules prints the rules of the latest release that apply to one repo, for an agent's session start. A session
// hook's output is capped, so the rules come in parts: --part N prints part N, or nothing past the last; no --part
// prints them all. A repo no project lists prints nothing.
func runRules(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("rules", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "the repo, as owner/name")
	part := fs.Int("part", 0, "print only this part (1-based)")
	if err := fs.Parse(args); err != nil || *repo == "" || *part < 0 {
		sayf(stderr, "usage: cairn rules --repo owner/name [--part N]\n")
		return 2
	}
	env, err := readSyncEnv()
	if err != nil {
		sayf(stderr, "cairn rules: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	tree, tag, err := env.syncer().LatestTree(ctx)
	if err != nil {
		sayf(stderr, "cairn rules: %v\n", err)
		return 1
	}
	parts, _ := rules.Parts(tree, *repo, tag, rules.Limit)
	switch {
	case *part == 0:
		sayf(stdout, "%s", strings.Join(parts, "\n"))
	case *part <= len(parts):
		sayf(stdout, "%s", parts[*part-1])
	}
	return 0
}
