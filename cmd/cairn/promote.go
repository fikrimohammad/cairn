package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/promote"
)

// runPromote runs the promotion pipeline once, now. --dry-run prints the digest and both PRs and opens and records
// nothing; without it, the cairn bot opens the PRs, merges and tags the auto PR, and the run is recorded.
func runPromote(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "run every stage up to the PRs and print them; open no PR and record nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	env, err := readSyncEnv()
	if err != nil {
		sayf(stderr, "cairn promote: %v\n", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	pl, err := env.pipeline(ctx, *dryRun, stdout)
	if err != nil {
		sayf(stderr, "cairn promote: %v\n", err)
		return 2
	}
	line, err := pl.Run(ctx)
	sayf(stdout, "promote: %s\n", line)
	if err != nil {
		sayf(stderr, "cairn promote: %v\n", err)
		return 1
	}
	return 0
}

// pipeline builds a promotion run from the environment: CAIRN_TEAM, CAIRN_LLM_API_KEY and, unless dryRun, the cairn
// bot (CAIRN_BOT_APP_ID, CAIRN_BOT_KEY_FILE), whose installation token is taken now and lasts an hour.
func (e syncEnv) pipeline(ctx context.Context, dryRun bool, out io.Writer) (*promote.Pipeline, error) {
	team := os.Getenv("CAIRN_TEAM")
	if team == "" {
		return nil, errors.New("CAIRN_TEAM is not set")
	}
	llm, err := summarizerLLM()
	if err != nil {
		return nil, err
	}
	personal := os.Getenv("CAIRN_PERSONAL_BANK")
	if personal == "" {
		personal = "claude-code"
	}
	pl := &promote.Pipeline{
		Promoter: &promote.Promoter{Hindsight: hindsight.New(e.hindsightURL, e.hindsightKey, nil), Personal: personal,
			Team: team, Poll: 5 * time.Second, Timeout: 15 * time.Minute, Now: time.Now},
		Release:   e.syncer().LatestTree,
		LLM:       llm,
		StatePath: filepath.Join(e.stateDir, "promotion.json"),
		Out:       out,
		Poll:      15 * time.Second,
		Wait:      15 * time.Minute, // ponytail: three waits fit the token's hour; refresh the token if checks get slower
	}
	if dryRun {
		return pl, nil
	}
	app, err := botApp()
	if err != nil {
		return nil, err
	}
	tok, err := app.InstallationToken(ctx, e.repo)
	if err != nil {
		return nil, err
	}
	pl.Repo = app.Repo(e.repo, tok)
	return pl, nil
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
