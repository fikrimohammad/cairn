// Package promote turns lessons captured in an engineer's sessions into proposed rules (promotion.md). This file is
// the export stage: one standing-lessons mental model per project on the personal bank, read, secret-scanned and
// kept only when it changed since the last promotion.
package promote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/secretscan"
)

// lessonsQuery is the standing-lessons question the coding-agent plugin asks of the personal bank.
const lessonsQuery = "Which lessons, incidents and agreed rules from past projects and reviews must be applied in all " +
	"future projects? For each, state exactly what it requires."

// ModelPrefix starts every mental model cairn creates on the personal bank: the only thing it ever writes there.
const ModelPrefix = "standing-lessons-"

// Promoter holds what a promotion run needs.
type Promoter struct {
	Hindsight *hindsight.Client
	Personal  string // the engineer's memory bank, where sessions are captured (claude-code)
	Team      string // the engineer's team: exports go to org-inbox-<Team>
	Poll      time.Duration
	Timeout   time.Duration // for each mental model build and for the inbox to settle
	Now       func() time.Time
}

// Project is a project in the release and the repos it covers (owner/name).
type Project struct {
	ID    string
	Repos []string
}

// Projects lists the release's projects with their repos.
func Projects(t *knowledge.Tree) []Project {
	ids := t.Projects()
	out := make([]Project, 0, len(ids))
	for _, id := range ids {
		pf, _ := t.ProjectFile(id)
		out = append(out, Project{ID: id, Repos: pf.Front.Repos})
	}
	return out
}

// Exports is the export stage's outcome per project.
type Exports struct {
	Text      map[string]string   // project → standing lessons that changed since the last promotion
	Hashes    map[string]string   // project → hash of its current lessons, exported or unchanged (for the record)
	Unchanged []string            // the same lessons as at the last promotion
	Empty     []string            // no lessons captured for the project's repos
	Dropped   map[string][]string // project → secret kinds found; nothing of it leaves the personal bank
}

// Export creates or refreshes each project's standing-lessons-<project> model, limited to its repos' sessions
// (tags repo:<name>), and keeps the lessons whose hash differs from last (project → hash of the last promotion).
func (p *Promoter) Export(ctx context.Context, projects []Project, last map[string]string) (Exports, error) {
	out := Exports{Text: map[string]string{}, Hashes: map[string]string{}, Dropped: map[string][]string{}}
	for _, pr := range projects {
		m := hindsight.MentalModel{ID: ModelPrefix + pr.ID, Name: "Standing lessons: " + pr.ID, SourceQuery: lessonsQuery}
		for _, r := range pr.Repos {
			m.Tags = append(m.Tags, "repo:"+path.Base(r))
		}
		if len(m.Tags) == 0 {
			out.Empty = append(out.Empty, pr.ID) // no repo, no sessions: an untagged model would read every project
			continue
		}
		text, err := p.build(ctx, p.Personal, m)
		if err != nil {
			return out, fmt.Errorf("project %s: %w", pr.ID, err)
		}
		text = strings.TrimSpace(text)
		switch sum := hash(text); {
		case text == "":
			out.Empty = append(out.Empty, pr.ID)
		case sum == last[pr.ID]:
			out.Hashes[pr.ID] = sum
			out.Unchanged = append(out.Unchanged, pr.ID)
		default:
			if hits := secretscan.Scan(text); len(hits) > 0 {
				for _, h := range hits {
					out.Dropped[pr.ID] = append(out.Dropped[pr.ID], h.Label)
				}
				continue // not hashed: once the secret is gone from memory, the lessons export
			}
			out.Hashes[pr.ID] = sum
			out.Text[pr.ID] = text
		}
	}
	return out, nil
}

// build creates m on bank, or refreshes it when it exists, waits for the operation and returns the content.
func (p *Promoter) build(ctx context.Context, bank string, m hindsight.MentalModel) (string, error) {
	_, exists, err := p.Hindsight.MentalModel(ctx, bank, m.ID)
	if err != nil {
		return "", err
	}
	var op string
	if exists {
		op, err = p.Hindsight.RefreshMentalModel(ctx, bank, m.ID)
	} else {
		op, err = p.Hindsight.CreateMentalModel(ctx, bank, m)
	}
	if err != nil {
		return "", err
	}
	if err := p.wait(ctx, func(ctx context.Context) (bool, error) {
		status, msg, err := p.Hindsight.Operation(ctx, bank, op)
		switch {
		case err != nil:
			return false, err
		case status == "failed" || status == "cancelled":
			return false, fmt.Errorf("mental model %s: %s %s", m.ID, status, msg)
		}
		return status == "completed", nil
	}); err != nil {
		return "", err
	}
	got, _, err := p.Hindsight.MentalModel(ctx, bank, m.ID)
	return got.Content, err
}

// wait polls done every Poll until it reports true, fails, or Timeout passes.
func (p *Promoter) wait(ctx context.Context, done func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	for {
		ok, err := done(ctx)
		if err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.New("timed out waiting for Hindsight")
		case <-time.After(p.Poll):
		}
	}
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
