package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/fikrimohammad/cairn/internal/jsonfile"
	replay "github.com/fikrimohammad/cairn/internal/report"
)

// runReport builds the pilot's measure 1 from a replay directory (scripts/replay.sh in the stack repo). First run:
// judge every diff against its repo's rules in the latest release and write corrections.md for the engineer to
// correct blind. With --unblind: read the corrected file and key.json and write report.md.
func runReport(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "replay" {
		sayf(stderr, "usage: cairn report replay --dir <replay dir> [--unblind]\n")
		return 2
	}
	fs := flag.NewFlagSet("report replay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "the replay directory: runs.json, key.json and one <label>.diff per run")
	unblind := fs.Bool("unblind", false, "after the engineer corrected corrections.md: unblind and write report.md")
	if err := fs.Parse(args[1:]); err != nil || *dir == "" {
		sayf(stderr, "usage: cairn report replay --dir <replay dir> [--unblind]\n")
		return 2
	}
	var runs map[string]replay.Run
	if err := readJSON(filepath.Join(*dir, "runs.json"), &runs); err != nil {
		sayf(stderr, "cairn report: %v\n", err)
		return 1
	}
	var err error
	if *unblind {
		err = unblindReplay(*dir, runs, stdout)
	} else {
		err = judgeReplay(*dir, runs, stdout)
	}
	if err != nil {
		sayf(stderr, "cairn report: %v\n", err)
		return 1
	}
	return 0
}

func judgeReplay(dir string, runs map[string]replay.Run, stdout io.Writer) error {
	corrections := filepath.Join(dir, "corrections.md")
	if _, err := os.Stat(corrections); err == nil {
		return errors.New(corrections + " exists: it may hold the engineer's corrections; move it away to judge again")
	}
	env, err := readSyncEnv()
	if err != nil {
		return err
	}
	llm, err := summarizerLLM()
	if err != nil {
		return err
	}
	llm.Headers["x-opencode-session"] = "cairn-report"
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	tree, tag, err := env.syncer().LatestTree(ctx)
	if err != nil {
		return err
	}
	judged := map[string][]replay.Violation{}
	tiers := map[string]string{}
	for _, label := range slices.Sorted(maps.Keys(runs)) {
		rules, err := replay.Rules(tree, runs[label].Repo)
		if err != nil {
			return err
		}
		for _, r := range rules {
			tiers[r.ID] = r.Tier
		}
		diff, err := os.ReadFile(filepath.Join(dir, label+".diff"))
		if err != nil {
			return err
		}
		if judged[label], err = replay.Judge(ctx, llm, rules, string(diff)); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		sayf(stdout, "%s (%s): %d violations\n", label, runs[label].Task, len(judged[label]))
	}
	if err := jsonfile.Write(filepath.Join(dir, "judgments.json"), map[string]any{"release": tag, "judged": judged, "tiers": tiers}); err != nil {
		return err
	}
	sayf(stdout, "judged against %s; correct %s blind, then run with --unblind\n", tag, corrections)
	return os.WriteFile(corrections, []byte(replay.Corrections(runs, judged)), 0o644)
}

func unblindReplay(dir string, runs map[string]replay.Run, stdout io.Writer) error {
	var key map[string]string
	var j struct {
		Release string            `json:"release"`
		Tiers   map[string]string `json:"tiers"`
	}
	if err := readJSON(filepath.Join(dir, "key.json"), &key); err != nil {
		return err
	}
	if err := readJSON(filepath.Join(dir, "judgments.json"), &j); err != nil {
		return err
	}
	text, err := os.ReadFile(filepath.Join(dir, "corrections.md"))
	if err != nil {
		return err
	}
	table, totals := replay.Table(runs, key, replay.ParseCorrections(string(text)), j.Tiers)
	off, on := totals["off"], totals["on"]
	verdict := func(ok bool) string {
		if ok {
			return "met"
		}
		return "not met"
	}
	fewer := off.Violations > 0 && float64(on.Violations) <= 0.2*float64(off.Violations)
	var b strings.Builder
	fmt.Fprintf(&b, "# Replay report\n\nRules: release %s. Runs: %d without cairn, %d with. Violations after the "+
		"engineer's blind corrections.\n\n%s\n## Against the targets\n\n", j.Release, off.Runs, on.Runs, table)
	fmt.Fprintf(&b, "- Zero mandatory violations with cairn: %s (%d).\n", verdict(on.Mandatory == 0), on.Mandatory)
	fmt.Fprintf(&b, "- At least 80%% fewer violations with cairn: %s (%d → %d).\n", verdict(fewer), off.Violations, on.Violations)
	b.WriteString("\nLimits: one run per task and arm; AGENTS.md and CLAUDE.md apply to both arms; Hindsight hooks " +
		"were off in both arms.\n")
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(b.String()), 0o644); err != nil {
		return err
	}
	sayf(stdout, "%s", b.String())
	return nil
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}
