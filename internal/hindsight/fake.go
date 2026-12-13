package hindsight

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Fake is an in-memory Hindsight for tests: the endpoints Client uses, with the behaviour observed on Hindsight
// 1.3.0 (creating an existing knowledge bank succeeds, an identical ingest is reported unchanged, size_bytes is the
// UTF-8 length of the text, a PATCH of a missing memory bank's config creates it, missing things are 404, creating an
// existing mental model is 409). A mental model's content is built at once: the bank's memories that carry one of
// its tags (every memory when it has none), in document id order, one per line; its operation is completed.
type Fake struct {
	URL string

	srv      *httptest.Server
	key      string
	pageSize int

	mu     sync.Mutex
	kb     map[string]map[string]string       // knowledge bank → document id → text
	tags   map[string][]string                // "knowledge bank/document id" → tags
	mem    map[string]*string                 // memory bank → MCP server instructions (nil: none set)
	mems   map[string]map[string]Memory       // memory bank → document id → memory
	models map[string]map[string]*MentalModel // memory bank → mental model id → model
	ops    map[string]string                  // operation id → bank
	calls  []string
	fail   map[string]int // "METHOD /path" prefix → status to answer instead
}

// NewFake starts a fake that accepts only key. Close it when done.
func NewFake(key string) *Fake {
	f := &Fake{key: key, pageSize: 0, kb: map[string]map[string]string{}, tags: map[string][]string{}, mem: map[string]*string{}, fail: map[string]int{},
		mems: map[string]map[string]Memory{}, models: map[string]map[string]*MentalModel{}, ops: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	f.URL = f.srv.URL
	return f
}

// Close stops the server.
func (f *Fake) Close() { f.srv.Close() }

// SetPageSize caps every listing's page size, to exercise paging.
func (f *Fake) SetPageSize(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pageSize = n
}

// FailOn answers status to every request whose "METHOD /path" starts with prefix, until cleared with status 0.
func (f *Fake) FailOn(prefix string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if status == 0 {
		delete(f.fail, prefix)
		return
	}
	f.fail[prefix] = status
}

// PutMemory stores a memory directly in a memory bank (creating the bank), as if a session had retained it.
func (f *Fake) PutMemory(bank, documentID, content string, tags ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.memExists(bank) {
		f.mem[bank] = nil
	}
	if f.mems[bank] == nil {
		f.mems[bank] = map[string]Memory{}
	}
	f.mems[bank][documentID] = Memory{Content: content, DocumentID: documentID, Tags: tags}
}

// Memories returns a memory bank's memories by document id.
func (f *Fake) Memories(bank string) map[string]Memory {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.mems[bank])
}

// MentalModelOf returns a bank's mental model as the fake holds it.
func (f *Fake) MentalModelOf(bank, id string) (MentalModel, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.models[bank][id]
	if !ok {
		return MentalModel{}, false
	}
	return *m, true
}

// PutDocument stores a document directly, as if someone had ingested it by hand.
func (f *Fake) PutDocument(bank, id, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kb[bank] == nil {
		f.kb[bank] = map[string]string{}
	}
	f.kb[bank][id] = text
}

// Tags returns a knowledge-bank document's tags.
func (f *Fake) Tags(bank, id string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.tags[bank+"/"+id])
}

// SetTags replaces a knowledge-bank document's tags, as if someone had changed them by hand.
func (f *Fake) SetTags(bank, id string, tags []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tags[bank+"/"+id] = tags
}

// Document returns a stored document's text.
func (f *Fake) Document(bank, id string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.kb[bank][id]
	return t, ok
}

// DocumentIDs returns a knowledge bank's document ids, sorted; nil when the bank doesn't exist.
func (f *Fake) DocumentIDs(bank string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	docs, ok := f.kb[bank]
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(docs))
	for id := range docs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// PutInstructions sets a memory bank's instructions directly, creating the bank.
func (f *Fake) PutInstructions(bank, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mem[bank] = &text
}

// InstructionsOf returns a memory bank's instructions; ok is false when the bank doesn't exist.
func (f *Fake) InstructionsOf(bank string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.mem[bank]
	if !ok || p == nil {
		return "", ok
	}
	return *p, true
}

// KnowledgeBankIDs returns every knowledge bank id, sorted.
func (f *Fake) KnowledgeBankIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return sortedKeys(f.kb)
}

// BankIDs returns every memory bank id, sorted.
func (f *Fake) BankIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return sortedKeys(f.mem)
}

