package promote

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// Pipeline is one promotion run (promotion.md, stages 1–8) and what it needs.
type Pipeline struct {
	Promoter  *Promoter
	Release   func(ctx context.Context) (*knowledge.Tree, string, error) // the latest release
	LLM       LLM
	Repo      Repo      // nil: a dry run, which opens nothing and records nothing
	StatePath string    // promotion.json
	Out       io.Writer // a dry run prints the digest and both PRs here
	Poll      time.Duration
	Wait      time.Duration // for each GitHub check
}

// Run runs every stage and returns the run's one log line.
func (pl *Pipeline) Run(ctx context.Context) (string, error) {
	st, err := ReadState(pl.StatePath)
	if err != nil {
		return "", fmt.Errorf("state: %w", err)
	}
	tree, tag, err := pl.Release(ctx)
	if err != nil {
		return "", fmt.Errorf("release: %w", err)
	}
	p := pl.Promoter
	exp, err := p.Export(ctx, Projects(tree), st.Exported)
	if err != nil {
		return "", fmt.Errorf("export: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "release %s; exported %s", tag, list(slices.Sorted(maps.Keys(exp.Text))))
	for _, id := range slices.Sorted(maps.Keys(exp.Dropped)) {
		fmt.Fprintf(&b, "; dropped %s (secret scan: %s)", id, strings.Join(exp.Dropped[id], ", "))
	}
	line := b.String()
	if len(exp.Text) == 0 {
		return line + "; nothing new: no PR", nil
	}
	digest, err := p.Digest(ctx, exp.Text)
	if err != nil {
		return line, fmt.Errorf("digest: %w", err)
	}
	items, err := Summarize(ctx, pl.LLM, p.Team, digest, tree.Docs)
	if err != nil {
		return line, fmt.Errorf("summarize: %w", err)
	}
	now := p.Now()
	plan := Build(tree, items, now)
	line += fmt.Sprintf("; %d auto, %d expert, %d waiting, %d not proposed", len(plan.Auto), len(plan.Expert),
		len(plan.Waiting), len(plan.Skipped))

	if pl.Repo == nil {
		pl.print(p.Inbox(), digest, plan, now)
		return line + "; dry run: nothing opened or recorded", nil
	}
	record := func(rec *RunRecord) error {
		if st.Exported == nil {
			st.Exported = map[string]string{}
		}
		maps.Copy(st.Exported, exp.Hashes)
		if rec != nil {
			st.Runs = append(st.Runs, *rec)
		}
		return WriteState(pl.StatePath, st)
	}
	if plan.Empty() {
		return line + "; no PR", record(nil)
	}
	rec, perr := Publish(ctx, pl.Repo, plan, now, pl.Poll, pl.Wait)
	if rec.Auto != "" || rec.Expert != "" { // a PR is open: next week must not propose the same lessons again
		if err := record(&rec); err != nil {
			return line, fmt.Errorf("state: %w", err)
		}
	}
	line += fmt.Sprintf("; auto %s %s; expert %s", or(rec.Auto, "none"), rec.Tag, or(rec.Expert, "none"))
	return line, perr
}

// print shows a dry run's digest and the PRs it would open.
func (pl *Pipeline) print(inbox, digest string, plan Plan, now time.Time) {
	w := pl.Out
	_, _ = fmt.Fprintf(w, "# %s: proposed-conventions\n\n%s\n", inbox, digest)
	if plan.Empty() {
		_, _ = fmt.Fprintf(w, "\n# Nothing to propose: no PR\n\n%s", plan.ExpertBody())
		return
	}
	day := now.Format("2006-01-02")
	for _, pr := range []struct {
		name, branch, body string
		files              []Proposal
	}{{"Auto PR", "promotion/" + day + "-auto", plan.AutoBody(), plan.Auto},
		{"Expert PR", "promotion/" + day, plan.ExpertBody(), plan.Expert}} {
		if len(pr.files) == 0 {
			continue
		}
		_, _ = fmt.Fprintf(w, "\n# %s (would open %s)\n\n%s", pr.name, pr.branch, pr.body)
		for _, f := range pr.files {
			_, _ = fmt.Fprintf(w, "\n===== %s\n%s", f.Path, f.Content)
		}
	}
}

func list(s []string) string {
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}

func or(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}
