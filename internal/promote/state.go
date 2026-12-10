package promote

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// State is /cairn/state/promotion.json: what the last promotions exported and opened.
type State struct {
	Exported map[string]string `json:"exported"` // project → hash of the lessons last exported
	Runs     []RunRecord       `json:"runs"`
}

// RunRecord is one published run.
type RunRecord struct {
	Date   string `json:"date"`
	Auto   string `json:"auto,omitempty"`   // the auto PR's URL
	Tag    string `json:"tag,omitempty"`    // the release the auto PR was tagged as
	Expert string `json:"expert,omitempty"` // the expert PR's URL
}

// ReadState reads the record; a missing file is an empty record.
func ReadState(path string) (State, error) {
	var s State
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// WriteState writes the record through a temporary file and a rename.
func WriteState(path string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
