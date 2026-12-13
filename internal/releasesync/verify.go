package releasesync

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/fikrimohammad/cairn/internal/hindsight"
)

// expected is what verify compares Hindsight with. Hindsight returns no document text to hash, so documents are
// compared by id, size and repo tags.
type expected struct {
	Docs   map[string]map[string]int `json:"docs"`   // knowledge bank → document id → UTF-8 byte length
	Tags   map[string][]string       `json:"tags"`   // "bank/document id" → repo tags
	Scheme int                       `json:"scheme"` // the tagScheme that derived Tags; 0 in a state from before it
	Chains map[string]string         `json:"chains"` // chain bank → pinned text
}

// tagScheme numbers how repoTags derives tags from a release. Bump it whenever that changes: an applied release
// whose expectation has another number is then re-applied once, since Hindsight would still match the old tags.
// 1: every document tagged with each repo it applies to (#23); 2: only project.md, with its repos (#24).
const tagScheme = 2

func (t target) expected() expected {
	e := expected{Docs: map[string]map[string]int{}, Tags: repoTags(t), Scheme: tagScheme, Chains: t.Chains}
	for bank, docs := range t.Docs {
		e.Docs[bank] = map[string]int{}
		for id, text := range docs {
			e.Docs[bank][id] = len(text)
		}
	}
	return e
}

// verify lists every difference between Hindsight's org- banks and e; none means Hindsight matches the release.
func (s *Syncer) verify(ctx context.Context, e expected) ([]string, error) {
	var drift []string
	add := func(format string, a ...any) { drift = append(drift, fmt.Sprintf(format, a...)) }
	if e.Scheme != tagScheme {
		add("the applied release was tagged by a cairn with tag scheme %d; this one uses %d", e.Scheme, tagScheme)
	}

	kbanks, err := s.Hindsight.KnowledgeBanks(ctx)
	if err != nil {
		return nil, err
	}
	for _, bank := range kbanks {
		if _, want := e.Docs[bank]; strings.HasPrefix(bank, Prefix) && !want {
			add("knowledge bank %s is not in the release", bank)
		}
	}
	for _, bank := range sortedKeys(e.Docs) {
		docs, err := s.Hindsight.Documents(ctx, bank)
		if hindsight.IsNotFound(err) {
			add("knowledge bank %s is missing", bank)
			continue
		}
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, d := range docs {
			seen[d.ID] = true
			size, want := e.Docs[bank][d.ID]
			switch {
			case !want:
				add("%s/%s is not in the release", bank, d.ID)
			case d.SizeBytes != size:
				add("%s/%s is %d bytes, the release has %d", bank, d.ID, d.SizeBytes, size)
			case e.Scheme == tagScheme && !sameSet(d.Tags, e.Tags[bank+"/"+d.ID]):
				add("%s/%s is tagged %v, the release has %v", bank, d.ID, d.Tags, e.Tags[bank+"/"+d.ID])
			}
		}
		for _, id := range sortedKeys(e.Docs[bank]) {
			if !seen[id] {
				add("%s/%s is missing", bank, id)
			}
		}
	}

	banks, err := s.Hindsight.Banks(ctx)
	if err != nil {
		return nil, err
	}
	for _, bank := range banks {
		if _, want := e.Chains[bank]; strings.HasPrefix(bank, ChainPrefix) && !want {
			add("chain bank %s is not in the release", bank)
		}
	}
	for _, bank := range sortedKeys(e.Chains) {
		text, ok, err := s.Hindsight.Instructions(ctx, bank)
		switch {
		case err != nil:
			return nil, err
		case !ok:
			add("chain bank %s is missing", bank)
		case text != e.Chains[bank]:
			add("chain bank %s's pinned text differs from the release", bank)
		}
	}
	return drift, nil
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}
