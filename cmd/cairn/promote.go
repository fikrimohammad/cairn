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

// runPromote runs the promotion pipeline. Publishing doesn't exist yet, so only --dry-run runs: it exports, builds
// the digest, summarizes, gates and prints both PRs it would open; it opens nothing and records nothing.
func runPromote(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "run every stage up to the PRs and print them; open no PR and record nothing")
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
	var llm *promote.OpenAI
	if err == nil {
		llm, err = summarizerLLM()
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

	items, err := promote.Summarize(ctx, llm, team, digest, tree.Docs)
	if err != nil {
		sayf(stderr, "cairn promote: summarize: %v\n", err)
		return 1
	}
	plan := promote.Build(tree, items, time.Now())
	if plan.Empty() {
		sayf(stdout, "\nnothing to propose (%d items not proposed): no PR\n\n%s", len(plan.Skipped), plan.ExpertBody())
		return 0
	}
	day := time.Now().Format("2006-01-02")
	for _, pr := range []struct {
		name, branch, body string
		files              []promote.Proposal
	}{{"Auto PR", "promotion/" + day + "-auto", plan.AutoBody(), plan.Auto},
		{"Expert PR", "promotion/" + day, plan.ExpertBody(), plan.Expert}} {
		if len(pr.files) == 0 {
			continue
		}
		sayf(stdout, "\n# %s (would open %s)\n\n%s", pr.name, pr.branch, pr.body)
		for _, f := range pr.files {
			sayf(stdout, "\n===== %s\n%s", f.Path, f.Content)
		}
	}
	return 0
}

// summarizerLLM is OpenCode Go unless CAIRN_LLM_BASE_URL or CAIRN_LLM_MODEL say otherwise (changing the model is
// an ask-first decision in promotion.md).
func summarizerLLM() (*promote.OpenAI, error) {
	key := os.Getenv("CAIRN_LLM_API_KEY")
	if key == "" {
		return nil, errors.New("CAIRN_LLM_API_KEY is not set")
	}
	llm := &promote.OpenAI{BaseURL: os.Getenv("CAIRN_LLM_BASE_URL"), Key: key, Model: os.Getenv("CAIRN_LLM_MODEL"),
		Headers: map[string]string{"x-opencode-session": "cairn-promote", "User-Agent": "cairn/" + version}}
	if llm.BaseURL == "" {
		llm.BaseURL = "https://opencode.ai/inference/go/openai/v1"
	}
	if llm.Model == "" {
		llm.Model = "claude-haiku-5-5"
	}
	return llm, nil
}

func list(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}
