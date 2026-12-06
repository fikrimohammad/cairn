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
