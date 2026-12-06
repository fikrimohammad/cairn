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

	"github.com/fikrimohammad/cairn/internal/githubapp"
)

// runBot is `cairn bot check --repo owner/name`: prove the cairn bot App can act on repo. It reads the App ID from
// CAIRN_BOT_APP_ID and the private key from the file CAIRN_BOT_KEY_FILE, and prints the token's expiry, never the token.
func runBot(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		sayf(stderr, "usage: cairn bot check --repo owner/name\n")
		return 2
	}
	fs := flag.NewFlagSet("bot check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", os.Getenv("CAIRN_REPO"), "the repo the App is installed on (owner/name)")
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
	sayf(stdout, "PASS app %d is installed on %s; installation token valid until %s\n", app.ID, *repo, tok.ExpiresAt.UTC().Format("2006-01-02 15:04 MST"))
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