// Calls returns every request received as "METHOD /path", in order.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// ResetCalls forgets the recorded requests.
func (f *Fake) ResetCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := r.Method + " " + r.URL.Path
	f.calls = append(f.calls, call)
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "invalid API key"})
		return
	}
	for prefix, status := range f.fail {
		if strings.HasPrefix(call, prefix) {
			writeJSON(w, status, map[string]string{"detail": "injected failure"})
			return
		}
	}
	seg := segments(r.URL.EscapedPath())
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/health":
		writeJSON(w, http.StatusOK, map[string]string{"status": "healthy"})
	case len(seg) >= 3 && seg[0] == "v1" && seg[1] == "default" && seg[2] == "knowledge-banks":
		f.knowledge(w, r, seg[3:])
	case len(seg) >= 3 && seg[0] == "v1" && seg[1] == "default" && seg[2] == "banks":
		f.memory(w, r, seg[3:])
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Not Found"})
	}
}

func (f *Fake) knowledge(w http.ResponseWriter, r *http.Request, seg []string) {
	switch {
	case len(seg) == 0 && r.Method == http.MethodPost:
		var in struct {
			ID string `json:"bank_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if f.kb[in.ID] == nil {
			f.kb[in.ID] = map[string]string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"bank_id": in.ID})
	case len(seg) == 0 && r.Method == http.MethodGet:
		f.listBanks(w, r, sortedKeys(f.kb))
	case f.kb[seg[0]] == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "knowledge bank '" + seg[0] + "' not found"})
	case len(seg) == 1 && r.Method == http.MethodDelete:
		delete(f.kb, seg[0])
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	case len(seg) == 2 && seg[1] == "documents" && r.Method == http.MethodGet:
		docs := f.kb[seg[0]]
		var ids []string
		for _, id := range sortedKeys(docs) { // ?tags=: any of them, as Hindsight's "tags && $n"
			if want := r.URL.Query()["tags"]; len(want) == 0 || slices.ContainsFunc(want, func(t string) bool {
				return slices.Contains(f.tags[seg[0]+"/"+id], t)
			}) {
				ids = append(ids, id)
			}
		}
		lo, hi := f.page(r, len(ids), 500)
		list := make([]map[string]any, 0, hi-lo)
		for _, id := range ids[lo:hi] {
			list = append(list, map[string]any{"document_id": id, "size_bytes": len(docs[id]), "status": "ready",
				"tags": f.tags[seg[0]+"/"+id]})
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": list, "total": len(ids)})
	case len(seg) == 3 && seg[1] == "documents" && r.Method == http.MethodGet:
		text, ok := f.kb[seg[0]][seg[2]]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"detail": "document '" + seg[2] + "' not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"document_id": seg[2], "passages": []map[string]any{{"index": 0, "text": text}}})
	case len(seg) == 3 && seg[1] == "documents" && r.Method == http.MethodDelete:
		if _, ok := f.kb[seg[0]][seg[2]]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"detail": "document '" + seg[2] + "' not found"})
			return
		}
		delete(f.kb[seg[0]], seg[2])
		writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
	case len(seg) == 2 && seg[1] == "ingest" && r.Method == http.MethodPost:
		var in struct {
			Items []IngestItem `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": "bad body"})
			return
		}
		var out IngestResult
		for _, it := range in.Items {
			// Unchanged only when the text and the set of tags are both the same, as Hindsight 1.3.0.
			k := seg[0] + "/" + it.DocumentID
			if old, ok := f.kb[seg[0]][it.DocumentID]; ok && old == it.Text && sameSet(f.tags[k], it.Tags) {
				out.Unchanged = append(out.Unchanged, it.DocumentID)
			}
			f.kb[seg[0]][it.DocumentID] = it.Text
			f.tags[k] = it.Tags
			out.DocumentIDs = append(out.DocumentIDs, it.DocumentID)
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Not Found"})
	}
}

func (f *Fake) memory(w http.ResponseWriter, r *http.Request, seg []string) {
	switch {
	case len(seg) == 0 && r.Method == http.MethodGet:
		f.listBanks(w, r, sortedKeys(f.mem))
	case len(seg) == 2 && seg[1] == "config" && r.Method == http.MethodPatch:
		var in struct {
			Updates map[string]string `json:"updates"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if v, ok := in.Updates["mcp_server_instructions"]; ok {
			f.mem[seg[0]] = &v
		} else if _, exists := f.mem[seg[0]]; !exists {
			f.mem[seg[0]] = nil
		}
		writeJSON(w, http.StatusOK, f.config(seg[0]))
	case len(seg) >= 1 && !f.memExists(seg[0]):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Bank '" + seg[0] + "' not found"})
	case len(seg) == 2 && seg[1] == "config" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.config(seg[0]))
	case len(seg) == 1 && r.Method == http.MethodDelete:
		delete(f.mem, seg[0])
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
	case len(seg) == 2 && seg[1] == "memories" && r.Method == http.MethodPost:
		var in struct {
			Items []Memory `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if f.mems[seg[0]] == nil {
			f.mems[seg[0]] = map[string]Memory{}
		}
		for _, m := range in.Items {
			f.mems[seg[0]][m.DocumentID] = m
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "bank_id": seg[0], "items_count": len(in.Items), "async": false})
	case len(seg) == 3 && seg[1] == "memories" && seg[2] == "list" && r.Method == http.MethodGet:
		ids := sortedKeys(f.mems[seg[0]]) // one fact per memory: fact-<document id>, its content and context
		lo, hi := f.page(r, len(ids), 1000)
		items := make([]map[string]any, 0, hi-lo)
		for _, id := range ids[lo:hi] {
			m := f.mems[seg[0]][id]
			items = append(items, map[string]any{"id": "fact-" + id, "text": m.Content, "context": m.Context})
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(ids)})
	case len(seg) == 2 && seg[1] == "documents" && r.Method == http.MethodGet:
		ids := sortedKeys(f.mems[seg[0]])
		lo, hi := f.page(r, len(ids), 1000)
		items := make([]map[string]any, 0, hi-lo)
		for _, id := range ids[lo:hi] {
			items = append(items, map[string]any{"id": id})
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(ids)})
	case len(seg) == 3 && seg[1] == "documents" && r.Method == http.MethodGet:
		m, ok := f.mems[seg[0]][seg[2]]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"detail": "document '" + seg[2] + "' not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": seg[2], "original_text": m.Content})
	case len(seg) == 2 && seg[1] == "stats" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"bank_id": seg[0], "pending_operations": 0, "pending_consolidation": 0})
	case len(seg) == 2 && seg[1] == "mental-models" && r.Method == http.MethodPost:
		var m MentalModel
		_ = json.NewDecoder(r.Body).Decode(&m)
		if _, ok := f.models[seg[0]][m.ID]; ok {
			writeJSON(w, http.StatusConflict, map[string]string{"detail": "mental model '" + m.ID + "' already exists"})
			return
		}
		if f.models[seg[0]] == nil {
			f.models[seg[0]] = map[string]*MentalModel{}
		}
		f.models[seg[0]][m.ID] = &m
		writeJSON(w, http.StatusOK, map[string]string{"mental_model_id": m.ID, "operation_id": f.reflect(seg[0], &m)})
	case len(seg) >= 3 && seg[1] == "mental-models" && f.models[seg[0]][seg[2]] == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "mental model '" + seg[2] + "' not found"})
	case len(seg) == 3 && seg[1] == "mental-models" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.models[seg[0]][seg[2]])
	case len(seg) == 4 && seg[1] == "mental-models" && seg[3] == "refresh" && r.Method == http.MethodPost:
		writeJSON(w, http.StatusOK, map[string]string{"operation_id": f.reflect(seg[0], f.models[seg[0]][seg[2]]), "status": "queued"})
	case len(seg) == 3 && seg[1] == "operations" && r.Method == http.MethodGet && f.ops[seg[2]] == seg[0]:
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": seg[2], "status": "completed"})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "Not Found"})
	}
}

