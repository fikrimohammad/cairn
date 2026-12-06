package validate

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/fikrimohammad/cairn/internal/knowledge"
	"github.com/fikrimohammad/cairn/internal/secretscan"
)

func init() { checks = append(checks, links, secrets) }

var linkPattern = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)

// links is V8: every relative Markdown link points at a file in the repo.
func links(t *knowledge.Tree) []Finding {
	files := map[string]bool{}
	for _, f := range t.Files {
		files[f] = true
	}
	var out []Finding
	for _, d := range t.Docs {
		for i, line := range strings.Split(d.Source, "\n") {
			for _, m := range linkPattern.FindAllStringSubmatch(line, -1) {
				target := m[1]
				if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") {
					continue
				}
				target, _, _ = strings.Cut(target, "#")
				resolved := path.Clean(path.Join(path.Dir(d.Path), target))
				if !files[resolved] {
					out = append(out, Finding{"V8", fmt.Sprintf("%s:%d", d.Path, i+1), fmt.Sprintf("link %q points at no file in the repo", m[1])})
				}
			}
		}
	}
	return out
}

// secrets is V9: no secret, email address or phone number anywhere in the tree. Findings name the label only.
func secrets(t *knowledge.Tree) []Finding {
	var out []Finding
	for _, d := range t.Docs {
		for _, h := range secretscan.Scan(d.Source) {
			out = append(out, Finding{"V9", fmt.Sprintf("%s:%d", d.Path, h.Line), fmt.Sprintf(
				"looks like a %s: remove it, or reword if it isn't one", strings.ReplaceAll(h.Label, "_", " "))})
		}
	}
	return out
}
