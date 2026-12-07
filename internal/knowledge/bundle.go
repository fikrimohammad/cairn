package knowledge

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// BundleFormat is the version of the bundle layout; release-sync refuses any other.
const BundleFormat = 1

// TagPattern is the shape of a release tag: vYYYY.MM.DD, optionally .N.
var TagPattern = regexp.MustCompile(`^v\d{4}\.\d{2}\.\d{2}(\.\d+)?$`)

// Manifest describes a release bundle. It is the contract between `cairn bundle` and `cairn sync`.
type Manifest struct {
	Format int                 `json:"format"`
	Tag    string              `json:"tag"`
	Commit string              `json:"commit"`
	Banks  map[string][]string `json:"banks"`  // knowledge bank → document ids
	Chains map[string]string   `json:"chains"` // chain bank → path of its text in the bundle
	SHA256 map[string]string   `json:"sha256"` // every bundle file except manifest.json → hex digest
}

// DocID encodes a repo path as a knowledge-bank document id: Hindsight's REST routes can't address ids with "/".
func DocID(path string) string { return strings.ReplaceAll(path, "/", "__") }

// BankFor returns the knowledge bank a document belongs to, or "" when it is never bundled.
func BankFor(d Doc) string {
	switch d.Folder {
	case Company:
		return "org-company"
	case Team:
		return "org-team-" + strings.TrimPrefix(d.Scope, "team:")
	case Project:
		return "org-project-" + strings.TrimPrefix(d.Scope, "project:")
	case Decision:
		return "org-decisions"
	}
	return "" // proposals and files outside the knowledge folders
}

// ChainBank is the memory bank holding a project's pinned chain as MCP server instructions.
func ChainBank(project string) string { return "org-chain-" + project }

// Bundle builds the release tarball for tag. The same tree, tag and commit always give byte-identical output.
func (t *Tree) Bundle(tag, commit string) ([]byte, Manifest, error) {
	if !TagPattern.MatchString(tag) {
		return nil, Manifest{}, fmt.Errorf("tag %q must look like v2026.12.04 or v2026.12.04.1", tag)
	}
	m := Manifest{Format: BundleFormat, Tag: tag, Commit: commit, Banks: map[string][]string{}, Chains: map[string]string{},
		SHA256: map[string]string{}}
	files := map[string][]byte{}
	for _, d := range t.Docs {
		bank := BankFor(d)
		if bank == "" {
			continue
		}
		id := DocID(d.Path)
		m.Banks[bank] = append(m.Banks[bank], id)
		files["banks/"+bank+"/"+id] = []byte(d.Source)
	}
	for bank := range m.Banks {
		sort.Strings(m.Banks[bank])
	}
	for project, text := range t.Chains(tag) {
		p := "chains/" + project + ".md"
		m.Chains[ChainBank(project)] = p
		files[p] = []byte(text)
	}
	for p, data := range files {
		sum := sha256.Sum256(data)
		m.SHA256[p] = hex.EncodeToString(sum[:])
	}
	manifest, err := json.MarshalIndent(m, "", "  ") // encoding/json sorts map keys
	if err != nil {
		return nil, Manifest{}, err
	}
	files["manifest.json"] = append(manifest, '\n')
	data, err := tarGz(files)
	return data, m, err
}

// tarGz writes files in path order with fixed metadata, so the archive depends only on the content.
func tarGz(files map[string][]byte) ([]byte, error) {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	gz.ModTime = time.Unix(0, 0)
	tw := tar.NewWriter(gz)
	for _, p := range paths {
		hdr := &tar.Header{Name: p, Mode: 0o644, Size: int64(len(files[p])), ModTime: time.Unix(0, 0), Typeflag: tar.TypeReg,
			Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(files[p]); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
