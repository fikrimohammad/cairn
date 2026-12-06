package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/review"
)

// runRoute moves every decided proposal to where its decision puts it (review-tooling.md); --dry-run prints only.
func runRoute(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("route", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repo root")
	dry := fs.Bool("dry-run", false, "print the file operations; change nothing")
	returnDeferred := fs.Bool("return-deferred", false, "instead, bring deferred proposals whose revisit date has come back to proposals/")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	tree, err := knowledge.LoadTree(os.DirFS(*root))
	if err != nil {
		sayf(stderr, "cairn route: %v\n", err)
		return 2
	}
	var ops []review.Op
	if *returnDeferred {
		ops = review.ReturnDeferred(tree, time.Now().UTC())
	} else if ops, err = review.Route(tree, time.Now().UTC()); err != nil {
		sayf(stderr, "cairn route: %v\n", err)
		return 1
	}
	for _, op := range ops {
		switch op.Kind {
		case "move":
			sayf(stdout, "move   %s → %s\n", op.From, op.To)
		case "delete":
			sayf(stdout, "delete %s\n", op.From)
		default:
			sayf(stdout, "write  %s\n", op.To)
		}
		if *dry {
			continue
		}
		if err := applyOp(*root, op); err != nil {
			sayf(stderr, "cairn route: %v\n", err)
			return 2
		}
	}
	if len(ops) == 0 {
		sayf(stdout, "nothing to route\n")
	}
	return 0
}

func applyOp(root string, op review.Op) error {
	if op.Kind == "write" || op.Kind == "move" {
		to := filepath.Join(root, filepath.FromSlash(op.To))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(to, []byte(op.Content), 0o644); err != nil {
			return err
		}
	}
	if op.Kind == "move" || op.Kind == "delete" {
		return os.Remove(filepath.Join(root, filepath.FromSlash(op.From)))
	}
	return nil
}

// runCommand applies the slash commands in a PR comment (review-tooling.md) and writes the bot's reply to stdout.
func runCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("command", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repo root")
	author := fs.String("author", "", "the comment author's GitHub login")
	bodyFile := fs.String("body-file", "", "a file holding the comment body")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	body, err := os.ReadFile(*bodyFile)
	if err != nil || *author == "" {
		sayf(stderr, "cairn command: --author and a readable --body-file are required\n")
		return 2
	}
	tree, err := knowledge.LoadTree(os.DirFS(*root))
	if err != nil {
		sayf(stderr, "cairn command: %v\n", err)
		return 2
	}
	owners, _ := os.ReadFile(filepath.Join(*root, "CODEOWNERS"))
	res := review.Commands(tree, *author, review.Owners(string(owners)), string(body), time.Now().UTC())
	for _, op := range res.Ops {
		if err := applyOp(*root, op); err != nil {
			sayf(stderr, "cairn command: %v\n", err)
			return 2
		}
	}
	for _, r := range res.Replies {
		sayf(stdout, "- %s\n", r)
	}
	return 0
}
