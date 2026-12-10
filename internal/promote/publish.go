package promote

import (
	"context"
	"fmt"
	"time"

	"github.com/fikrimohammad/cairn/internal/githubapp"
)

// The knowledge repo's check runs (caller job / reusable job).
const (
	ValidateCheck = "validate / validate"
	RouteCheck    = "route / route"
)

// Repo is the cairn bot's calls on the knowledge repo (githubapp.Repo; a fake in tests).
type Repo interface {
	Ref(ctx context.Context, branch string) (string, error)
	CommitFiles(ctx context.Context, branch, base, message string, files map[string]string) (string, error)
	CreatePullRequest(ctx context.Context, title, head, base, body string) (githubapp.PullRequest, error)
	AddLabels(ctx context.Context, number int, labels ...string) error
	PullRequest(ctx context.Context, number int) (githubapp.PullRequest, error)
	WaitForCheck(ctx context.Context, sha, check string, every time.Duration) (string, error)
	MergeIfGreen(ctx context.Context, pr githubapp.PullRequest, check, subject string) (string, error)
	NextTag(ctx context.Context, day time.Time) (string, error)
	CreateTag(ctx context.Context, tag, sha string) error
}

// Publish opens the plan's PRs on main. The auto PR (branch promotion/<date>-auto, which turns on V15) is merged
// only when validate passed on the bot's own commit, where the proposals still are, then routing pushed a commit,
// and validate passed on that head too; then it is tagged, which releases it. The expert PR is opened for the
// engineer. Every wait ends after wait; a failure leaves the PR open with what happened.
func Publish(ctx context.Context, repo Repo, plan Plan, now time.Time, poll, wait time.Duration) (RunRecord, error) {
	rec := RunRecord{Date: now.Format("2006-01-02")}
	open := func(branch, title, body string, ps []Proposal, labels ...string) (githubapp.PullRequest, string, error) {
		base, err := repo.Ref(ctx, "main")
		if err != nil {
			return githubapp.PullRequest{}, "", err
		}
		files := map[string]string{}
		for _, p := range ps {
			files[p.Path] = p.Content
		}
		sha, err := repo.CommitFiles(ctx, branch, base, title, files)
		if err != nil {
			return githubapp.PullRequest{}, "", err
		}
		pr, err := repo.CreatePullRequest(ctx, title, branch, "main", body)
		if err != nil {
			return pr, sha, err
		}
		return pr, sha, repo.AddLabels(ctx, pr.Number, labels...)
	}
	check := func(sha, name string) error {
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		c, err := repo.WaitForCheck(ctx, sha, name, poll)
		if err == nil && c != "success" {
			err = fmt.Errorf("%s on %.7s is %q", name, sha, c)
		}
		return err
	}

	if len(plan.Auto) > 0 {
		title := "Promotion " + rec.Date + ": low-risk rules"
		pr, first, err := open("promotion/"+rec.Date+"-auto", title, plan.AutoBody(), plan.Auto, "auto", "proposals")
		if err != nil {
			return rec, fmt.Errorf("auto PR: %w", err)
		}
		rec.Auto = pr.URL
		for _, name := range []string{ValidateCheck, RouteCheck} {
			if err := check(first, name); err != nil {
				return rec, fmt.Errorf("auto PR %s, bot commit: %w", pr.URL, err)
			}
		}
		if pr, err = repo.PullRequest(ctx, pr.Number); err != nil {
			return rec, err
		}
		if pr.Head.SHA == first {
			return rec, fmt.Errorf("auto PR %s: routing pushed no commit", pr.URL)
		}
		if err := check(pr.Head.SHA, ValidateCheck); err != nil {
			return rec, fmt.Errorf("auto PR %s, routed head: %w", pr.URL, err)
		}
		merged, err := repo.MergeIfGreen(ctx, pr, ValidateCheck, fmt.Sprintf("%s (#%d)", title, pr.Number))
		if err != nil {
			return rec, err
		}
		if rec.Tag, err = repo.NextTag(ctx, now); err != nil {
			return rec, err
		}
		if err := repo.CreateTag(ctx, rec.Tag, merged); err != nil {
			return rec, fmt.Errorf("tag %s: %w", rec.Tag, err)
		}
	}
	if len(plan.Expert) > 0 {
		pr, _, err := open("promotion/"+rec.Date, "Promotion "+rec.Date+": for review", plan.ExpertBody(), plan.Expert, "proposals")
		if err != nil {
			return rec, fmt.Errorf("expert PR: %w", err)
		}
		rec.Expert = pr.URL
	}
	return rec, nil
}
