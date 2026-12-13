package githubapp

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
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

// CheckConclusion returns the conclusion of every check run named name on commit sha, taken together: "" while none
// exists or any is still running, the first conclusion that isn't "success", else "success". A commit can have
// several runs of one check (a PR's opened and labeled events): all must succeed.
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
	if len(out.CheckRuns) == 0 {
		return "", nil
	}
	for _, c := range out.CheckRuns {
		if c.Status != "completed" {
			return "", nil
		}
	}
	for _, c := range out.CheckRuns {
		if c.Conclusion != "success" {
			return c.Conclusion, nil
		}
	}
	return "success", nil
}

// MergeIfGreen squash-merges a pull request only when the check named check succeeded on its head commit, and only
// that commit (GitHub refuses the merge if the head moved), and returns the merge commit. Without branch
// protection, this is the guard.
func (r *Repo) MergeIfGreen(ctx context.Context, pr PullRequest, check, subject string) (string, error) {
	conclusion, err := r.CheckConclusion(ctx, pr.Head.SHA, check)
	if err != nil {
		return "", err
	}
	if conclusion != "success" {
		return "", fmt.Errorf("github merge #%d: %s on %s is %q, not success", pr.Number, check, pr.Head.SHA, conclusion)
	}
	var out struct {
		SHA string `json:"sha"`
	}
	err = r.do(ctx, "merge", http.MethodPut, fmt.Sprintf("/pulls/%d/merge", pr.Number),
		map[string]string{"merge_method": "squash", "sha": pr.Head.SHA, "commit_title": subject}, &out)
	return out.SHA, err
}

// PullRequest reads a pull request.
func (r *Repo) PullRequest(ctx context.Context, number int) (PullRequest, error) {
	var pr PullRequest
	err := r.do(ctx, "get pull request", http.MethodGet, fmt.Sprintf("/pulls/%d", number), nil, &pr)
	return pr, err
}

// OpenPR is an open pull request as listed.
type OpenPR struct {
	URL     string    `json:"html_url"`
	Created time.Time `json:"created_at"`
	Labels  []Label   `json:"labels"`
}

// Label is a pull request label.
type Label struct {
	Name string `json:"name"`
}

// HasLabel reports whether the PR carries label.
func (p OpenPR) HasLabel(label string) bool {
	return slices.Contains(p.Labels, Label{label})
}

// OpenPullRequests lists the open pull requests (the first 100: a knowledge repo has a handful).
func (r *Repo) OpenPullRequests(ctx context.Context) ([]OpenPR, error) {
	var out []OpenPR
	err := r.do(ctx, "list pull requests", http.MethodGet, "/pulls?state=open&per_page=100", nil, &out)
	return out, err
}

// Ref returns the commit a branch points at.
func (r *Repo) Ref(ctx context.Context, branch string) (string, error) {
	var out struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	err := r.do(ctx, "get ref", http.MethodGet, "/git/ref/heads/"+branch, nil, &out)
	return out.Object.SHA, err
}

// CommitFiles writes files (path → content) in one commit on top of base and creates branch at it; it returns the
// commit. GitHub signs a commit the App makes through the API.
func (r *Repo) CommitFiles(ctx context.Context, branch, base, message string, files map[string]string) (string, error) {
	var parent struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := r.do(ctx, "get commit", http.MethodGet, "/git/commits/"+base, nil, &parent); err != nil {
		return "", err
	}
	entries := make([]map[string]string, 0, len(files))
	for _, p := range slices.Sorted(maps.Keys(files)) {
		entries = append(entries, map[string]string{"path": p, "mode": "100644", "type": "blob", "content": files[p]})
	}
	var tree, commit struct {
		SHA string `json:"sha"`
	}
	if err := r.do(ctx, "create tree", http.MethodPost, "/git/trees",
		map[string]any{"base_tree": parent.Tree.SHA, "tree": entries}, &tree); err != nil {
		return "", err
	}
	if err := r.do(ctx, "create commit", http.MethodPost, "/git/commits",
		map[string]any{"message": message, "tree": tree.SHA, "parents": []string{base}}, &commit); err != nil {
		return "", err
	}
	return commit.SHA, r.do(ctx, "create branch", http.MethodPost, "/git/refs",
		map[string]string{"ref": "refs/heads/" + branch, "sha": commit.SHA}, nil)
}

// NextTag returns the next free release tag for day: vYYYY.MM.DD, then vYYYY.MM.DD.1, and so on.
func (r *Repo) NextTag(ctx context.Context, day time.Time) (string, error) {
	base := day.Format("v2006.01.02")
	var refs []struct {
		Ref string `json:"ref"`
	}
	if err := r.do(ctx, "list tags", http.MethodGet, "/git/matching-refs/tags/"+base, nil, &refs); err != nil {
		return "", err
	}
	n := -1
	for _, ref := range refs {
		switch rest := strings.TrimPrefix(ref.Ref, "refs/tags/"+base); {
		case rest == "":
			n = max(n, 0)
		case strings.HasPrefix(rest, "."):
			if k, err := strconv.Atoi(rest[1:]); err == nil {
				n = max(n, k)
			}
		}
	}
	if n < 0 {
		return base, nil
	}
	return base + "." + strconv.Itoa(n+1), nil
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
