package releasesync

import (
	"context"
	"fmt"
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

// RepoTagPrefix starts the tag on a project's project.md naming one of its repos: "repo:owner/name". Only project.md
// is tagged: the banks are the scopes (org-company, org-team-<t>, org-project-<p>), so a reader finds a repo's
// project by this tag, reads its teams from that project.md, and takes those banks whole. Adding a repo or a project
// re-tags nothing else.
const RepoTagPrefix = "repo:"

// repoTags returns, per "bank/document id", the repo tags of each project's project.md.
func repoTags(t target) map[string][]string {
	out := map[string][]string{}
	for bank, docs := range t.Docs {
		for id, text := range docs {
			if !strings.HasSuffix(id, "__project.md") {
				continue
			}
			d, err := knowledge.ParseDoc(strings.ReplaceAll(id, "__", "/"), []byte(text))
			if err != nil || d.Folder != knowledge.Project {
				continue
			}
			for _, r := range d.Front.Repos {
				out[bank+"/"+id] = append(out[bank+"/"+id], RepoTagPrefix+r)
			}
		}
	}
	return out
}
