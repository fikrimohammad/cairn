package githubapp

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Repo makes the bot's REST calls on one repository with an installation token.
type Repo struct {
	name  string // owner/name
	token string
	api   string
	http  *http.Client
}

// Repo returns a client for repo using token (from InstallationToken).
func (a *App) Repo(repo string, token Token) *Repo {
	return &Repo{name: repo, token: token.Value, api: a.api, http: a.http}
}

// Comment posts a comment on an issue or pull request.
func (r *Repo) Comment(ctx context.Context, number int, body string) error {
	return r.do(ctx, "comment", http.MethodPost, fmt.Sprintf("/issues/%d/comments", number), map[string]string{"body": body}, nil)
}

// PullRequest is the part of a pull request the bot reads.
type PullRequest struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	Head   struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
}

// CreatePullRequest opens a pull request from head into base.
func (r *Repo) CreatePullRequest(ctx context.Context, title, head, base, body string) (PullRequest, error) {
	var pr PullRequest
	err := r.do(ctx, "create pull request", http.MethodPost, "/pulls",
		map[string]string{"title": title, "head": head, "base": base, "body": body}, &pr)
	return pr, err
}

// AddLabels adds labels to an issue or pull request.
func (r *Repo) AddLabels(ctx context.Context, number int, labels ...string) error {
	return r.do(ctx, "add labels", http.MethodPost, fmt.Sprintf("/issues/%d/labels", number), map[string][]string{"labels": labels}, nil)
}

// CheckConclusion returns the conclusion of the check run named name on commit sha ("success", "failure", …), or
// "" when it hasn't completed or doesn't exist yet.
func (r *Repo) CheckConclusion(ctx context.Context, sha, name string) (string, error) {
	var out struct {
		CheckRuns []struct {
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	path := "/commits/" + sha + "/check-runs?check_name=" + url.QueryEscape(name)
	if err := r.do(ctx, "check runs", http.MethodGet, path, nil, &out); err != nil {
		return "", err
	}
	for _, c := range out.CheckRuns {
		if c.Status == "completed" {
			return c.Conclusion, nil
		}
	}
	return "", nil
}

// MergeIfGreen squash-merges a pull request only when the check named check succeeded on its head commit, and only
// that commit (GitHub refuses the merge if the head moved). Without branch protection, this is the guard.
func (r *Repo) MergeIfGreen(ctx context.Context, pr PullRequest, check, subject string) error {
	conclusion, err := r.CheckConclusion(ctx, pr.Head.SHA, check)
	if err != nil {
		return err
	}
	if conclusion != "success" {
		return fmt.Errorf("github merge #%d: %s on %s is %q, not success", pr.Number, check, pr.Head.SHA, conclusion)
	}
	return r.do(ctx, "merge", http.MethodPut, fmt.Sprintf("/pulls/%d/merge", pr.Number),
		map[string]string{"merge_method": "squash", "sha": pr.Head.SHA, "commit_title": subject}, nil)
}

// CreateTag creates a lightweight tag ref pointing at sha.
func (r *Repo) CreateTag(ctx context.Context, tag, sha string) error {
	return r.do(ctx, "create tag", http.MethodPost, "/git/refs", map[string]string{"ref": "refs/tags/" + tag, "sha": sha}, nil)
}

// WaitForCheck polls until the check named check completes on sha, or ctx ends; it returns the conclusion.
func (r *Repo) WaitForCheck(ctx context.Context, sha, check string, every time.Duration) (string, error) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		c, err := r.CheckConclusion(ctx, sha, check)
		if err != nil || c != "" {
			return c, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-t.C:
		}
	}
}

func (r *Repo) do(ctx context.Context, op, method, path string, in, out any) error {
	return call(ctx, r.http, r.api, r.token, op, method, "/repos/"+r.name+path, in, out)
}
