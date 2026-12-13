package knowledge

import (
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
)

// skipDirs are never part of the knowledge tree.
var skipDirs = map[string]bool{".git": true, ".github": true, "dist": true} // a knowledge repo holds no code: V10 flags anything else

// Tree is every Markdown document in the repo, plus every other file path (for the folder check).
type Tree struct {
	Docs        []Doc    // sorted by path
	Files       []string // every file outside skipDirs, sorted, slash-separated
	ParseErrors []error  // one per file that could not be parsed; its Doc is still listed with what was parsed
}

// LoadTree walks fsys (the repo root) and parses every .md file outside skipDirs.
func LoadTree(fsys fs.FS) (*Tree, error) {
	t := &Tree{}
	err := fs.WalkDir(fsys, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if p != "." && skipDirs[e.Name()] && !strings.Contains(p, "/") {
				return fs.SkipDir
			}
			return nil
		}
		t.Files = append(t.Files, p)
		if path.Ext(p) != ".md" {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		d, perr := ParseDoc(p, data)
		if perr != nil {
			t.ParseErrors = append(t.ParseErrors, perr)
		}
		t.Docs = append(t.Docs, d)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(t.Files)
	sort.Slice(t.Docs, func(i, j int) bool { return t.Docs[i].Path < t.Docs[j].Path })
	return t, nil
}

// Teams lists the team ids that have a folder with at least one document.
func (t *Tree) Teams() []string { return t.scopeIDs(Team, "team:") }

// Projects lists the project ids that have a folder with at least one document.
func (t *Tree) Projects() []string { return t.scopeIDs(Project, "project:") }

// ProjectFile returns the project's projects/<p>/project.md, which names its teams and repos.
func (t *Tree) ProjectFile(p string) (Doc, bool) {
	for _, d := range t.Docs {
		if d.Path == "projects/"+p+"/project.md" {
			return d, true
		}
	}
	return Doc{}, false
}

// RepoDocs returns the documents whose rules apply to repo ("owner/name"): the company's, the teams' of the project
// that lists repo, and that project's; ok is false when no project lists repo.
func (t *Tree) RepoDocs(repo string) (docs []Doc, ok bool) {
	project := ""
	var teams []string
	for _, id := range t.Projects() {
		pf, _ := t.ProjectFile(id)
		if slices.Contains(pf.Front.Repos, repo) {
			project, teams = id, pf.Front.Teams
		}
	}
	if project == "" {
		return nil, false
	}
	for _, d := range t.Docs {
		team, isTeam := strings.CutPrefix(d.Scope, "team:")
		if d.Scope == "company" || d.Scope == "project:"+project || isTeam && slices.Contains(teams, team) {
			docs = append(docs, d)
		}
	}
	return docs, true
}

func (t *Tree) scopeIDs(f Folder, prefix string) []string {
	seen := map[string]bool{}
	var ids []string
	for _, d := range t.Docs {
		if d.Folder == f && !seen[d.Scope] {
			seen[d.Scope] = true
			ids = append(ids, strings.TrimPrefix(d.Scope, prefix))
		}
	}
	sort.Strings(ids)
	return ids
}
