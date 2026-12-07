package checks

import (
	"os"
	"strings"
	"testing"
)

// The testdata files are real output of each pinned tool on a small sample with planted violations.
func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func rules(fs []Finding) map[string]int {
	m := map[string]int{}
	for _, f := range fs {
		m[f.Rule]++
	}
	return m
}

func TestParseGolangci(t *testing.T) {
	fs, err := ParseGolangci(read(t, "golangci.json"), "backend/auth", "/repo")
	if err != nil || len(fs) == 0 {
		t.Fatalf("ParseGolangci() = %v, %v", fs, err)
	}
	f := fs[0]
	if f.Tool != Golangci || f.Rule != "BE7" || f.File != "backend/auth/x.go" || f.Line != 5 || !strings.HasPrefix(f.Message, "[errcheck] ") {
		t.Errorf("first finding = %+v", f)
	}
	abs := `{"Issues":[{"FromLinter":"unused","Text":"const x is unused","SourceLines":["const x = \"s3cr3t\""],"Pos":{"Filename":"/repo/backend/auth/y.go","Line":8}}]}`
	if fs, err := ParseGolangci(abs, "backend/auth", "/repo/"); err != nil || len(fs) != 1 || fs[0].File != "backend/auth/y.go" ||
		strings.Contains(fs[0].String(), "s3cr3t") {
		t.Errorf("absolute path = %v, %v; want backend/auth/y.go and no source line", fs, err)
	}
	tc := `{"Issues":[{"FromLinter":"typecheck","Text":": # example.com/tc/b\nb/b.go:7:28: undefined: x","Pos":{"Filename":"/repo/b/b.go","Line":7}}]}`
	if fs, err := ParseGolangci(tc, ".", "/repo"); err != nil || len(fs) != 1 || fs[0].Rule != "TOOL" || fs[0].Line != 0 {
		t.Errorf("a typecheck issue = %v, %v; want one TOOL finding without a line, so it is never hidden as old", fs, err)
	}
	if fs, err := ParseGolangci("", ".", "/repo"); err != nil || fs != nil {
		t.Errorf("empty output = %v, %v", fs, err)
	}
}

func TestParseSDKCheck(t *testing.T) {
	fs := ParseSDKCheck(read(t, "sdkcheck.txt"), "backend/pkg")
	if got := rules(fs); got["GO1"] != 1 || got["GO4"] != 1 || len(fs) != 2 {
		t.Fatalf("rules = %v, want GO1 and GO4 once each (summary line ignored)", got)
	}
	if fs[0].File != "backend/pkg/sdk.go" || fs[0].Line != 15 || strings.Contains(fs[0].Message, "https://") {
		t.Errorf("first = %+v (path joined, guide link dropped)", fs[0])
	}
	if fs := ParseSDKCheck("x.go:1:1: constructor-stutter: rename\n", "."); len(fs) != 0 {
		t.Errorf("an sdkcheck rule we haven't adopted must be dropped: %v", fs)
	}
}

func TestParseGitleaks(t *testing.T) {
	fs, err := ParseGitleaks(read(t, "gitleaks.json"))
	if err != nil || len(fs) == 0 {
		t.Fatalf("ParseGitleaks() = %v, %v", fs, err)
	}
	for _, f := range fs {
		if f.Rule != "SEC1" || f.File != "main.go" || f.Line != 3 {
			t.Errorf("finding = %+v", f)
		}
	}
}

func TestParseCommitlint(t *testing.T) {
	fs, err := ParseCommitlint(read(t, "commitlint.txt"))
	if got := rules(fs); err != nil || got["CM1"] != 2 || got["CM2"] != 1 {
		t.Errorf("rules = %v, want subject-empty and subject-full-stop as CM1, type-empty as CM2", got)
	}
	for _, f := range fs {
		if f.File != "PR title" || f.Line != 0 {
			t.Errorf("a PR title finding has no line: %+v", f)
		}
	}
	for _, pass := range []string{"", "npm notice New major version of npm available! 10.9.0 -> 11.0.0\nnpm warn exec The following package was not found\n"} {
		if fs, err := ParseCommitlint(pass); err != nil || len(fs) != 0 {
			t.Errorf("a passing title (npm chatter aside) = %v, %v", fs, err)
		}
	}
	if _, err := ParseCommitlint("npm error engine Unsupported engine: wanted node >=22.12.0\n"); err == nil {
		t.Error("a commitlint crash must be an error, not a pass")
	}
}

func TestParseHadolint(t *testing.T) {
	fs, err := ParseHadolint(read(t, "hadolint.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := rules(fs)
	if got["INF1"] != 1 || got["CT2"] != 1 || len(fs) != 2 {
		t.Errorf("rules = %v, want INF1 (DL3007, :latest) and CT2 (DL3025, shell-form CMD); DL3018/DL3019 dropped", got)
	}
}

func TestParseSquawk(t *testing.T) {
	fs, err := ParseSquawk(read(t, "squawk.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := rules(fs)
	for _, id := range []string{"PG1", "PG2", "PG4", "PG21"} {
		if got[id] == 0 {
			t.Errorf("no %s finding; rules = %v", id, got)
		}
	}
	for _, f := range fs {
		if strings.Contains(f.Message, "prefer-robust-stmts") || strings.Contains(f.Message, "prefer-bigint") {
			t.Errorf("a squawk rule we haven't adopted got through: %+v", f)
		}
		if f.Line < 1 {
			t.Errorf("lines must count from 1: %+v", f)
		}
	}
}
