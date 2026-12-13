// Package hindsight is a small client for the Hindsight REST endpoints cairn uses: knowledge banks and their
// documents, memory banks' MCP server instructions, and (for promotion) mental models, retain and pending work. It never logs, and its errors never carry request headers
// or the API key.
package hindsight

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client calls one Hindsight server with one tenant key.
type Client struct {
	base string
	key  string
	http *http.Client
}

// New returns a client for baseURL (for example http://hindsight:8888). A nil hc uses a client with a 5-minute
// timeout: a synchronous ingest returns only once every document is searchable.
func New(baseURL, key string, hc *http.Client) *Client {
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), key: key, http: hc}
}

// StatusError is a non-2xx answer. Body is the start of the response body, never the request.
type StatusError struct {
	Op     string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("hindsight %s: HTTP %d: %s", e.Op, e.Status, e.Body)
}

// IsNotFound reports whether err is a 404 from Hindsight.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

// Document is a knowledge-bank document as listed by Hindsight.
type Document struct {
	ID        string   `json:"document_id"`
	SizeBytes int      `json:"size_bytes"`
	Status    string   `json:"status"`
	Tags      []string `json:"tags"`
}

// IngestItem is one text document to ingest.
type IngestItem struct {
	DocumentID string   `json:"document_id"`
	Filename   string   `json:"filename"`
	Text       string   `json:"text"`
	Tags       []string `json:"tags,omitempty"`
}

// IngestResult lists the ingested documents and those Hindsight found identical to what it stores.
type IngestResult struct {
	DocumentIDs []string `json:"document_ids"`
	Unchanged   []string `json:"unchanged_document_ids"`
}

// Health checks that the server answers.
func (c *Client) Health(ctx context.Context) error {
	return c.do(ctx, "health", http.MethodGet, "/health", nil, nil)
}

// KnowledgeBanks lists every knowledge bank id.
func (c *Client) KnowledgeBanks(ctx context.Context) ([]string, error) {
	return c.listIDs(ctx, "list knowledge banks", "/v1/default/knowledge-banks", 1000)
}

// CreateKnowledgeBank creates a knowledge bank; creating one that exists succeeds.
func (c *Client) CreateKnowledgeBank(ctx context.Context, bank string) error {
	return c.do(ctx, "create knowledge bank", http.MethodPost, "/v1/default/knowledge-banks",
		map[string]string{"bank_id": bank}, nil)
}

// DeleteKnowledgeBank deletes a knowledge bank and every document in it.
func (c *Client) DeleteKnowledgeBank(ctx context.Context, bank string) error {
	return c.do(ctx, "delete knowledge bank", http.MethodDelete, "/v1/default/knowledge-banks/"+url.PathEscape(bank), nil, nil)
}

// Documents lists every document in a knowledge bank.
func (c *Client) Documents(ctx context.Context, bank string) ([]Document, error) {
	path := "/v1/default/knowledge-banks/" + url.PathEscape(bank) + "/documents"
	var out []Document
	for {
		var page struct {
			Documents []Document `json:"documents"`
			Total     int        `json:"total"`
		}
		q := "?limit=500&offset=" + strconv.Itoa(len(out))
		if err := c.do(ctx, "list documents", http.MethodGet, path+q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Documents...)
		if len(page.Documents) == 0 || len(out) >= page.Total {
			return out, nil
		}
	}
}

// Ingest ingests text documents synchronously: it returns once every document is searchable. A document identical
// to the stored one is reported in Unchanged and not processed again.
func (c *Client) Ingest(ctx context.Context, bank string, items []IngestItem) (IngestResult, error) {
	var r IngestResult
	err := c.do(ctx, "ingest", http.MethodPost, "/v1/default/knowledge-banks/"+url.PathEscape(bank)+"/ingest",
		map[string]any{"items": items, "async": false}, &r)
	return r, err
}

// DeleteDocument deletes one document from a knowledge bank.
func (c *Client) DeleteDocument(ctx context.Context, bank, id string) error {
	return c.do(ctx, "delete document", http.MethodDelete,
		"/v1/default/knowledge-banks/"+url.PathEscape(bank)+"/documents/"+url.PathEscape(id), nil, nil)
}

// Banks lists every memory bank id.
func (c *Client) Banks(ctx context.Context) ([]string, error) {
	return c.listIDs(ctx, "list banks", "/v1/default/banks", 1000)
}

