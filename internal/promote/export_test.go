package promote_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fikrimohammad/cairn/internal/hindsight"
	"github.com/fikrimohammad/cairn/internal/promote"
)

const key = "tenant-key-for-tests"

// planted is an AWS-shaped key, split so the source never holds it whole.
var planted = "AKIA" + "ABCDEFGHIJKLMNOP"

var projects = []promote.Project{
	{ID: "api", Repos: []string{"owner/api"}},
	{ID: "csv", Repos: []string{"owner/zerocsv"}},
	{ID: "leaky", Repos: []string{"owner/leaky"}},
	{ID: "quiet", Repos: []string{"owner/quiet"}},
	{ID: "norepo"},
}

func setup(t *testing.T) (*hindsight.Fake, *promote.Promoter) {
	t.Helper()
	hs := hindsight.NewFake(key)
	t.Cleanup(hs.Close)
	hs.PutMemory("claude-code", "s1", "API1. Return 404 for a missing order.", "harness:claude-code", "repo:api")
	hs.PutMemory("claude-code", "s2", "CSV1. Stream rows; never load a whole file.", "repo:zerocsv")
	hs.PutMemory("claude-code", "s3", "The deploy key is "+planted+".", "repo:leaky")
	hs.PutMemory("claude-code", "s4", "TOOL1. Lessons about cairn itself.", "repo:cairn")
	return hs, &promote.Promoter{Hindsight: hindsight.New(hs.URL, key, nil), Personal: "claude-code", Team: "backend",
		Poll: time.Millisecond, Timeout: 5 * time.Second, Now: func() time.Time { return time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC) }}
}

func TestExport(t *testing.T) {
	hs, p := setup(t)
	got, err := p.Export(t.Context(), projects, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Text["api"] != "API1. Return 404 for a missing order." || got.Text["csv"] != "CSV1. Stream rows; never load a whole file." || len(got.Text) != 2 {
		t.Errorf("exported = %q, want api and csv, each with only its own repo's lessons", got.Text)
	}
	if !slices.Equal(got.Dropped["leaky"], []string{"aws_access_key"}) || len(got.Dropped) != 1 {
		t.Errorf("dropped = %v, want leaky for aws_access_key", got.Dropped)
	}
	if _, hashed := got.Hashes["leaky"]; hashed {
		t.Error("a dropped export was recorded as promoted")
	}
	if !slices.Equal(got.Empty, []string{"quiet", "norepo"}) {
		t.Errorf("empty = %v, want quiet and norepo", got.Empty)
	}
	if m, ok := hs.MentalModelOf("claude-code", "standing-lessons-csv"); !ok || !slices.Equal(m.Tags, []string{"repo:zerocsv"}) {
		t.Errorf("standing-lessons-csv = %+v, %v; want it tagged repo:zerocsv", m, ok)
	}

	// The next run: unchanged models export nothing; a model whose lessons changed exports again.
	hs.PutMemory("claude-code", "s5", "CSV2. Quote fields that hold the separator.", "repo:zerocsv")
	again, err := p.Export(t.Context(), projects, got.Hashes)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again.Unchanged, []string{"api"}) || len(again.Text) != 1 || !strings.Contains(again.Text["csv"], "CSV2") {
		t.Errorf("second run: unchanged %v, exported %q; want api unchanged and csv exported with CSV2", again.Unchanged, again.Text)
	}

	for _, c := range hs.Calls() {
		write := !strings.HasPrefix(c, "GET ")
		if write && !strings.HasPrefix(c, "POST /v1/default/banks/claude-code/mental-models") {
			t.Errorf("export wrote outside the personal bank's mental models: %s", c)
		}
		if write && strings.Contains(c, "/mental-models/") && !strings.Contains(c, "/mental-models/"+promote.ModelPrefix) {
			t.Errorf("export touched a mental model it doesn't own: %s", c)
		}
	}
	if mems := hs.Memories("claude-code"); len(mems) != 5 {
		t.Errorf("the personal bank's memories changed: %d", len(mems))
	}
}

func TestDigest(t *testing.T) {
	hs, p := setup(t)
	exp, err := p.Export(t.Context(), projects, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := p.Digest(t.Context(), exp.Text)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(digest, "API1.") || !strings.Contains(digest, "CSV1.") {
		t.Errorf("digest lacks an export:\n%s", digest)
	}
	mems := hs.Memories("org-inbox-backend")
	csv, ok := mems["csv-2026-W49"]
	if len(mems) != 2 || !ok || !slices.Equal(csv.Tags, []string{"project:csv"}) || !strings.HasPrefix(csv.Content, "Standing lessons exported from project:csv (week 2026-W49)") {
		t.Errorf("inbox = %+v, want one document per project for the week, tagged project:<id>", mems)
	}
	for id, m := range mems {
		if strings.Contains(m.Content, planted) || strings.Contains(m.Content, "TOOL1") {
			t.Errorf("inbox document %s holds what must not leave the personal bank: %q", id, m.Content)
		}
	}
	if _, err := p.Digest(t.Context(), exp.Text); err != nil || len(hs.Memories("org-inbox-backend")) != 2 {
		t.Errorf("a rerun in the same week added documents (%d) or failed: %v", len(hs.Memories("org-inbox-backend")), err)
	}
}
