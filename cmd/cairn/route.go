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
	if err := fs.Parse(args); err != nil {
		return 2
	}
	tree, err := knowledge.LoadTree(os.DirFS(*root))
	if err != nil {
		sayf(stderr, "cairn route: %v\n", err)
		return 2
	}
	ops, err := review.Route(tree, time.Now().UTC())
	if err != nil {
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
