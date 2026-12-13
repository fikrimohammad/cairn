package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/jsonfile"
	"github.com/fikrimohammad/cairn/internal/schedule"
	"github.com/fikrimohammad/cairn/internal/status"
)

// syncEvery is the release-sync interval (changing it is an ask-first decision in release-sync.md); promotion runs
// weekly at promoteDay promoteHour:00 in the container's TZ (promotion.md).
const (
	syncEvery   = 10 * time.Minute
	promoteDay  = time.Monday
	promoteHour = 7
	scanDay     = time.Monday // before promote (pilot-ops.md)
	scanHour    = 6
	scanMinute  = 30
)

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
	jobs := []schedule.Job{{Name: "sync", Every: syncEvery, Run: func(ctx context.Context) (string, error) {
		res, err := s.Sync(ctx, "")
		if err != nil {
			return "", err
		}
		return res.String(), nil
	}}}
	sayf(stdout, "cairn %s: running sync every %s\n", version, syncEvery)
	switch p := os.Getenv("CAIRN_PROMOTE"); p {
	case "":
	case "weekly":
		_, err := env.pipeline(ctx, true, io.Discard) // the promotion settings and the bot, checked at start
		if err == nil {
			_, err = botApp()
		}
		if err != nil {
			sayf(stderr, "cairn run: CAIRN_PROMOTE=weekly: %v\n", err)
			return 2
		}
		jobs = append(jobs, schedule.Job{Name: "promote", Next: schedule.Weekly(promoteDay, promoteHour, 0),
			Run: func(ctx context.Context) (string, error) {
				pl, err := env.pipeline(ctx, false, io.Discard)
				if err != nil {
					return "", err
				}
				return pl.Run(ctx)
			}})
		sayf(stdout, "cairn: promoting every %s at %02d:00 (%s)\n", promoteDay, promoteHour, time.Local)
	default:
		sayf(stderr, "cairn run: CAIRN_PROMOTE is %q, want weekly or unset\n", p)
		return 2
	}
	switch s := os.Getenv("CAIRN_SCAN"); s {
	case "":
	case "weekly":
		jobs = append(jobs, schedule.Job{Name: "scan", Next: schedule.Weekly(scanDay, scanHour, scanMinute),
			Run: func(ctx context.Context) (string, error) {
				r, err := env.scan(ctx, nil)
				return r.Summary(), err
			}})
		sayf(stdout, "cairn: scanning every %s at %02d:%02d (%s)\n", scanDay, scanHour, scanMinute, time.Local)
	default:
		sayf(stderr, "cairn run: CAIRN_SCAN is %q, want weekly or unset\n", s)
		return 2
	}
	for i, j := range jobs { // every run is recorded for cairn status
		run := j.Run
		jobs[i].Run = func(ctx context.Context) (string, error) {
			line, err := run(ctx)
			rec := status.LastRun{Job: j.Name, At: time.Now(), Line: line}
			if err != nil {
				rec.Error = err.Error()
			}
			if werr := jsonfile.Write(filepath.Join(env.stateDir, "last-"+j.Name+".json"), rec); werr != nil && err == nil {
				err = fmt.Errorf("record the run: %w", werr)
			}
			return line, err
		}
	}
	schedule.Run(ctx, jobs, stdout)
	sayf(stdout, "cairn: stopped\n")
	return 0
}
