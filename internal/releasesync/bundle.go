package releasesync

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"testing/fstest"

	"github.com/fikrimohammad/cairn/internal/github"
	"github.com/fikrimohammad/cairn/internal/knowledge"
)

const (
	maxBundle = 64 << 20 // a release bundle is a few hundred KB; refuse anything absurd
	maxFile   = 8 << 20
)

// downloaded is a release's raw assets.
type downloaded struct {
	tarball []byte
	sum     []byte
}

// target is what Hindsight must hold after an apply: every knowledge bank's documents and every chain's text.
type target struct {
	Tag    string
	Commit string
	Docs   map[string]map[string]string // knowledge bank → document id → text
	Chains map[string]string            // chain bank → pinned text
}

func (s *Syncer) download(ctx context.Context, rel github.Release) (downloaded, error) {
	name := "bundle-" + rel.Tag + ".tar.gz"
	var d downloaded
	for _, want := range []struct {
		name string
		dst  *[]byte
	}{{name, &d.tarball}, {name + ".sha256", &d.sum}} {
		a, ok := rel.Asset(want.name)
		if !ok {
			return d, fmt.Errorf("release %s has no asset %s", rel.Tag, want.name)
		}
		var buf bytes.Buffer
		if err := s.GitHub.Download(ctx, a, &buf, maxBundle); err != nil {
			return d, err
		}
		*want.dst = buf.Bytes()
	}
	return d, nil
}

// check verifies the tarball against its .sha256, unpacks it, verifies every file against the manifest, and
// refuses any bank outside the org- prefix. Nothing reaches Hindsight before it passes.
func check(d downloaded, tag string) (target, error) {
	fields := strings.Fields(string(d.sum))
	if len(fields) == 0 {
		return target{}, errors.New("empty .sha256 file")
	}
	got := sha256.Sum256(d.tarball)
	if hex.EncodeToString(got[:]) != fields[0] {
		return target{}, errors.New("bundle checksum does not match its .sha256")
	}
	files, err := untar(d.tarball)
	if err != nil {
		return target{}, err
	}
	var m knowledge.Manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		return target{}, fmt.Errorf("manifest.json: %w", err)
	}
	if m.Format != knowledge.BundleFormat {
		return target{}, fmt.Errorf("bundle format %d, this cairn reads format %d", m.Format, knowledge.BundleFormat)
	}
	if m.Tag != tag {
		return target{}, fmt.Errorf("manifest is for %s, the release is %s", m.Tag, tag)
	}
	for p := range files {
		if p != "manifest.json" && m.SHA256[p] == "" {
			return target{}, fmt.Errorf("%s is in the bundle but not in the manifest", p)
		}
	}
	for p, want := range m.SHA256 {
		data, ok := files[p]
		if !ok {
			return target{}, fmt.Errorf("%s is in the manifest but not in the bundle", p)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != want {
			return target{}, fmt.Errorf("%s does not match its manifest checksum", p)
		}
	}
	t := target{Tag: m.Tag, Commit: m.Commit, Docs: map[string]map[string]string{}, Chains: map[string]string{}}
	for bank, ids := range m.Banks {
		if !strings.HasPrefix(bank, Prefix) || strings.HasPrefix(bank, ChainPrefix) {
			return target{}, fmt.Errorf("knowledge bank %q is outside the %s prefix (or uses %s)", bank, Prefix, ChainPrefix)
		}
		t.Docs[bank] = map[string]string{}
		for _, id := range ids {
			data, ok := files["banks/"+bank+"/"+id]
			if !ok {
				return target{}, fmt.Errorf("document %s/%s is listed but missing", bank, id)
			}
			t.Docs[bank][id] = string(data)
		}
	}
	for bank, p := range m.Chains {
		if !strings.HasPrefix(bank, ChainPrefix) {
			return target{}, fmt.Errorf("chain bank %q is outside the %s prefix", bank, ChainPrefix)
		}
		data, ok := files[p]
		if !ok {
			return target{}, fmt.Errorf("chain %s (%s) is missing", bank, p)
		}
		t.Chains[bank] = string(data)
	}
	return t, nil
}

// untar reads regular files only, with clean relative names and bounded sizes.
func untar(data []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	tr := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("bundle: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("bundle: %s is not a regular file", h.Name)
		}
		if h.Name != path.Clean(h.Name) || path.IsAbs(h.Name) || strings.HasPrefix(h.Name, "..") {
			return nil, fmt.Errorf("bundle: unsafe path %q", h.Name)
		}
		if h.Size > maxFile {
			return nil, fmt.Errorf("bundle: %s is larger than %d bytes", h.Name, maxFile)
		}
		b, err := io.ReadAll(io.LimitReader(tr, maxFile+1))
		if err != nil {
			return nil, fmt.Errorf("bundle: %s: %w", h.Name, err)
		}
		files[h.Name] = b
	}
}

// LatestTree downloads and checks the latest release, as a sync would, and returns its knowledge documents as a tree
// at their repo paths, with the release's tag. Nothing is applied.
func (s *Syncer) LatestTree(ctx context.Context) (*knowledge.Tree, string, error) {
	rel, err := s.resolve(ctx, "")
	if err != nil {
		return nil, "", err
	}
	d, err := s.download(ctx, rel)
	if err != nil {
		return nil, "", err
	}
	t, err := check(d, rel.Tag)
	if err != nil {
		return nil, "", err
	}
	fsys := fstest.MapFS{}
	for _, docs := range t.Docs {
		for id, text := range docs {
			fsys[strings.ReplaceAll(id, "__", "/")] = &fstest.MapFile{Data: []byte(text)}
		}
	}
	tree, err := knowledge.LoadTree(fsys)
	return tree, rel.Tag, err
}