// Instructions returns a memory bank's MCP server instructions; ok is false when the bank doesn't exist.
func (c *Client) Instructions(ctx context.Context, bank string) (text string, ok bool, err error) {
	var r struct {
		Config struct {
			Instructions *string `json:"mcp_server_instructions"`
		} `json:"config"`
	}
	err = c.do(ctx, "get bank config", http.MethodGet, "/v1/default/banks/"+url.PathEscape(bank)+"/config", nil, &r)
	if IsNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if r.Config.Instructions != nil {
		text = *r.Config.Instructions
	}
	return text, true, nil
}

// SetInstructions sets a memory bank's MCP server instructions, creating the bank if it is missing.
func (c *Client) SetInstructions(ctx context.Context, bank, text string) error {
	return c.do(ctx, "set bank instructions", http.MethodPatch, "/v1/default/banks/"+url.PathEscape(bank)+"/config",
		map[string]any{"updates": map[string]string{"mcp_server_instructions": text}}, nil)
}

// DeleteBank deletes a memory bank and everything in it.
func (c *Client) DeleteBank(ctx context.Context, bank string) error {
	return c.do(ctx, "delete bank", http.MethodDelete, "/v1/default/banks/"+url.PathEscape(bank), nil, nil)
}

// MentalModel is a memory bank's mental model: a reflect over the bank's memories, limited to Tags when set.
type MentalModel struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	SourceQuery string   `json:"source_query"`
	Tags        []string `json:"tags,omitempty"`
	Content     string   `json:"content,omitempty"`
}

// MentalModel returns a bank's mental model; ok is false when it doesn't exist.
func (c *Client) MentalModel(ctx context.Context, bank, id string) (m MentalModel, ok bool, err error) {
	err = c.do(ctx, "get mental model", http.MethodGet, mentalModels(bank)+"/"+url.PathEscape(id), nil, &m)
	if IsNotFound(err) {
		return MentalModel{}, false, nil
	}
	return m, err == nil, err
}

// CreateMentalModel starts building a mental model and returns the operation that builds it.
func (c *Client) CreateMentalModel(ctx context.Context, bank string, m MentalModel) (operation string, err error) {
	var r struct {
		Operation string `json:"operation_id"`
	}
	m.Content = ""
	err = c.do(ctx, "create mental model", http.MethodPost, mentalModels(bank), m, &r)
	return r.Operation, err
}

// RefreshMentalModel starts re-running a mental model's query and returns the operation that runs it.
func (c *Client) RefreshMentalModel(ctx context.Context, bank, id string) (operation string, err error) {
	var r struct {
		Operation string `json:"operation_id"`
	}
	err = c.do(ctx, "refresh mental model", http.MethodPost, mentalModels(bank)+"/"+url.PathEscape(id)+"/refresh", nil, &r)
	return r.Operation, err
}

// Operation returns an async operation's status (pending, processing, completed, failed or cancelled) and its
// error message, if any.
func (c *Client) Operation(ctx context.Context, bank, id string) (status, message string, err error) {
	var r struct {
		Status  string  `json:"status"`
		Message *string `json:"error_message"`
	}
	err = c.do(ctx, "get operation", http.MethodGet, "/v1/default/banks/"+url.PathEscape(bank)+"/operations/"+url.PathEscape(id), nil, &r)
	if r.Message != nil {
		message = *r.Message
	}
	return r.Status, message, err
}

// Memory is one item to retain into a memory bank. A DocumentID already in the bank is replaced.
type Memory struct {
	Content    string    `json:"content"`
	Context    string    `json:"context"`
	DocumentID string    `json:"document_id"`
	Tags       []string  `json:"tags"`
	Timestamp  time.Time `json:"timestamp"`
}

// Retain stores memories synchronously: it returns once they are extracted (consolidation may still be pending).
func (c *Client) Retain(ctx context.Context, bank string, items []Memory) error {
	return c.do(ctx, "retain", http.MethodPost, "/v1/default/banks/"+url.PathEscape(bank)+"/memories",
		map[string]any{"items": items, "async": false}, nil)
}

// Pending returns how many operations and consolidations a memory bank still has to run.
func (c *Client) Pending(ctx context.Context, bank string) (int, error) {
	var r struct {
		Operations    int `json:"pending_operations"`
		Consolidation int `json:"pending_consolidation"`
	}
	err := c.do(ctx, "get bank stats", http.MethodGet, "/v1/default/banks/"+url.PathEscape(bank)+"/stats", nil, &r)
	return r.Operations + r.Consolidation, err
}

