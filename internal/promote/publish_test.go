package promote_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fikrimohammad/cairn/internal/githubapp"
	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/promote"
)

// fakeRepo is the knowledge repo as the bot sees it: every check green unless set, and routing moves an auto PR's
// head from the bot's commit to "routed-<n>".
type fakeRepo struct {
	checks   map[string]string // "sha check" → conclusion; missing means success
	noRoute  bool              // routing pushes no commit
	calls    []string
	files    map[string]map[string]string // branch → committed files
	prs      []string                     // branches with a PR
	labels   map[int][]string
	merged   []int
	tags     map[string]string // tag → sha
	failMain bool
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{checks: map[string]string{}, files: map[string]map[string]string{}, labels: map[int][]string{},
		tags: map[string]string{}}
}

func (f *fakeRepo) Ref(_ context.Context, branch string) (string, error) {
	f.logf("ref %s", branch)
	if f.failMain {
		return "", errors.New("GitHub is down")
	}
	return "main0", nil
}

func (f *fakeRepo) CommitFiles(_ context.Context, branch, base, _ string, files map[string]string) (string, error) {
	f.logf("commit %s on %s", branch, base)
	f.files[branch] = files
	return "bot-" + branch, nil
}

func (f *fakeRepo) CreatePullRequest(_ context.Context, _, head, base, _ string) (githubapp.PullRequest, error) {
	f.logf("pr %s into %s", head, base)
	f.prs = append(f.prs, head)
	pr := githubapp.PullRequest{Number: len(f.prs), URL: fmt.Sprintf("https://github.com/o/k/pull/%d", len(f.prs))}
	pr.Head.SHA, pr.Head.Ref = "bot-"+head, head
	return pr, nil
}

func (f *fakeRepo) AddLabels(_ context.Context, n int, labels ...string) error {
	f.labels[n] = labels
	return nil
}

func (f *fakeRepo) PullRequest(_ context.Context, n int) (githubapp.PullRequest, error) {
	pr := githubapp.PullRequest{Number: n, URL: fmt.Sprintf("https://github.com/o/k/pull/%d", n)}
	pr.Head.SHA = fmt.Sprintf("routed-%d", n)
	if f.noRoute {
		pr.Head.SHA = "bot-" + f.prs[n-1]
	}
	return pr, nil
}

func (f *fakeRepo) WaitForCheck(_ context.Context, sha, check string, _ time.Duration) (string, error) {
	f.logf("wait %s %s", check, sha)
	if c, ok := f.checks[sha+" "+check]; ok {
		return c, nil
	}
	return "success", nil
}

func (f *fakeRepo) MergeIfGreen(_ context.Context, pr githubapp.PullRequest, _, _ string) (string, error) {
	f.logf("merge #%d at %s", pr.Number, pr.Head.SHA)
	f.merged = append(f.merged, pr.Number)
	return "merge-" + pr.Head.SHA, nil
}

func (f *fakeRepo) NextTag(_ context.Context, day time.Time) (string, error) {
	return day.Format("v2006.01.02"), nil
}

func (f *fakeRepo) CreateTag(_ context.Context, tag, sha string) error {
	f.logf("tag %s at %s", tag, sha)
	f.tags[tag] = sha
	return nil
}

func (f *fakeRepo) logf(format string, a ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
}

func plan(t *testing.T) promote.Plan {
	t.Helper()
	tree, err := knowledge.LoadTree(release())
	if err != nil {
		t.Fatal(err)
	}
	return promote.Build(tree, items(), today)
}

