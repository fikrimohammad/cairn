package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/githubapp"
)

// runBot acts as the cairn bot App on repo: `check` proves it is installed (printing only the token's expiry),
// `token` prints an installation token for a workflow to capture and mask, `comment` comments on a PR, `tag` tags a
// commit with the next free release tag for today (vYYYY.MM.DD[.N]), which releases it. It reads the App ID from
// CAIRN_BOT_APP_ID and the private key from the file CAIRN_BOT_KEY_FILE.
func runBot(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || (args[0] != "check" && args[0] != "token" && args[0] != "comment" && args[0] != "tag") {
		sayf(stderr, "usage: cairn bot check|token|comment|tag --repo owner/name [--pr N --body-file F] [--sha S]\n")
		return 2
	}
	fs := flag.NewFlagSet("bot "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", os.Getenv("CAIRN_REPO"), "the repo the App is installed on (owner/name)")
	pr := fs.Int("pr", 0, "comment: the pull request number")
	bodyFile := fs.String("body-file", "", "comment: a file holding the comment body")
	sha := fs.String("sha", "", "tag: the commit to tag")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	app, err := botApp()
	if err != nil {
		sayf(stderr, "cairn bot: %v\n", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	tok, err := app.InstallationToken(ctx, *repo)
	if err != nil {
		sayf(stdout, "FAIL app %d on %s: %v\n", app.ID, *repo, err)
		return 1
	}
	switch args[0] {
	case "token": // for a workflow: captured into a masked variable, never echoed
		sayf(stdout, "%s\n", tok.Value)
	case "comment":
		body, err := os.ReadFile(*bodyFile)
		if err != nil || *pr == 0 {
			sayf(stderr, "cairn bot comment: --pr and a readable --body-file are required\n")
			return 2
		}
		if err := app.Repo(*repo, tok).Comment(ctx, *pr, string(body)); err != nil {
			sayf(stderr, "cairn bot comment: %v\n", err)
			return 1
		}
	case "tag":
		if *sha == "" {
			sayf(stderr, "cairn bot tag: --sha is required\n")
			return 2
		}
		r := app.Repo(*repo, tok)
		tag, err := r.NextTag(ctx, time.Now())
		if err == nil {
			err = r.CreateTag(ctx, tag, *sha)
		}
		if err != nil {
			sayf(stderr, "cairn bot tag: %v\n", err)
			return 1
		}
		sayf(stdout, "tagged %s as %s\n", *sha, tag)
	default:
		sayf(stdout, "PASS app %d is installed on %s; installation token valid until %s\n", app.ID, *repo, tok.ExpiresAt.UTC().Format("2006-01-02 15:04 MST"))
	}
	return 0
}

func botApp() (*githubapp.App, error) {
	id, err := strconv.ParseInt(os.Getenv("CAIRN_BOT_APP_ID"), 10, 64)
	if err != nil {
		return nil, errors.New("CAIRN_BOT_APP_ID is not set to the App ID")
	}
	path := os.Getenv("CAIRN_BOT_KEY_FILE")
	if path == "" {
		return nil, errors.New("CAIRN_BOT_KEY_FILE is not set to the App's private key file")
	}
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := githubapp.ParseKey(pemBytes)
	if err != nil {
		return nil, err
	}
	return githubapp.New(id, key, os.Getenv("CAIRN_GITHUB_API"), nil), nil
}
