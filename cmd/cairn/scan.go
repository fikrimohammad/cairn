package main

import (
	"context"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/jsonfile"
	"github.com/fikrimohammad/cairn/internal/scan"
)

// runScan runs the leak scan now: the V9 patterns over every fact and stored document of the named banks (by default
// the personal bank and every org- bank). It prints hits by label and id, never a value, writes the report to
// scan.json in the state directory, and changes nothing in Hindsight.
func runScan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var banks []string
	fs.Func("bank", "a bank to scan (repeatable; default: the personal bank and every org- bank)", func(b string) error {
		banks = append(banks, b)
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return 2
	}
	env, err := readSyncEnv()
	if err != nil {
		sayf(stderr, "cairn scan: %v\n", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	r, err := env.scan(ctx, banks)
	if err != nil {
		sayf(stderr, "cairn scan: %v\n", err)
		return 1
	}
	sayf(stdout, "%s", r)
	return 0
}

// scan scans banks (none: the default set) and records the report.
func (e syncEnv) scan(ctx context.Context, banks []string) (scan.Report, error) {
	c := hindsight.New(e.hindsightURL, e.hindsightKey, nil)
	if len(banks) == 0 {
		var err error
		if banks, err = scan.Banks(ctx, c, personalBank()); err != nil {
			return scan.Report{}, err
		}
	}
	r, err := scan.Run(ctx, c, banks, time.Now())
	if err != nil {
		return r, err
	}
	return r, jsonfile.Write(filepath.Join(e.stateDir, "scan.json"), r)
}

func personalBank() string {
	if b := os.Getenv("CAIRN_PERSONAL_BANK"); b != "" {
		return b
	}
	return "claude-code"
}