func TestPublish(t *testing.T) {
	repo := newFakeRepo()
	rec, err := promote.Publish(t.Context(), repo, plan(t), today, time.Millisecond, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ref main", "commit promotion/2027-07-01-auto on main0", "pr promotion/2027-07-01-auto into main",
		"wait validate / validate bot-promotion/2027-07-01-auto", "wait route / route bot-promotion/2027-07-01-auto",
		"wait validate / validate routed-1", "merge #1 at routed-1", "tag v2027.07.01 at merge-routed-1",
		"ref main", "commit promotion/2027-07-01 on main0", "pr promotion/2027-07-01 into main",
	}
	if !slices.Equal(repo.calls, want) {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(repo.calls, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(repo.labels[1], []string{"auto", "proposals"}) || !slices.Equal(repo.labels[2], []string{"proposals"}) {
		t.Errorf("labels = %v", repo.labels)
	}
	if len(repo.files["promotion/2027-07-01-auto"]) != 2 || len(repo.files["promotion/2027-07-01"]) != 5 {
		t.Errorf("committed %d auto and %d expert files, want 2 and 5", len(repo.files["promotion/2027-07-01-auto"]),
			len(repo.files["promotion/2027-07-01"]))
	}
	if rec.Tag != "v2027.07.01" || rec.Auto == "" || rec.Expert == "" {
		t.Errorf("record = %+v", rec)
	}
}

func TestPublishNeverMergesUnchecked(t *testing.T) {
	auto := "bot-promotion/2027-07-01-auto"
	for _, tt := range []struct {
		name string
		set  func(*fakeRepo)
		want string
	}{
		{"validate red on the bot's commit", func(f *fakeRepo) { f.checks[auto+" validate / validate"] = "failure" }, "bot commit"},
		{"routing failed", func(f *fakeRepo) { f.checks[auto+" route / route"] = "failure" }, "route / route"},
		{"routing pushed nothing", func(f *fakeRepo) { f.noRoute = true }, "routing pushed no commit"},
		{"validate red on the routed head", func(f *fakeRepo) { f.checks["routed-1 validate / validate"] = "failure" }, "routed head"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			tt.set(repo)
			rec, err := promote.Publish(t.Context(), repo, plan(t), today, time.Millisecond, time.Second)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Publish() error = %v, want %q", err, tt.want)
			}
			if len(repo.merged) != 0 || len(repo.tags) != 0 || rec.Auto == "" {
				t.Errorf("merged %v, tags %v, record %+v: want the auto PR open, unmerged and untagged", repo.merged, repo.tags, rec)
			}
		})
	}
}

// fakeLLM answers every summary with items.
type fakeLLM struct {
	items []promote.Item
	calls int
}

func (f *fakeLLM) JSON(_ context.Context, _, _ string, _ map[string]any, out any) error {
	f.calls++
	out.(*struct {
		Items []promote.Item `json:"items"`
	}).Items = f.items
	return nil
}

func TestPipeline(t *testing.T) {
	hs, p := setup(t)
	p.Now = func() time.Time { return today }
	llm := &fakeLLM{items: items()}
	repo := newFakeRepo()
	statePath := filepath.Join(t.TempDir(), "promotion.json")
	tree, err := knowledge.LoadTree(release())
	if err != nil {
		t.Fatal(err)
	}
	pl := &promote.Pipeline{Promoter: p, LLM: llm, StatePath: statePath, Out: &strings.Builder{},
		Release: func(context.Context) (*knowledge.Tree, string, error) { return tree, "v2027.06.30", nil },
		Poll:    time.Millisecond, Wait: time.Second}

	// A dry run opens nothing and records nothing.
	line, err := pl.Run(t.Context())
	if err != nil || !strings.Contains(line, "dry run") || len(repo.calls) != 0 {
		t.Fatalf("dry run = %q, %v", line, err)
	}
	if _, err := os.Stat(statePath); err == nil {
		t.Fatal("a dry run wrote the record")
	}
	if out := pl.Out.(*strings.Builder).String(); !strings.Contains(out, "# Auto PR (would open promotion/2027-07-01-auto)") {
		t.Errorf("dry run output lacks the auto PR:\n%.300s", out)
	}

	// The real run publishes and records what it exported.
	pl.Repo = repo
	line, err = pl.Run(t.Context())
	if err != nil || len(repo.prs) != 2 || !strings.Contains(line, "auto https://github.com/o/k/pull/1 v2027.07.01") {
		t.Fatalf("run = %q, %v; PRs %v", line, err, repo.prs)
	}
	st, err := promote.ReadState(statePath)
	if err != nil || st.Exported["api"] == "" || len(st.Runs) != 1 || st.Runs[0].Tag != "v2027.07.01" {
		t.Errorf("record = %+v, %v", st, err)
	}

	// Nothing new since: no digest, no summary, no PR.
	before, summaries := len(repo.calls), llm.calls
	line, err = pl.Run(t.Context())
	if err != nil || !strings.Contains(line, "nothing new: no PR") || len(repo.calls) != before || llm.calls != summaries {
		t.Errorf("a run with no new input = %q, %v; %d new GitHub calls, %d new summaries", line, err,
			len(repo.calls)-before, llm.calls-summaries)
	}

	// New lessons, but GitHub fails before any PR opens: nothing is recorded, so next week tries again.
	hs.PutMemory("claude-code", "s9", "API2. Version every endpoint.", "repo:api")
	repo.failMain = true
	if _, err := pl.Run(t.Context()); err == nil {
		t.Fatal("a failed publish reported success")
	}
	if after, _ := promote.ReadState(statePath); after.Exported["api"] != st.Exported["api"] || len(after.Runs) != 1 {
		t.Errorf("a run that opened no PR changed the record: %+v", after)
	}
}
