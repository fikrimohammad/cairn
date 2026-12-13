package releasesync

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/fikrimohammad/cairn/internal/jsonfile"
)

// applied is /cairn/state/applied.json: what the last verified apply installed.
type applied struct {
	Tag       string    `json:"tag"`
	Commit    string    `json:"commit"`
	AppliedAt time.Time `json:"applied_at"`
	Banks     int       `json:"banks"`
	Documents int       `json:"documents"`
	Chains    int       `json:"chains"`
}

// state is /cairn/state/manifest.json: the applied release's expectation, so an up-to-date run verifies without
// downloading anything. It is replaced on each apply; no history is kept.
type state struct {
	Tag      string   `json:"tag"`
	Commit   string   `json:"commit"`
	Expected expected `json:"expected"`
}

// readState returns the recorded release; ok is false when nothing has been applied yet.
func (s *Syncer) readState() (st state, ok bool, err error) {
	data, err := os.ReadFile(filepath.Join(s.StateDir, "manifest.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return state{}, false, nil
	}
	if err != nil {
		return state{}, false, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return state{}, false, fmt.Errorf("manifest.json: %w", err)
	}
	return st, true, nil
}

// record writes manifest.json, then applied.json, each atomically; it runs only after verify passes.
func (s *Syncer) record(t target) error {
	e := t.expected()
	docs := 0
	for _, d := range e.Docs {
		docs += len(d)
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	if err := jsonfile.Write(filepath.Join(s.StateDir, "manifest.json"), state{Tag: t.Tag, Commit: t.Commit, Expected: e}); err != nil {
		return err
	}
	return jsonfile.Write(filepath.Join(s.StateDir, "applied.json"), applied{Tag: t.Tag, Commit: t.Commit,
		AppliedAt: now().UTC(), Banks: len(e.Docs), Documents: docs, Chains: len(e.Chains)})
}
