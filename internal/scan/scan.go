// Package scan runs the V9 secret-scan patterns over everything Hindsight stores in the named banks (pilot-ops.md,
// measure 2). It only reads, and it reports where and what kind, never the matched value.
package scan

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/secretscan"
)

// Hit is one candidate: a label on one line of one fact or document. It never carries the value.
type Hit struct {
	Kind  string `json:"kind"` // fact | document
	ID    string `json:"id"`
	Line  int    `json:"line"`
	Label string `json:"label"`
}

// Bank is one bank's result.
type Bank struct {
	Bank      string `json:"bank"`
	Facts     int    `json:"facts"`
	Documents int    `json:"documents"`
	Hits      []Hit  `json:"hits"`
}

// Report is one scan.
type Report struct {
	At    time.Time `json:"at"`
	Banks []Bank    `json:"banks"`
}

// Banks is the default set: the personal bank and every memory or knowledge bank whose id starts with org-.
func Banks(ctx context.Context, c *hindsight.Client, personal string) ([]string, error) {
	mem, err := c.Banks(ctx)
	if err != nil {
		return nil, err
	}
	kb, err := c.KnowledgeBanks(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{personal}
	for _, b := range slices.Concat(mem, kb) {
		if strings.HasPrefix(b, "org-") && !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	slices.Sort(out[1:])
	return out, nil
}

// Run scans every fact and stored document of each bank, which may be a memory bank, a knowledge bank or both.
// A bank that is neither is an error.
func Run(ctx context.Context, c *hindsight.Client, banks []string, now time.Time) (Report, error) {
	mem, err := c.Banks(ctx)
	if err != nil {
		return Report{}, err
	}
	kb, err := c.KnowledgeBanks(ctx)
	if err != nil {
		return Report{}, err
	}
	r := Report{At: now}
	for _, name := range banks {
		b := Bank{Bank: name}
		isMem, isKB := slices.Contains(mem, name), slices.Contains(kb, name)
		if !isMem && !isKB {
			return r, fmt.Errorf("%s: no such bank", name)
		}
		if isMem {
			facts, err := c.Facts(ctx, name)
			if err != nil {
				return r, fmt.Errorf("%s: %w", name, err)
			}
			docs, err := c.MemoryDocuments(ctx, name)
			if err != nil {
				return r, fmt.Errorf("%s: %w", name, err)
			}
			b.Facts, b.Documents = len(facts), len(docs)
			b.Hits = append(b.Hits, scan("fact", facts)...)
			b.Hits = append(b.Hits, scan("document", docs)...)
		}
		if isKB {
			list, err := c.Documents(ctx, name)
			if err != nil {
				return r, fmt.Errorf("%s: %w", name, err)
			}
			docs := make([]hindsight.Text, 0, len(list))
			for _, d := range list {
				text, err := c.DocumentText(ctx, name, d.ID)
				if err != nil {
					return r, fmt.Errorf("%s: %w", name, err)
				}
				docs = append(docs, hindsight.Text{ID: d.ID, Text: text})
			}
			b.Documents += len(docs)
			b.Hits = append(b.Hits, scan("document", docs)...)
		}
		r.Banks = append(r.Banks, b)
	}
	return r, nil
}

func scan(kind string, texts []hindsight.Text) []Hit {
	var hits []Hit
	for _, t := range texts {
		for _, h := range secretscan.Scan(t.Text) {
			hits = append(hits, Hit{Kind: kind, ID: t.ID, Line: h.Line, Label: h.Label})
		}
	}
	return hits
}

// Key identifies a hit across scans, for the reviewed list.
func Key(bank string, h Hit) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s", bank, h.Kind, h.ID, h.Line, h.Label)
}

// Keys are the report's hits as keys.
func (r Report) Keys() []string {
	var out []string
	for _, b := range r.Banks {
		for _, h := range b.Hits {
			out = append(out, Key(b.Bank, h))
		}
	}
	return out
}

// Unreviewed counts the hits whose key is not in reviewed.
func (r Report) Unreviewed(reviewed []string) int {
	n := 0
	for _, k := range r.Keys() {
		if !slices.Contains(reviewed, k) {
			n++
		}
	}
	return n
}

// Hits counts every bank's hits.
func (r Report) Hits() int {
	n := 0
	for _, b := range r.Banks {
		n += len(b.Hits)
	}
	return n
}

// Summary is the report's one log line.
func (r Report) Summary() string {
	facts, docs := 0, 0
	for _, b := range r.Banks {
		facts += b.Facts
		docs += b.Documents
	}
	return fmt.Sprintf("%d banks, %d facts, %d documents, %d hits", len(r.Banks), facts, docs, r.Hits())
}

// String is the full report: a line per bank, then a line per hit.
func (r Report) String() string {
	var s strings.Builder
	for _, b := range r.Banks {
		fmt.Fprintf(&s, "%s: %d facts, %d documents, %d hits\n", b.Bank, b.Facts, b.Documents, len(b.Hits))
		for _, h := range b.Hits {
			fmt.Fprintf(&s, "  %s %s %s line %d\n", h.Label, h.Kind, h.ID, h.Line)
		}
	}
	fmt.Fprintf(&s, "scan: %s\n", r.Summary())
	return s.String()
}
