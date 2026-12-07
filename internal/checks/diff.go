package checks

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
)

// Changed is the set of lines a pull request added or changed, by file (new-side paths and line numbers). A line
// that moved counts as changed: the PR wrote it. Deleted files and deleted lines are absent.
type Changed map[string]map[int]bool

// Has reports whether line of file is changed.
func (c Changed) Has(file string, line int) bool { return c[file][line] }

// Files returns the files with at least one changed line.
func (c Changed) Files() []string {
	out := make([]string, 0, len(c))
	for f := range c {
		out = append(out, f)
	}
	return out
}

// ParseDiff reads `git diff -U0` output (unified diff with no context) into the changed lines.
func ParseDiff(diff string) (Changed, error) {
	c := Changed{}
	var file string
	sc := bufio.NewScanner(strings.NewReader(diff))
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "+++ "):
			file = ""
			if p := strings.TrimPrefix(l, "+++ "); p != "/dev/null" {
				file = strings.TrimPrefix(p, "b/")
			}
		case strings.HasPrefix(l, "@@ ") && file != "":
			start, n, err := newRange(l)
			if err != nil {
				return nil, err
			}
			for i := range n {
				if c[file] == nil {
					c[file] = map[int]bool{}
				}
				c[file][start+i] = true
			}
		}
	}
	return c, sc.Err()
}

// newRange reads the new-side range "+start[,count]" of a hunk header "@@ -a,b +c,d @@".
func newRange(header string) (start, count int, err error) {
	fields := strings.Fields(header)
	if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
		return 0, 0, fmt.Errorf("bad hunk header %q", header)
	}
	spec := strings.TrimPrefix(fields[2], "+")
	s, n, hasCount := strings.Cut(spec, ",")
	if start, err = strconv.Atoi(s); err != nil {
		return 0, 0, fmt.Errorf("bad hunk header %q", header)
	}
	count = 1
	if hasCount {
		if count, err = strconv.Atoi(n); err != nil {
			return 0, 0, fmt.Errorf("bad hunk header %q", header)
		}
	}
	return start, count, nil
}
