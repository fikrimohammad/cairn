#!/usr/bin/env bash
# selftest.sh: prove the rule checks end to end. Builds a throwaway repo whose base commit holds an old violation
# and whose PR commit plants one violation per enforced rule, runs run.sh in block mode, and checks that every
# planted rule is reported, the old violation isn't, and a clean twin PR passes. Needs go, docker, npx, jq, git.
# Usage: CAIRN=<binary> SERVICEKIT=<go-servicekit checkout> checks/selftest.sh
set -euo pipefail

CHECKS=$(cd "$(dirname "$0")" && pwd)
: "${CAIRN:?}" "${SERVICEKIT:?}"
work=$(mktemp -d "${TMPDIR:-/tmp}/cairn-selftest.XXXXXX")
trap '[ -n "${KEEP:-}" ] || rm -rf "$work"' EXIT
g() { git -C "$1" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false "${@:2}"; }

# The clean PR runs first, so on a fresh runner it is the one that pulls each image: a pull's chatter must not
# turn into a finding.
# base: a Go module with an old unchecked error (must not be reported), and one migration.
base_repo() {
  local r=$1
  mkdir -p "$r/svc/migrations" "$r/scripts"
  git init -q -b main "$r"
  printf 'module example.com/svc\n\ngo 1.26\n' > "$r/svc/go.mod"
  printf 'package svc\n\nimport "os"\n\n// Old has an old violation.\nfunc Old() { os.Remove("x") }\n' > "$r/svc/old.go"
  printf 'CREATE TABLE IF NOT EXISTS a (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY);\n' > "$r/svc/migrations/0001_a.sql"
  g "$r" add -A
  g "$r" commit -q -m "base"
}

fail=0
clean=$work/clean
base_repo "$clean"
base=$(git -C "$clean" rev-parse HEAD)
printf '// Package svc is a self-test fixture.\npackage svc\n\n// Sum adds two numbers.\nfunc Sum(a, b int) int { return a + b }\n' > "$clean/svc/sum.go"
g "$clean" add -A
g "$clean" commit -q -m "pr"
printf '## What\nx\n## Why\ny\n## How it was verified\nz\n## Risk and rollback\nw\n' > "$work/body.md"
if ! REPO=$clean BASE=$base OUT=$work/clean-out MODE=block PR_TITLE="feat(svc): add Sum" PR_BODY_FILE=$work/body.md \
  "$CHECKS/run.sh" > "$work/clean.out" 2>&1; then
  cat "$work/clean.out"
  echo "SELFTEST FAIL: the clean PR failed"
  fail=1
fi
bad=$work/bad
base_repo "$bad"
bad_base=$(git -C "$bad" rev-parse HEAD)
token="gh""p_$(head -c 400 /dev/urandom | LC_ALL=C tr -dc 'A-Za-z0-9' | cut -c1-36)" # ends on its own: no SIGPIPE
contact="ops""@""acme.example"
cat > "$bad/svc/new.go" <<GO
package svc

import (
	"log/slog"
	"os"
)

const apiToken = "$token"

// Notify has new violations.
func Notify(err error) error {
	os.Remove("y")
	slog.Info("receipt sent to $contact")
	if err != nil {
		slog.Error("notify", "err", err)
		return err
	}
	return nil
}
GO
printf 'FROM alpine:latest\nCMD node server.js\n' > "$bad/Dockerfile"
printf -- '-- changed after it ran\nCREATE TABLE IF NOT EXISTS a (id bigint);\n' > "$bad/svc/migrations/0001_a.sql"
printf 'CREATE TABLE b (id serial PRIMARY KEY, at timestamp, code char(3));\nCREATE INDEX b_at ON b (at);\n' > "$bad/svc/migrations/0002_b.sql"
printf '#!/usr/bin/env bash\ndeclare -A seen\n' > "$bad/scripts/run.sh"
g "$bad" add -A
g "$bad" commit -q -m "pr"
out=$work/bad.out
set +e
: > "$work/empty-body.md"
REPO=$bad BASE=$bad_base OUT=$work/bad-out MODE=block PR_TITLE="Added stuff." PR_BODY_FILE=$work/empty-body.md "$CHECKS/run.sh" > "$out" 2>&1
code=$?
set -e
cat "$out"
[ "$code" = 1 ] || { echo "SELFTEST FAIL: block mode with violations exited $code, want 1"; fail=1; }
for rule in SEC1 SEC2 CM1 CM2 BE7 GO1 INF1 CT2 PG1 PG2 PG4 PG19 PG21 SH2 CH10; do
  if ! grep -qE "^[a-z-]+ $rule " "$out"; then echo "SELFTEST FAIL: no $rule finding"; fail=1; fi
done
if grep -q "svc/old.go" "$out"; then echo "SELFTEST FAIL: the old violation in svc/old.go was reported"; fail=1; fi
if leaks=$(grep -l -F "$token" "$work"/bad-out/* "$out"); then
  echo "SELFTEST FAIL: the planted token leaked into: $(echo "$leaks" | xargs -n1 basename | tr '\n' ' ')"
  fail=1
fi

# a tool that can't run, or code it can't build, must show up as a finding, never as a silent pass
printf 'package svc\n\nfunc Broken( {\n' > "$clean/svc/broken.go"
g "$clean" add -A
g "$clean" commit -q -m "breaks the build"
set +e
REPO=$clean BASE=$base OUT=$work/broken-out MODE=block PR_TITLE="feat(svc): break it" PR_BODY_FILE=$work/body.md \
  "$CHECKS/run.sh" > "$work/broken.out" 2>&1
code=$?
set -e
if [ "$code" != 1 ] || ! grep -qE "^golangci-lint TOOL .*type-check" "$work/broken.out"; then
  cat "$work/broken.out"
  echo "SELFTEST FAIL: code that doesn't build passed (exit $code) without a golangci-lint finding"
  fail=1
fi
[ "$fail" = 0 ] && echo "SELFTEST PASS"
exit "$fail"
