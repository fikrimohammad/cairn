package releasesync

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/knowledge"
)

// apply makes Hindsight hold exactly t: knowledge banks first, then chains. Every create, change or delete is on an
// org- bank; banks outside the prefix are never addressed.
func (s *Syncer) apply(ctx context.Context, t target, res *Result) error {
	if err := s.applyKnowledge(ctx, t, res); err != nil {
		return fmt.Errorf("knowledge banks: %w", err)
	}
	if err := s.applyChains(ctx, t, res); err != nil {
		return fmt.Errorf("chains: %w", err)
	}
	return nil
}

func (s *Syncer) applyKnowledge(ctx context.Context, t target, res *Result) error {
	tags := repoTags(t)
	for _, bank := range sortedKeys(t.Docs) {
		if err := s.Hindsight.CreateKnowledgeBank(ctx, bank); err != nil {
			return err
		}
		docs := t.Docs[bank]
		items := make([]hindsight.IngestItem, 0, len(docs))
		for _, id := range sortedKeys(docs) {
			items = append(items, hindsight.IngestItem{DocumentID: id, Filename: filename(id), Text: docs[id], Tags: tags[bank+"/"+id]})
		}
		r, err := s.Hindsight.Ingest(ctx, bank, items)
		if err != nil {
			return err
		}
		res.Unchanged += len(r.Unchanged)
		res.Ingested += len(r.DocumentIDs) - len(r.Unchanged)

		have, err := s.Hindsight.Documents(ctx, bank)
		if err != nil {
			return err
		}
		for _, d := range have {
			if _, keep := docs[d.ID]; !keep {
				if err := s.Hindsight.DeleteDocument(ctx, bank, d.ID); err != nil && !hindsight.IsNotFound(err) {
					return err
				}
				res.Removed++
			}
		}
	}
	banks, err := s.Hindsight.KnowledgeBanks(ctx)
	if err != nil {
		return err
	}
	for _, bank := range banks {
		if _, keep := t.Docs[bank]; strings.HasPrefix(bank, Prefix) && !keep {
			if err := s.Hindsight.DeleteKnowledgeBank(ctx, bank); err != nil && !hindsight.IsNotFound(err) {
				return err
			}
			res.Removed++
		}
	}
	return nil
}

func (s *Syncer) applyChains(ctx context.Context, t target, res *Result) error {
	for _, bank := range sortedKeys(t.Chains) {
		have, _, err := s.Hindsight.Instructions(ctx, bank)
		if err != nil {
			return err
		}
		if have == t.Chains[bank] {
			continue
		}
		if err := s.Hindsight.SetInstructions(ctx, bank, t.Chains[bank]); err != nil {
			return err
		}
		res.Chains++
	}
	banks, err := s.Hindsight.Banks(ctx)
	if err != nil {
		return err
	}
	for _, bank := range banks {
		if _, keep := t.Chains[bank]; strings.HasPrefix(bank, ChainPrefix) && !keep {
			if err := s.Hindsight.DeleteBank(ctx, bank); err != nil && !hindsight.IsNotFound(err) {
				return err
			}
			res.Chains++
		}
	}
	return nil
}

// filename is the document id's last path segment: company__x.md → x.md.
func filename(id string) string {
	if i := strings.LastIndex(id, "__"); i >= 0 {
		return id[i+len("__"):]
	}
	return id
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// RepoTagPrefix starts the tag that marks a knowledge document as applying to a repo: "repo:owner/name". A
// session-start hook reads a repo's rules from Hindsight by this tag, so which rules apply where is decided here, by
// the release, and not by the reader.
const RepoTagPrefix = "repo:"

// repoTags returns, per "bank/document id", a tag for every repo the document applies to: the company's documents
// to every project's repos, a team's to the repos of the projects listing the team, a project's to its own.
func repoTags(t target) map[string][]string {
	tree := &knowledge.Tree{}
	for _, docs := range t.Docs {
		for id, text := range docs {
			if d, err := knowledge.ParseDoc(strings.ReplaceAll(id, "__", "/"), []byte(text)); err == nil {
				tree.Docs = append(tree.Docs, d)
			}
		}
	}
	repos := map[string]bool{}
	for _, p := range tree.Projects() {
		pf, _ := tree.ProjectFile(p)
		for _, r := range pf.Front.Repos {
			repos[r] = true
		}
	}
	out := map[string][]string{}
	for _, r := range slices.Sorted(maps.Keys(repos)) {
		docs, _ := tree.RepoDocs(r)
		for _, d := range docs {
			k := knowledge.BankFor(d) + "/" + knowledge.DocID(d.Path)
			out[k] = append(out[k], RepoTagPrefix+r)
		}
	}
	return out
}
