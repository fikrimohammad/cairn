// Package schedule runs cairn's named jobs on fixed intervals inside one process: each job runs at start, then once
// per interval, never overlapping itself; a failed run is logged and retried at the next slot.
package schedule

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

// Job is one scheduled task. Run returns the one line to log for a successful run.
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) (string, error)
}

// Run starts every job and blocks until ctx is cancelled and every job's current run has finished. A run in progress
// when ctx is cancelled is not interrupted: it gets a context without cancellation and completes.
func Run(ctx context.Context, jobs []Job, log io.Writer) {
	var mu sync.Mutex // one log line at a time
	logf := func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(log, format, a...)
	}
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() { loop(ctx, j, logf) })
	}
	wg.Wait()
}

func loop(ctx context.Context, j Job, logf func(string, ...any)) {
	t := time.NewTicker(j.Every)
	defer t.Stop()
	for {
		line, err := j.Run(context.WithoutCancel(ctx))
		if err != nil {
			logf("%s: failed: %v\n", j.Name, err)
		} else {
			logf("%s: %s\n", j.Name, line)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C: // a run longer than the interval drops the missed ticks, so runs never pile up
		}
	}
}
