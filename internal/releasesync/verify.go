package releasesync

import (
	"context"
	"fmt"
	"strings"

	"github.com/fikrimohammad/cairn/internal/hindsight"
)

// expected is what verify compares Hindsight with. Hindsight returns no document text to hash, so documents are
// compared by id and size.
type expected struct {
	Docs   map[string]map[string]int `json:"docs"`   // knowledge bank → document id → UTF-8 byte length
	Chains map[string]string         `json:"chains"` // chain bank → pinned text
}

func (t target) expected() expected {
	e := expected{Docs: map[string]map[string]int{}, Chains: t.Chains}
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
