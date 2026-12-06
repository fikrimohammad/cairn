package hindsight

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const testKey = "test-tenant-key-0123456789"

func setup(t *testing.T) (*Fake, *Client) {
	t.Helper()
	f := NewFake(testKey)
	t.Cleanup(f.Close)
	return f, New(f.URL, testKey, nil)
}

func TestKnowledgeBankLifecycle(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)

	if err := c.Health(ctx); err != nil {
		t.Fatalf("Health() = %v", err)
	}
	for range 2 { // creating an existing bank succeeds
		if err := c.CreateKnowledgeBank(ctx, "org-company"); err != nil {
			t.Fatalf("CreateKnowledgeBank() = %v", err)
		}
	}
	items := []IngestItem{
		{DocumentID: "company__a.md", Filename: "a.md", Text: "# A — ü\n"},
		{DocumentID: "company__b.md", Filename: "b.md", Text: "# B\n"},
	}
	r, err := c.Ingest(ctx, "org-company", items)
	if err != nil || len(r.DocumentIDs) != 2 || len(r.Unchanged) != 0 {
		t.Fatalf("first Ingest() = %+v, %v; want 2 ingested, 0 unchanged", r, err)
	}
	r, err = c.Ingest(ctx, "org-company", items)
	if err != nil || !slices.Equal(r.Unchanged, []string{"company__a.md", "company__b.md"}) {
		t.Errorf("second Ingest() = %+v, %v; want both unchanged", r, err)
	}

	docs, err := c.Documents(ctx, "org-company")
	if err != nil || len(docs) != 2 {
		t.Fatalf("Documents() = %+v, %v", docs, err)
	}
	if docs[0].ID != "company__a.md" || docs[0].SizeBytes != len("# A — ü\n") {
		t.Errorf("Documents()[0] = %+v, want company__a.md with its UTF-8 byte length %d", docs[0], len("# A — ü\n"))
	}

	if err := c.DeleteDocument(ctx, "org-company", "company__a.md"); err != nil {
		t.Fatalf("DeleteDocument() = %v", err)
	}
	if err := c.DeleteDocument(ctx, "org-company", "company__a.md"); !IsNotFound(err) {
		t.Errorf("DeleteDocument(missing) = %v, want a 404", err)
	}
	if got := f.DocumentIDs("org-company"); !slices.Equal(got, []string{"company__b.md"}) {
		t.Errorf("documents left = %v", got)
	}

	banks, err := c.KnowledgeBanks(ctx)
	if err != nil || !slices.Equal(banks, []string{"org-company"}) {
		t.Errorf("KnowledgeBanks() = %v, %v", banks, err)
	}
	if err := c.DeleteKnowledgeBank(ctx, "org-company"); err != nil {
		t.Fatalf("DeleteKnowledgeBank() = %v", err)
	}
	if _, err := c.Documents(ctx, "org-company"); !IsNotFound(err) {
		t.Errorf("Documents(deleted bank) = %v, want a 404", err)
	}
}

func TestInstructions(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)

	if text, ok, err := c.Instructions(ctx, "org-chain-billing"); err != nil || ok || text != "" {
		t.Fatalf("Instructions(missing) = %q, %v, %v; want not found without an error", text, ok, err)
	}
	if err := c.SetInstructions(ctx, "org-chain-billing", "Pinned — ü"); err != nil {
		t.Fatalf("SetInstructions() = %v", err)
	}
	if text, ok, err := c.Instructions(ctx, "org-chain-billing"); err != nil || !ok || text != "Pinned — ü" {
		t.Errorf("Instructions() = %q, %v, %v", text, ok, err)
	}
	f.PutInstructions("claude-code", "personal")
	banks, err := c.Banks(ctx)
	if err != nil || !slices.Equal(banks, []string{"claude-code", "org-chain-billing"}) {
		t.Errorf("Banks() = %v, %v", banks, err)
	}
	if err := c.DeleteBank(ctx, "org-chain-billing"); err != nil {
		t.Fatalf("DeleteBank() = %v", err)
	}
	if got := f.BankIDs(); !slices.Equal(got, []string{"claude-code"}) {
		t.Errorf("banks left = %v", got)
	}
}

func TestPaging(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)
	f.SetPageSize(2)
	for _, id := range []string{"org-a", "org-b", "org-c", "org-d", "org-e"} {
		f.PutDocument(id, "x.md", "x")
		f.PutDocument("org-a", id+".md", "x")
		f.PutInstructions("org-chain-"+id, "x")
	}
	if banks, err := c.KnowledgeBanks(ctx); err != nil || len(banks) != 5 {
		t.Errorf("KnowledgeBanks() over pages of 2 = %v, %v; want 5", banks, err)
	}
	if docs, err := c.Documents(ctx, "org-a"); err != nil || len(docs) != 6 {
		t.Errorf("Documents() over pages of 2 = %d docs, %v; want 6", len(docs), err)
	}
	if banks, err := c.Banks(ctx); err != nil || len(banks) != 5 {
		t.Errorf("Banks() over pages of 2 = %v, %v; want 5", banks, err)
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)

	wrong := New(f.URL, "wrong-key", nil)
	err := wrong.CreateKnowledgeBank(ctx, "org-company")
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusUnauthorized || se.Op != "create knowledge bank" {
		t.Errorf("wrong key: err = %v, want a 401 StatusError for its op", err)
	}

	f.FailOn("POST /v1/default/knowledge-banks/org-company/ingest", http.StatusInternalServerError)
	_ = c.CreateKnowledgeBank(ctx, "org-company")
	_, err = c.Ingest(ctx, "org-company", []IngestItem{{DocumentID: "a.md", Text: "a"}})
	if !errors.As(err, &se) || se.Status != http.StatusInternalServerError {
		t.Errorf("injected 500: err = %v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Errorf("error leaks the key: %v", err)
	}

	f.Close() // a transport error must not carry the key either
	err = c.Health(ctx)
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Errorf("Health() on a closed server = %v, want an error without the key", err)
	}
}

func TestPathEscaping(t *testing.T) {
	ctx := context.Background()
	f, c := setup(t)
	_ = c.CreateKnowledgeBank(ctx, "org-company")
	if _, err := c.Ingest(ctx, "org-company", []IngestItem{{DocumentID: "company__a b#1.md", Text: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteDocument(ctx, "org-company", "company__a b#1.md"); err != nil {
		t.Errorf("DeleteDocument() with a space and # = %v", err)
	}
	if got := f.DocumentIDs("org-company"); len(got) != 0 {
		t.Errorf("documents left = %v", got)
	}
}
