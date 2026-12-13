package promote_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/promote"
)

// request is the last request an llmServer received.
type request struct {
	body   map[string]any
	header http.Header
}

// llmServer answers every chat completion with reply as the message content and keeps the last request.
func llmServer(t *testing.T, reply, finish string) (*promote.OpenAI, *request) {
	t.Helper()
	last := &request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last.header = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&last.body)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{
			{"finish_reason": finish, "message": map[string]string{"role": "assistant", "content": reply}}}})
	}))
	t.Cleanup(srv.Close)
	return &promote.OpenAI{BaseURL: srv.URL, Key: "llm-key-for-tests", Model: "claude-haiku-5-5",
		Headers: map[string]string{"x-opencode-session": "cairn"}}, last
}

// TestSummarizerContract replays the promotion simulation's recorded v3 summarizer outputs (fictional company,
// converted to the item schema: supporters as projects, conflicts as lists, project_specific renamed
// implementation_detail): 2 real rules in, at most 4 proposals
// out, and the contested support-reference versions kept as separate items.
func TestSummarizerContract(t *testing.T) {
	var proposals []promote.Item
	for _, team := range []string{"notifications", "platform"} {
		reply, err := os.ReadFile("testdata/v3-" + team + ".json")
		if err != nil {
			t.Fatal(err)
		}
		llm, last := llmServer(t, string(reply), "stop")
		docs := []knowledge.Doc{{Path: "company/precedence.md", Source: "- P1. The more specific scope wins."}}
		items, err := promote.Summarize(t.Context(), llm, team, "the "+team+" digest", docs)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if promote.Proposes(it) {
				proposals = append(proposals, it)
			}
		}
		msgs := last.body["messages"].([]any)
		user := msgs[1].(map[string]any)["content"].(string)
		system := msgs[0].(map[string]any)["content"].(string)
		format := last.body["response_format"].(map[string]any)["json_schema"].(map[string]any)
		if !strings.Contains(user, "===== company/precedence.md\n- P1.") || !strings.Contains(user, "the "+team+" digest") ||
			!strings.Contains(system, "the "+team+" team's") || format["strict"] != true || last.body["model"] != "claude-haiku-5-5" ||
			last.header.Get("x-opencode-session") != "cairn" || last.header.Get("Authorization") != "Bearer llm-key-for-tests" {
			t.Errorf("%s request: model %v, strict %v, headers %v\nsystem: %.80s\nuser: %.200s", team, last.body["model"], format["strict"], last.header, system, user)
		}
	}
	var titles []string
	for _, p := range proposals {
		titles = append(titles, p.Title)
	}
	if len(proposals) > 4 {
		t.Errorf("%d proposals, want at most 4: %q", len(proposals), titles)
	}
	for _, real := range []string{"support-reference footer", "notification build vs money movement order"} {
		if !slices.Contains(titles, real) {
			t.Errorf("real rule %q is not proposed: %q", real, titles)
		}
	}
	if !slices.Contains(titles, "support-reference subject") {
		t.Errorf("the subject version was merged away: %q", titles)
	}
	for _, p := range proposals {
		if p.Title == "support-reference subject" {
			if risk, _ := promote.Gate(p); risk != "high" || len(p.ConflictsWith) == 0 {
				t.Errorf("the subject version conflicts with %v and gates %s, want high with its conflicts", p.ConflictsWith, risk)
			}
		}
	}
}

func TestSummarizerRefusals(t *testing.T) {
	for _, tt := range []struct{ name, reply, finish, want string }{
		{"cut off", `{"items": []}`, "length", "no complete answer"},
		{"not JSON", `here are the items`, "stop", "not the requested JSON"},
		{"unknown type", `{"items": [{"type": "maybe"}]}`, "stop", `type "maybe"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			llm, _ := llmServer(t, tt.reply, tt.finish)
			if _, err := promote.Summarize(t.Context(), llm, "backend", "d", nil); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Summarize() error = %v, want %q", err, tt.want)
			}
		})
	}
}
