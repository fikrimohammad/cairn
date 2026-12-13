package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/scan"
	"github.com/fikrimohammad/cairn/internal/status"
)

// runStatus prints one read-only screen: the applied release, the last sync, promotion and scan, open proposals
// PRs and Hindsight's health, each line marked "!" when it needs the engineer. It exits 1 when any line does.
func runStatus(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		sayf(stderr, "cairn status: takes no arguments\n")
		return 2
	}
	env, err := readSyncEnv()
	if err != nil {
		sayf(stderr, "cairn status: %v\n", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lines := status.Build(env.statusInputs(ctx))
	sayf(stdout, "%s", status.Render(lines))
	if status.Attention(lines) {
		return 1
	}
	return 0
}

// statusInputs gathers the screen's inputs; every source that fails becomes that line's error, never a crash.
func (e syncEnv) statusInputs(ctx context.Context) status.Inputs {
	in := status.Inputs{Now: time.Now()}
	var applied struct {
		Tag       string    `json:"tag"`
		AppliedAt time.Time `json:"applied_at"`
	}
	rel, err := e.syncer().GitHub.Latest(ctx)
	in.LatestTag, in.LatestAt, in.LatestErr = rel.Tag, rel.PublishedAt, err
	if err := e.readState("applied.json", &applied); err != nil {
		in.LatestErr = err
	}
	in.AppliedTag, in.AppliedAt = applied.Tag, applied.AppliedAt

	last := func(job string) *status.LastRun {
		var r status.LastRun
		if err := e.readState("last-"+job+".json", &r); err != nil {
			return &status.LastRun{Job: job, Error: err.Error(), At: in.Now}
		}
		if r.Job == "" {
			return nil
		}
		return &r
	}
	in.Sync, in.Promote, in.Scan = last("sync"), last("promote"), last("scan")

	var report scan.Report
	var reviewed []string
	if err := e.readState("scan.json", &report); err != nil {
		in.ScanErr = err
	} else if err := e.readState("scan-reviewed.json", &reviewed); err != nil {
		in.ScanErr = err
	}
	in.Hits, in.Unreviewed = report.Hits(), report.Unreviewed(reviewed)
	if len(report.Banks) > 0 && (in.Scan == nil || in.Scan.Error == "" || in.Scan.At.Before(report.At)) {
		in.Scan = &status.LastRun{Job: "scan", At: report.At, Line: report.Summary()} // a manual scan counts too
	}

	in.PRErr = func() error { // the sync token can't read pull requests; the bot can
		app, err := botApp()
		if err != nil {
			return err
		}
		tok, err := app.InstallationToken(ctx, e.repo)
		if err != nil {
			return err
		}
		prs, err := app.Repo(e.repo, tok).OpenPullRequests(ctx)
		for _, p := range prs {
			if p.HasLabel("proposals") {
				in.PRs = append(in.PRs, status.PR{URL: p.URL, Created: p.Created, Auto: p.HasLabel("auto")})
			}
		}
		return err
	}()

	in.HealthErr = hindsight.New(e.hindsightURL, e.hindsightKey, nil).Health(ctx)
	return in
}

// readState decodes a JSON state file into v; a missing file leaves v as it is.
func (e syncEnv) readState(name string, v any) error {
	data, err := os.ReadFile(filepath.Join(e.stateDir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return errors.New(name + ": " + err.Error())
	}
	return nil
}
