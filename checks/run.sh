#!/usr/bin/env bash
# run.sh: run the rule checks on a product repo checkout and report the findings on the lines a PR changed.
# Used by .github/workflows/rule-checks.yml and by cairn's own CI on fixture repos (rule-checks.md).
#
# Environment:
#   REPO        the product repo checkout (with history back to BASE)
#   BASE        the PR's base commit
#   CAIRN       the cairn binary
#   SERVICEKIT  a go-servicekit checkout at the pinned commit (for sdkcheck)
#   OUT         a directory for tool outputs and findings
#   MODE        report (default: never fails) or block
#   FULL        true to report findings on every line, not only changed ones
#   PR_TITLE    the PR title (commitlint); PR_BODY_FILE: a file holding the PR description (optional)
set -euo pipefail

CHECKS=$(cd "$(dirname "$0")" && pwd)
: "${REPO:?}" "${BASE:?}" "${CAIRN:?}" "${OUT:?}"
MODE=${MODE:-report}
FULL=${FULL:-false}

GOLANGCI=github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GITLEAKS=zricethezav/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f
HADOLINT=hadolint/hadolint:v2.15.1@sha256:32dac94127fd60b7b7e3fbfc65e1383b9b5e25c9bfd7b8536de7a539fe68a12d
SQUAWK=squawk-cli@2.74.0
COMMITLINT=(-p @commitlint/cli@21.3.0 -p @commitlint/config-conventional@21.3.0)
NODE=node:22.23.3-alpine@sha256:0a7108bf6c7bf5de370ffb1a3ed6be93d405b43ff159f681a8d18c0e2bc2e402 # commitlint 21 needs Node >= 22.12

mkdir -p "$OUT"
REPO=$(cd "$REPO" && pwd)
"$CAIRN" checks plan --root "$REPO" > "$OUT/plan.json"
has() { jq -e --arg t "$1" '.tools | index($t)' "$OUT/plan.json" >/dev/null; }
list() { jq -r --arg k "$1" '.[$k][]?' "$OUT/plan.json"; }
parse() { "$CAIRN" checks parse "$@"; }
# failed <tool> <why>: record that a tool couldn't run; a TOOL finding, never a silent pass.
failed() { jq -nc --arg t "$1" --arg w "$2" '{tool: $t, rule: "TOOL", file: "(\($t))", line: 0, message: ("the tool failed, so this PR wasn'"'"'t checked by it: " + $w)}'; }
echo "rule checks: $(jq -r '.tools | join(", ")' "$OUT/plan.json")"

# cairn's own checks (SEC2, PG19, CH2, CH10, SH2)
"$CAIRN" checks own --root "$REPO" --base "$BASE" ${PR_BODY_FILE:+--pr-body-file "$PR_BODY_FILE"} > "$OUT/own.jsonl"

# gitleaks over the PR's commits (SEC1); --redact keeps every secret out of the report
if docker run --rm -v "$REPO:/repo" -v "$OUT:/out" -w /repo "$GITLEAKS" git --log-opts="$BASE..HEAD" --redact \
  --report-format json --report-path /out/gitleaks.json --exit-code 0 --no-banner >/dev/null 2>"$OUT/gitleaks.err"; then
  parse gitleaks --in "$OUT/gitleaks.json" > "$OUT/gitleaks.jsonl"
else
  failed gitleaks "$(head -c 300 "$OUT/gitleaks.err")" > "$OUT/gitleaks.jsonl"
fi

# commitlint on the PR title (CM1–CM3, CH9)
if [ -n "${PR_TITLE:-}" ]; then
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/commitlint.XXXXXX")
  cp "$CHECKS/commitlint.config.mjs" "$tmp/"
  docker pull -q "$NODE" >/dev/null 2>&1 || true # else docker's "Unable to find image" lands in commitlint's output
  printf '%s\n' "$PR_TITLE" | docker run --rm -i -v "$tmp:/w" -w /w -e NPM_CONFIG_UPDATE_NOTIFIER=false \
    -e NPM_CONFIG_FUND=false -e NPM_CONFIG_LOGLEVEL=error "$NODE" \
    npx --yes "${COMMITLINT[@]}" commitlint --config commitlint.config.mjs > "$OUT/commitlint.txt" 2>&1 || true
  rm -rf "$tmp"
  parse commitlint --in "$OUT/commitlint.txt" > "$OUT/commitlint.jsonl"
fi

# golangci-lint with the pinned shared config (BE7) and go-servicekit's sdkcheck (GO1, GO3, GO4, GO16), per module
if has golangci-lint; then
  n=0
  while read -r dir; do
    n=$((n + 1))
    module=$(sed -n 's/^module[[:space:]]*//p' "$REPO/$dir/go.mod" | head -1)
    sed "s#MODULE_PATH/#$module/#" "$CHECKS/go/.golangci.yml" > "$OUT/golangci-$n.yml"
    code=0
    (cd "$REPO/$dir" && go run "$GOLANGCI" run --config "$OUT/golangci-$n.yml" --path-mode abs --output.json.path=stdout \
      --output.text.path=/dev/null ./...) > "$OUT/golangci-$n.out" 2>"$OUT/golangci-$n.err" || code=$?
    if [ "$code" -le 1 ]; then # 0: clean, 1: issues; anything else is golangci-lint failing
      parse golangci-lint --in "$OUT/golangci-$n.out" --dir "$dir" --root "$REPO" > "$OUT/golangci-$n.jsonl"
    else
      failed golangci-lint "in $dir, exit $code: $(tail -c 300 "$OUT/golangci-$n.err")" > "$OUT/golangci-$n.jsonl"
    fi
    rm -f "$OUT/golangci-$n.out" # it carries each finding's source line
    if [ -n "${SERVICEKIT:-}" ]; then
      (cd "$REPO/$dir" && GOWORK=off go run "$SERVICEKIT/.github/scripts/sdkcheck/sdkcheck.go" ./...) > "$OUT/sdkcheck-$n.out" 2>&1 || true
      parse sdkcheck --in "$OUT/sdkcheck-$n.out" --dir "$dir" > "$OUT/sdkcheck-$n.jsonl"
    fi
  done < <(list go_modules)
fi

# hadolint on every Dockerfile (INF1, CT1, CT2)
if has hadolint; then
  files=()
  while read -r f; do files+=("$f"); done < <(list dockerfiles)
  docker run --rm -v "$REPO:/repo" -w /repo "$HADOLINT" hadolint -f json "${files[@]}" > "$OUT/hadolint.json" 2>/dev/null || true
  parse hadolint --in "$OUT/hadolint.json" > "$OUT/hadolint.jsonl"
fi

# squawk on every migration (PG1, PG2, PG4, PG21)
if has squawk; then
  files=()
  while read -r f; do files+=("$f"); done < <(list migrations)
  (cd "$REPO" && npx --yes "$SQUAWK" --reporter json "${files[@]}") > "$OUT/squawk.json" 2>/dev/null || true
  parse squawk --in "$OUT/squawk.json" > "$OUT/squawk.jsonl"
fi

findings=()
for f in "$OUT"/*.jsonl; do findings+=(--findings "$f"); done
full=()
if [ "$FULL" = true ]; then full=(--full); fi
"$CAIRN" checks report --root "$REPO" --base "$BASE" --mode "$MODE" ${full[@]+"${full[@]}"} "${findings[@]}"
