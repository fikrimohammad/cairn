package main

import (
	"context"
	"io"
	"os/signal"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/schedule"
)

// syncEvery is the release-sync interval (changing it is an ask-first decision in release-sync.md).
const syncEvery = 10 * time.Minute

// runScheduled runs every scheduled job until SIGTERM or SIGINT, then lets the current runs finish and exits 0.
func runScheduled(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		sayf(stderr, "cairn run: takes no arguments\n")
		return 2
	}
	env, err := readSyncEnv()
	if err != nil {
		sayf(stderr, "cairn run: %v\n", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	s := env.syncer()
	sayf(stdout, "cairn %s: running sync every %s\n", version, syncEvery)
	schedule.Run(ctx, []schedule.Job{{Name: "sync", Every: syncEvery, Run: func(ctx context.Context) (string, error) {
		res, err := s.Sync(ctx, "")
		if err != nil {
			return "", err
		}
		return res.String(), nil
	}}}, stdout)
	sayf(stdout, "cairn: stopped\n")
	return 0
}
