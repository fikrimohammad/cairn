package checks

import (
	"strings"
	"testing"
	"testing/fstest"
)

func j(parts ...string) string { return strings.Join(parts, "") } // keeps contact-shaped text out of the source

func TestContactInLogs(t *testing.T) {
	email := j("ops", "@", "acme.example")
	src := "package svc\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n\t\"log/slog\"\n)\n\n" +
		"func f(id string) error {\n" +
		"\tslog.Info(\"sent receipt to " + email + "\")\n" + // line 10: flagged
		"\tslog.Info(\"sent receipt\", \"user_id\", id)\n" + // clean: the id, not the address
		"\tlogger.Warnf(\"call " + j("+1 202 ", "555 0143") + " on failure\")\n" + // line 12: phone
		"\tx := \"" + email + "\" // not a log call: not this check's business\n" +
		"\t_ = x\n" +
		"\treturn fmt.Errorf(\"notify " + email + ": %w\", errors.New(\"down\"))\n" + // line 15
		"}\n"
	fsys := fstest.MapFS{"svc/svc.go": {Data: []byte(src)}, "svc/broken.go": {Data: []byte("package svc\nfunc (")}}
	got, err := ContactInLogs(fsys, []string{"svc/svc.go", "svc/broken.go"})
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, f := range got {
		lines = append(lines, f.Line)
		if f.Rule != RuleContactInLogs || strings.Contains(f.Message, email) {
			t.Errorf("finding %+v must name SEC2 and never repeat the value", f)
		}
	}
	if len(lines) != 3 || lines[0] != 10 || lines[1] != 12 || lines[2] != 15 {
		t.Errorf("flagged lines = %v, want 10, 12, 15", lines)
	}
}

func TestMigrationsImmutable(t *testing.T) {
	ns := "A\tbackend/auth/migrations/0004_new.sql\n" +
		"M\tbackend/auth/migrations/0001_init.sql\n" +
		"D\tbackend/auth/migrations/0002_old.sql\n" +
		"R100\tbackend/auth/migrations/0003_a.sql\tbackend/auth/migrations/0003_b.sql\n" +
		"M\tbackend/auth/migrations/migrations.go\n" +
		"M\tdocs/schema.sql\n"
	got := MigrationsImmutable(ns)
	if len(got) != 3 || !strings.Contains(got[0].Message, "modifies") || !strings.Contains(got[1].Message, "deletes") || !strings.Contains(got[2].Message, "renames") {
		t.Errorf("findings = %v, want modify, delete and rename flagged; new migrations, Go files and other SQL not", got)
	}
}

func TestPRSize(t *testing.T) {
	small := "120\t30\tsvc/a.go\n900\t0\tgo.sum\n500\t20\tweb/pnpm-lock.yaml\n300\t0\tbackend/contracts/gen/kitex_gen/x.go\n-\t-\timage.png\n"
	if got := PRSize(small); len(got) != 0 {
		t.Errorf("150 hand-written lines: %v, want none (lockfiles and generated code don't count)", got)
	}
	if got := PRSize(small + "260\t0\tsvc/b.go\n"); len(got) != 1 || !strings.Contains(got[0].Message, "410 changed lines") {
		t.Errorf("410 lines: %v", got)
	}
}

func TestPRDescription(t *testing.T) {
	full := "## What\nx\n## Why\ny\n## How it was verified\nz\n## Risk and rollback\nw\n"
	if got := PRDescription(full); len(got) != 0 {
		t.Errorf("complete description: %v", got)
	}
	got := PRDescription("## What\nx\n## Why\ny\n")
	if len(got) != 2 || !strings.Contains(got[0].Message, "How it was verified") || !strings.Contains(got[1].Message, "Risk and rollback") {
		t.Errorf("missing sections: %v", got)
	}
}

func TestBash32(t *testing.T) {
	src := "#!/usr/bin/env bash\n# declare -A in a comment is fine\ndeclare -A seen\nmapfile -t lines < f\necho \"${name,,}\"\nmake 2>&1 | tee log\ncmd |& tee log\nlocal x=\"${y-}\"\n"
	got, err := Bash32(fstest.MapFS{"s.sh": {Data: []byte(src)}}, []string{"s.sh"})
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, f := range got {
		lines = append(lines, f.Line)
	}
	if len(lines) != 4 || lines[0] != 3 || lines[1] != 4 || lines[2] != 5 || lines[3] != 7 {
		t.Errorf("flagged lines = %v, want 3, 4, 5, 7 (comments and bash 3.2 forms pass)", lines)
	}
}
