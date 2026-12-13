package scan_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/scan"
)

// Planted values: built from parts so this file never holds one whole, and every one must stay out of the output.
var (
	ghToken = "ghp_" + strings.Repeat("A1b2", 9)
	email   = "jane.doe" + "@" + "example.com"
	phone   = "+62 812" + " 3456 7890"
	awsKey  = "AKIA" + "ABCDEFGHIJKLMNOP"
	pgURL   = "postgres://app:" + "hunter2hunter2" + "@db:5432/app"
)

func TestScan(t *testing.T) {
	hs := hindsight.NewFake("k")
	defer hs.Close()
	c := hindsight.New(hs.URL, "k", nil)
	hs.SetPageSize(2) // every listing pages
	hs.PutMemory("claude-code", "s1", "Rotated the deploy token "+ghToken+" today.")
	hs.PutMemory("claude-code", "s2", "Keep the default buffer at 4 KB.")
	hs.PutMemory("claude-code", "s3", "Line one.\nCall "+phone+" for the on-call.")
	hs.PutMemory("claude-code", "s4", "Look-alikes: ghp_short, user@localhost, version 1.2.3.4, AKIA-not-a-key.")
	if err := c.SetInstructions(t.Context(), "org-inbox-backend", "inbox"); err != nil { // creates the bank
		t.Fatal(err)
	}
	if err := c.Retain(t.Context(), "org-inbox-backend", []hindsight.Memory{{DocumentID: "w50", Content: "Weekly digest.",
		Context: "sent by " + email}}); err != nil {
		t.Fatal(err)
	}
	hs.PutMemory("personal-notes", "n1", "Not scanned by default: "+awsKey)
	hs.PutDocument("org-company", "company/db.md", "# DB\n\n- DB1. Use "+pgURL+" only in tests.")
	hs.PutDocument("other-kb", "x.md", awsKey)

	banks, err := scan.Banks(t.Context(), c, "claude-code")
	if err != nil || !slices.Equal(banks, []string{"claude-code", "org-company", "org-inbox-backend"}) {
		t.Fatalf("Banks() = %v, %v", banks, err)
	}
	r, err := scan.Run(t.Context(), c, banks, time.Date(2026, 12, 14, 6, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range r.Banks {
		for _, h := range b.Hits {
			got = append(got, b.Bank+" "+h.Kind+" "+h.ID+" "+h.Label)
		}
	}
	want := []string{
		"claude-code fact fact-s1 github_token", "claude-code fact fact-s3 phone_international",
		"claude-code document s1 github_token", "claude-code document s3 phone_international",
		"org-company document company/db.md url_credentials",
		"org-inbox-backend fact fact-w50 email_address",
	}
	if !slices.Equal(got, want) {
		t.Errorf("hits:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if b := r.Banks[0]; b.Facts != 4 || b.Documents != 4 {
		t.Errorf("claude-code scanned %d facts and %d documents, want 4 and 4", b.Facts, b.Documents)
	}
	if h := r.Banks[0].Hits[1]; h.Line != 2 {
		t.Errorf("the phone is on line %d, want 2", h.Line)
	}

	data, _ := json.Marshal(r)
	for _, out := range []string{r.String(), r.Summary(), string(data)} {
		for _, v := range []string{ghToken, email, phone, pgURL, "hunter2"} {
			if strings.Contains(out, v) {
				t.Errorf("the output holds a planted value %q", v)
			}
		}
	}
	if !strings.Contains(r.String(), "scan: 3 banks, 5 facts, 6 documents, 6 hits") {
		t.Errorf("report:\n%s", r)
	}

	if _, err := scan.Run(t.Context(), c, []string{"nope"}, time.Now()); err == nil {
		t.Error("a missing bank was scanned")
	}
	for _, call := range hs.Calls() {
		if !strings.HasPrefix(call, "GET ") && !strings.HasPrefix(call, "POST /v1/default/banks/org-inbox-backend/memories") &&
			!strings.HasPrefix(call, "PATCH /v1/default/banks/org-inbox-backend/config") {
			t.Errorf("the scan wrote: %s", call)
		}
	}
}
