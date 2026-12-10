package schedule

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// safeBuffer is a log that tests can read while Run writes.
type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRunsAtStartAndOnEveryInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{}, 10)
	var log safeBuffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, []Job{{Name: "sync", Every: 5 * time.Millisecond, Run: func(context.Context) (string, error) {
			ran <- struct{}{}
			return "up to date", nil
		}}}, &log)
	}()
	for range 3 {
		<-ran
	}
	cancel()
	<-done
	if got := strings.Count(log.String(), "sync: up to date\n"); got < 3 {
		t.Errorf("log has %d success lines, want at least 3:\n%s", got, log.String())
	}
}

func TestAFailedRunDoesNotStopTheLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var n atomic.Int32
	recovered := make(chan struct{})
	var log safeBuffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, []Job{{Name: "sync", Every: time.Millisecond, Run: func(context.Context) (string, error) {
			switch n.Add(1) {
			case 1, 2:
				return "", errors.New("resolve: github auth")
			case 3:
				close(recovered)
			}
			return "applied", nil
		}}}, &log)
	}()
	<-recovered
	cancel()
	<-done
	out := log.String()
	if !strings.Contains(out, "sync: failed: resolve: github auth\n") || !strings.Contains(out, "sync: applied\n") {
		t.Errorf("log = %q, want two failures followed by a success", out)
	}
}

func TestNeverOverlapsAndFinishesTheCurrentRun(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var active, maxActive, runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	var cancelledInside atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, []Job{{Name: "slow", Every: time.Millisecond, Run: func(jobCtx context.Context) (string, error) {
			a := active.Add(1)
			defer active.Add(-1)
			if a > maxActive.Load() {
				maxActive.Store(a)
			}
			if runs.Add(1) == 1 {
				close(started)
				<-release // many intervals pass while this run is still going
				cancelledInside.Store(jobCtx.Err() != nil)
			}
			return "ok", nil
		}}}, &safeBuffer{})
	}()
	<-started
	cancel() // SIGTERM while the first run is in progress
	select {
	case <-done:
		t.Fatal("Run returned before the current run finished")
	default:
	}
	close(release)
	<-done
	if maxActive.Load() != 1 {
		t.Errorf("a job overlapped itself: %d runs at once", maxActive.Load())
	}
	if cancelledInside.Load() {
		t.Error("the run in progress saw its context cancelled; it should complete")
	}
	if runs.Load() != 1 {
		t.Errorf("runs = %d, want 1: no new run after cancellation", runs.Load())
	}
}

func TestWeekly(t *testing.T) {
	jkt := time.FixedZone("WIB", 7*3600)
	monday7 := Weekly(time.Monday, 7, 0)
	for _, tt := range []struct{ now, want time.Time }{
		{time.Date(2026, 12, 11, 15, 0, 0, 0, jkt), time.Date(2026, 12, 14, 7, 0, 0, 0, jkt)}, // Friday → next Monday
		{time.Date(2026, 12, 14, 6, 59, 0, 0, jkt), time.Date(2026, 12, 14, 7, 0, 0, 0, jkt)}, // Monday, before the slot
		{time.Date(2026, 12, 14, 7, 0, 0, 0, jkt), time.Date(2026, 12, 21, 7, 0, 0, 0, jkt)},  // at the slot → next week
		{time.Date(2026, 12, 13, 23, 0, 0, 0, jkt), time.Date(2026, 12, 14, 7, 0, 0, 0, jkt)}, // Sunday night
	} {
		if got := monday7(tt.now); !got.Equal(tt.want) {
			t.Errorf("Weekly(Monday 07:00)(%s) = %s, want %s", tt.now, got, tt.want)
		}
	}
}

func TestSlotJobRunsOnlyAtItsSlots(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var runs atomic.Int32
	var log safeBuffer
	slot := 30 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, []Job{{Name: "promote", Next: func(now time.Time) time.Time { return now.Add(slot) },
			Run: func(context.Context) (string, error) { runs.Add(1); return "ok", nil }}}, &log)
	}()
	time.Sleep(slot / 2)
	if n := runs.Load(); n != 0 {
		t.Errorf("a slot job ran %d times before its first slot", n)
	}
	time.Sleep(2 * slot)
	cancel()
	<-done
	if n := runs.Load(); n < 1 || !strings.Contains(log.String(), "promote: ok") {
		t.Errorf("runs = %d, log %q; want it to run at its slot", n, log.String())
	}
}
