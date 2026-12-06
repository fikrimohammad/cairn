// Package releasesync applies a cairn release to Hindsight: lock, resolve, skip when up to date, download, check,
// apply, verify, record. It only ever touches banks whose id starts with "org-".
package releasesync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fikrimohammad/cairn/internal/github"
	"github.com/fikrimohammad/cairn/internal/hindsight"
)

// Prefix is the only bank-id prefix cairn may create, change or delete.
const (
	Prefix      = "org-"
	ChainPrefix = "org-chain-"
)

// Outcome values in a Result.
const (
	UpToDate      = "up to date"
	Applied       = "applied"
	DriftRepaired = "drift repaired"
	Verified      = "verified"
	Locked        = "skipped: another run holds the lock"
)

// Syncer holds what a run needs. StateDir is /cairn/state in the container.
type Syncer struct {
	Hindsight *hindsight.Client
	GitHub    *github.Client
	StateDir  string
	Now       func() time.Time
}

// Result is one run's summary, logged as one line.
type Result struct {
	Tag       string
	Outcome   string
	Ingested  int
	Unchanged int
	Removed   int
	Chains    int // chain banks whose text changed
}

func (r Result) String() string {
	return fmt.Sprintf("tag=%s result=%q ingested=%d unchanged=%d removed=%d chains_changed=%d",
		r.Tag, r.Outcome, r.Ingested, r.Unchanged, r.Removed, r.Chains)
}

// StepError says which step failed; the log line reads "failed: <step>".
type StepError struct {
	Step string
	Err  error
}

func (e *StepError) Error() string { return e.Step + ": " + e.Err.Error() }

func (e *StepError) Unwrap() error { return e.Err }

func fail(step string, err error) error { return &StepError{Step: step, Err: err} }

// Sync applies tag, or the latest release when tag is empty.
func (s *Syncer) Sync(ctx context.Context, tag string) (Result, error) {
	unlock, ok, err := s.lock()
	if err != nil {
		return Result{}, fail("lock", err)
	}
	if !ok {
		return Result{Outcome: Locked}, nil
	}
	defer unlock()

	rel, err := s.resolve(ctx, tag)
	if err != nil {
		return Result{Tag: tag}, fail("resolve", err)
	}
	res := Result{Tag: rel.Tag}
	prev, applied, err := s.readState()
	if err != nil {
		return res, fail("state", err)
	}
	repairing := false
	if applied && prev.Tag == rel.Tag {
		drift, err := s.verify(ctx, prev.Expected)
		if err != nil {
			return res, fail("verify", err)
		}
		if len(drift) == 0 {
			res.Outcome = UpToDate
			return res, nil
		}
		repairing = true
	}

	b, err := s.download(ctx, rel)
	if err != nil {
		return res, fail("download", err)
	}
	t, err := check(b, rel.Tag)
	if err != nil {
		return res, fail("check", err)
	}
	if err := s.apply(ctx, t, &res); err != nil {
		return res, fail("apply", err)
	}
	drift, err := s.verify(ctx, t.expected())
	if err != nil {
		return res, fail("verify", err)
	}
	if len(drift) > 0 { // one repair, then give up
		if err := s.apply(ctx, t, &res); err != nil {
			return res, fail("apply", err)
		}
		if drift, err = s.verify(ctx, t.expected()); err != nil {
			return res, fail("verify", err)
		}
		if len(drift) > 0 {
			return res, fail("drift", fmt.Errorf("%d differences remain, first: %s", len(drift), drift[0]))
		}
		repairing = true
	}
	if err := s.record(t); err != nil {
		return res, fail("record", err)
	}
	res.Outcome = Applied
	if repairing {
		res.Outcome = DriftRepaired
	}
	return res, nil
}

// VerifyOnly compares Hindsight with the recorded release; it downloads nothing and changes nothing.
func (s *Syncer) VerifyOnly(ctx context.Context) (Result, []string, error) {
	prev, applied, err := s.readState()
	if err != nil {
		return Result{}, nil, fail("state", err)
	}
	if !applied {
		return Result{}, nil, fail("state", errors.New("no release has been applied yet"))
	}
	res := Result{Tag: prev.Tag}
	drift, err := s.verify(ctx, prev.Expected)
	if err != nil {
		return res, nil, fail("verify", err)
	}
	if len(drift) > 0 {
		return res, drift, fail("drift", fmt.Errorf("%d differences, first: %s", len(drift), drift[0]))
	}
	res.Outcome = Verified
	return res, nil, nil
}

// lock takes an exclusive, non-blocking lock on StateDir/sync.lock. ok is false when another run holds it.
func (s *Syncer) lock() (unlock func(), ok bool, err error) {
	if err := os.MkdirAll(s.StateDir, 0o750); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(filepath.Join(s.StateDir, "sync.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true, nil
}

func (s *Syncer) resolve(ctx context.Context, tag string) (github.Release, error) {
	if tag != "" {
		return s.GitHub.ByTag(ctx, tag)
	}
	return s.GitHub.Latest(ctx)
}
