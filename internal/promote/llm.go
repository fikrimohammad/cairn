package promote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// LLM answers a prompt with JSON matching schema, decoded into out.
type LLM interface {
	JSON(ctx context.Context, system, user string, schema map[string]any, out any) error
}

// OpenAI is an OpenAI-compatible chat completions client with structured output: OpenCode Go in the stack
// (https://opencode.ai/inference/go/openai/v1, which needs an x-opencode-session header). Errors never carry Key.
type OpenAI struct {
	BaseURL string
	Key     string
	Model   string
	Headers map[string]string
	HTTP    *http.Client // nil: a 5-minute timeout
}

// JSON sends one chat completion whose reply must match schema (strict) and decodes it into out.
func (c *OpenAI) JSON(ctx context.Context, system, user string, schema map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{
		"model":      c.Model,
		"max_tokens": 16000,
		"messages":   []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}},
		"response_format": map[string]any{"type": "json_schema",
			"json_schema": map[string]any{"name": "reply", "strict": true, "schema": schema}},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("llm: %s", strings.ReplaceAll(err.Error(), c.Key, "[redacted]"))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("llm: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	var r struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return fmt.Errorf("llm: decode: %w", err)
	}
	if len(r.Choices) == 0 || r.Choices[0].FinishReason != "stop" {
		return fmt.Errorf("llm: no complete answer (%d choices)", len(r.Choices))
	}
	if err := json.Unmarshal([]byte(r.Choices[0].Message.Content), out); err != nil {
		return fmt.Errorf("llm: the answer is not the requested JSON: %w", err)
	}
	return nil
}
