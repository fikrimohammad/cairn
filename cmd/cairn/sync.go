package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/fikrimohammad/cairn/internal/github"
	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/releasesync"
)

// syncEnv is the configuration `cairn sync` and `cairn run` read from the environment (set by the compose service).
type syncEnv struct {
	hindsightURL, hindsightKey, repo, token, stateDir string
}

func readSyncEnv() (syncEnv, error) {
	e := syncEnv{
		hindsightURL: os.Getenv("CAIRN_HINDSIGHT_URL"),
		hindsightKey: os.Getenv("CAIRN_HINDSIGHT_KEY"),
		repo:         os.Getenv("CAIRN_REPO"),
		token:        os.Getenv("CAIRN_GITHUB_TOKEN"),
		stateDir:     os.Getenv("CAIRN_STATE_DIR"),
	}
	if e.stateDir == "" {
		e.stateDir = "/cairn/state"
	}
	for _, v := range []struct{ name, value string }{{"CAIRN_HINDSIGHT_URL", e.hindsightURL},
		{"CAIRN_HINDSIGHT_KEY", e.hindsightKey}, {"CAIRN_REPO", e.repo}, {"CAIRN_GITHUB_TOKEN", e.token}} {
		if v.value == "" {
			return e, fmt.Errorf("%s is not set", v.name)
		}
	}
	return e, nil
}

func (e syncEnv) syncer() *releasesync.Syncer {
	return &releasesync.Syncer{
		Hindsight: hindsight.New(e.hindsightURL, e.hindsightKey, nil),
		GitHub:    github.New(os.Getenv("CAIRN_GITHUB_API"), e.repo, e.token, nil),
		StateDir:  e.stateDir,
	}
}

func runSync(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tag := fs.String("tag", "", "apply this release instead of the latest")
	verifyOnly := fs.Bool("verify-only", false, "compare Hindsight with the applied release; change nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	env, err := readSyncEnv()
	if err != nil {
		sayf(stderr, "cairn sync: %v\n", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	s := env.syncer()

	if *verifyOnly {
		res, drift, err := s.VerifyOnly(ctx)
		for _, d := range drift {
			sayf(stdout, "drift: %s\n", d)
		}
		return report(stdout, "verify", res, err)
	}
	res, err := s.Sync(ctx, *tag)
	return report(stdout, "sync", res, err)
}

// report prints a run's one log line and returns its exit code.
func report(w io.Writer, job string, res releasesync.Result, err error) int {
	if err != nil {
		sayf(w, "%s: tag=%s result=\"failed: %v\"\n", job, res.Tag, err)
		return 1
	}
	sayf(w, "%s: %s\n", job, res)
	return 0
}
