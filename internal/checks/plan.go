package checks

import (
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Plan says which tools apply to a checkout and the files each one checks. Product repos configure nothing: a tool
// applies when the repo has files it understands.
type Plan struct {
	Tools       []string `json:"tools"`
	GoModules   []string `json:"go_modules"`  // directories holding a go.mod ("." for the root)
	Dockerfiles []string `json:"dockerfiles"` // Dockerfile, *.Dockerfile, Dockerfile.*
	Migrations  []string `json:"migrations"`  // *.sql under a migrations/ directory
	Scripts     []string `json:"scripts"`     // *.sh
	GoFiles     []string `json:"-"`           // non-test .go files, for cairn's own Go check
}

// Tool names, as findings report them.
const (
	Golangci   = "golangci-lint"
	SDKCheck   = "sdkcheck"
	Gitleaks   = "gitleaks"
	Commitlint = "commitlint"
	Hadolint   = "hadolint"
	Squawk     = "squawk"
	Own        = "cairn"
)

// skipDirs are never walked: vendored and generated trees.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true}

// PlanFor walks a checkout and returns the tools that apply.
func PlanFor(fsys fs.FS) (Plan, error) {
	var p Plan
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") && d.Name() != ".github") {
				return fs.SkipDir
			}
			return nil
		}
		base := d.Name()
		switch {
		case base == "go.mod":
			p.GoModules = append(p.GoModules, path.Dir(name))
		case base == "Dockerfile" || strings.HasSuffix(base, ".Dockerfile") || strings.HasPrefix(base, "Dockerfile."):
			p.Dockerfiles = append(p.Dockerfiles, name)
		case strings.HasSuffix(base, ".sql") && path.Base(path.Dir(name)) == "migrations":
			p.Migrations = append(p.Migrations, name)
		case strings.HasSuffix(base, ".sh"):
			p.Scripts = append(p.Scripts, name)
		case strings.HasSuffix(base, ".go") && !strings.HasSuffix(base, "_test.go"):
			p.GoFiles = append(p.GoFiles, name)
		}
		return nil
	})
	if err != nil {
		return Plan{}, err
	}
	p.Tools = []string{Gitleaks, Commitlint, Own}
	if len(p.GoModules) > 0 {
		p.Tools = append(p.Tools, Golangci, SDKCheck)
	}
	if len(p.Dockerfiles) > 0 {
		p.Tools = append(p.Tools, Hadolint)
	}
	if len(p.Migrations) > 0 {
		p.Tools = append(p.Tools, Squawk)
	}
	slices.Sort(p.Tools)
	return p, nil
}

// Has reports whether the plan runs tool.
func (p Plan) Has(tool string) bool { return slices.Contains(p.Tools, tool) }
