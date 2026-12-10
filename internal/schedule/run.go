// Package schedule runs cairn's named jobs inside one process: an interval job runs at start, then once per
// interval; a slot job (Next set) runs at each slot. A job never overlaps itself; a failed run is logged and retried
// at the next slot.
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
	Every time.Duration                 // an interval job
	Next  func(now time.Time) time.Time // a slot job: the first slot after now (Every is ignored)
	Run   func(ctx context.Context) (string, error)
}

// Weekly returns slots at day, hh:mm in now's location: the container's TZ.
func Weekly(day time.Weekday, hh, mm int) func(time.Time) time.Time {
	return func(now time.Time) time.Time {
		t := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
		t = t.AddDate(0, 0, (int(day)-int(t.Weekday())+7)%7)
		if !t.After(now) {
			t = t.AddDate(0, 0, 7)
		}
		return t
	}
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
	if j.Next != nil {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(j.Next(time.Now()))):
			}
			run(ctx, j, logf)
		}
	}
	t := time.NewTicker(j.Every)
	defer t.Stop()
	for {
		run(ctx, j, logf)
		select {
		case <-ctx.Done():
			return
		case <-t.C: // a run longer than the interval drops the missed ticks, so runs never pile up
		}
	}
}

func run(ctx context.Context, j Job, logf func(string, ...any)) {
	line, err := j.Run(context.WithoutCancel(ctx))
	if err != nil {
		logf("%s: failed: %v\n", j.Name, err)
		return
	}
	logf("%s: %s\n", j.Name, line)
}