// reflect builds m's content from the bank's memories and returns a completed operation's id.
func (f *Fake) reflect(bank string, m *MentalModel) string {
	var lines []string
	for _, id := range sortedKeys(f.mems[bank]) {
		mem := f.mems[bank][id]
		if len(m.Tags) == 0 || slices.ContainsFunc(mem.Tags, func(t string) bool { return slices.Contains(m.Tags, t) }) {
			lines = append(lines, mem.Content)
		}
	}
	m.Content = strings.Join(lines, "\n")
	op := "op-" + strconv.Itoa(len(f.ops)+1)
	f.ops[op] = bank
	return op
}

func (f *Fake) memExists(bank string) bool {
	_, ok := f.mem[bank]
	return ok
}

func (f *Fake) config(bank string) map[string]any {
	cfg := map[string]any{}
	if p := f.mem[bank]; p != nil {
		cfg["mcp_server_instructions"] = *p
	}
	return map[string]any{"bank_id": bank, "config": cfg, "overrides": cfg}
}

func (f *Fake) listBanks(w http.ResponseWriter, r *http.Request, ids []string) {
	lo, hi := f.page(r, len(ids), 1000)
	list := make([]map[string]string, 0, hi-lo)
	for _, id := range ids[lo:hi] {
		list = append(list, map[string]string{"bank_id": id})
	}
	writeJSON(w, http.StatusOK, map[string]any{"banks": list, "total": len(ids), "limit": hi - lo, "offset": lo})
}

// page applies limit and offset (and the fake's page size cap) to n items.
func (f *Fake) page(r *http.Request, n, maxLimit int) (lo, hi int) {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit <= 0 || limit > maxLimit {
		limit = maxLimit
	}
	if f.pageSize > 0 && limit > f.pageSize {
		limit = f.pageSize
	}
	lo, _ = strconv.Atoi(r.URL.Query().Get("offset"))
	lo = min(max(lo, 0), n)
	return lo, min(lo+limit, n)
}

func segments(escaped string) []string {
	var out []string
	for s := range strings.SplitSeq(strings.Trim(escaped, "/"), "/") {
		if u, err := url.PathUnescape(s); err == nil {
			out = append(out, u)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}