// Text is one stored text: a fact or a document.
type Text struct {
	ID   string
	Text string
}

// Facts lists every fact of a memory bank, each as its text and, on the next lines, its context.
func (c *Client) Facts(ctx context.Context, bank string) ([]Text, error) {
	var out []Text
	for {
		var page struct {
			Items []struct {
				ID      string `json:"id"`
				Text    string `json:"text"`
				Context string `json:"context"`
			} `json:"items"`
			Total int `json:"total"`
		}
		q := "?limit=500&offset=" + strconv.Itoa(len(out))
		if err := c.do(ctx, "list facts", http.MethodGet, "/v1/default/banks/"+url.PathEscape(bank)+"/memories/list"+q, nil, &page); err != nil {
			return nil, err
		}
		for _, it := range page.Items {
			out = append(out, Text{it.ID, strings.TrimSuffix(it.Text+"\n"+it.Context, "\n")})
		}
		if len(page.Items) == 0 || len(out) >= page.Total {
			return out, nil
		}
	}
}

// MemoryDocuments returns every document a memory bank stores, with its original text.
func (c *Client) MemoryDocuments(ctx context.Context, bank string) ([]Text, error) {
	path := "/v1/default/banks/" + url.PathEscape(bank) + "/documents"
	var ids []string
	for {
		var page struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			Total int `json:"total"`
		}
		if err := c.do(ctx, "list documents", http.MethodGet, path+"?limit=500&offset="+strconv.Itoa(len(ids)), nil, &page); err != nil {
			return nil, err
		}
		for _, it := range page.Items {
			ids = append(ids, it.ID)
		}
		if len(page.Items) == 0 || len(ids) >= page.Total {
			break
		}
	}
	out := make([]Text, 0, len(ids))
	for _, id := range ids {
		var d struct {
			Text string `json:"original_text"`
		}
		if err := c.do(ctx, "get document", http.MethodGet, path+"/"+url.PathEscape(id), nil, &d); err != nil {
			return nil, err
		}
		out = append(out, Text{id, d.Text})
	}
	return out, nil
}

// DocumentText returns a knowledge-bank document's text: its passages, in order.
func (c *Client) DocumentText(ctx context.Context, bank, id string) (string, error) {
	var d struct {
		Passages []struct {
			Text string `json:"text"`
		} `json:"passages"`
	}
	err := c.do(ctx, "get document", http.MethodGet,
		"/v1/default/knowledge-banks/"+url.PathEscape(bank)+"/documents/"+url.PathEscape(id), nil, &d)
	texts := make([]string, len(d.Passages))
	for i, p := range d.Passages {
		texts[i] = p.Text
	}
	return strings.Join(texts, "\n"), err
}

// listIDs pages through a bank listing ({"banks": [{"bank_id": ...}], "total": n}).
func (c *Client) listIDs(ctx context.Context, op, path string, limit int) ([]string, error) {
	var out []string
	for {
		var page struct {
			Banks []struct {
				ID string `json:"bank_id"`
			} `json:"banks"`
			Total int `json:"total"`
		}
		q := "?limit=" + strconv.Itoa(limit) + "&offset=" + strconv.Itoa(len(out))
		if err := c.do(ctx, op, http.MethodGet, path+q, nil, &page); err != nil {
			return nil, err
		}
		for _, b := range page.Banks {
			out = append(out, b.ID)
		}
		if len(page.Banks) == 0 || len(out) >= page.Total {
			return out, nil
		}
	}
}

// do sends one request and decodes a 2xx JSON answer into out (when out is non-nil).
func (c *Client) do(ctx context.Context, op, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("hindsight %s: encode: %w", op, err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return fmt.Errorf("hindsight %s: %w", op, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("hindsight %s: %w", op, redact(err, c.key))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return &StatusError{Op: op, Status: resp.StatusCode, Body: strings.TrimSpace(string(snippet))}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("hindsight %s: decode: %w", op, err)
	}
	return nil
}

func mentalModels(bank string) string {
	return "/v1/default/banks/" + url.PathEscape(bank) + "/mental-models"
}

// redact keeps the key out of transport errors (a URL never carries it, but be certain).
func redact(err error, key string) error {
	if key == "" || !strings.Contains(err.Error(), key) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "[redacted]"))
}
