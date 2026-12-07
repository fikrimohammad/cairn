package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/promote"
)

// runPromote runs the promotion pipeline. Only the export stage exists so far, so only --dry-run runs: it builds
// the team inbox's digest and prints it, and records nothing.
func runPromote(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "export and digest, print the result; open no PR and record nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !*dryRun {
		sayf(stderr, "cairn promote: only --dry-run is available until the publish stage exists\n")
		return 2
	}
	env, err := readSyncEnv()
	team := os.Getenv("CAIRN_TEAM")
	if err == nil && team == "" {
		err = errors.New("CAIRN_TEAM is not set")
	}
	if err != nil {
		sayf(stderr, "cairn promote: %v\n", err)
		return 2
	}
	personal := os.Getenv("CAIRN_PERSONAL_BANK")
	if personal == "" {
		personal = "claude-code"
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	tree, tag, err := env.syncer().LatestTree(ctx)
	if err != nil {
		sayf(stderr, "cairn promote: release: %v\n", err)
		return 1
	}
	p := &promote.Promoter{Hindsight: hindsight.New(env.hindsightURL, env.hindsightKey, nil), Personal: personal, Team: team,
		Poll: 5 * time.Second, Timeout: 15 * time.Minute, Now: time.Now}
	exp, err := p.Export(ctx, promote.Projects(tree), nil)
	if err != nil {
		sayf(stderr, "cairn promote: export: %v\n", err)
		return 1
	}
	sayf(stdout, "release %s; exported %s; empty %s\n", tag, list(slices.Sorted(maps.Keys(exp.Text))), list(exp.Empty))
	for _, id := range slices.Sorted(maps.Keys(exp.Dropped)) {
		sayf(stdout, "dropped %s: secret scan found %s\n", id, strings.Join(exp.Dropped[id], ", "))
	}
	if len(exp.Text) == 0 {
		sayf(stdout, "nothing new: no digest, no PR\n")
		return 0
	}
	digest, err := p.Digest(ctx, exp.Text)
	if err != nil {
		sayf(stderr, "cairn promote: digest: %v\n", err)
		return 1
	}
	sayf(stdout, "\n# %s: proposed-conventions\n\n%s\n", p.Inbox(), digest)
	return 0
}

func list(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}
