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
GOLANGCI_LINUX_AMD64_SHA256=9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea # its release tarball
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

# golangci-lint with the pinned shared config (BE7) and go-servicekit's sdkcheck (GO1, GO3, GO4, GO16), per module.
# Only the modules whose Go files the PR changed: findings anywhere else are on unchanged lines (all modules when FULL).
if has golangci-lint; then
  golangci=(go run "$GOLANGCI") # built from source, unless the pinned release binary is available for this platform
  if [ "$(uname -sm)" = "Linux x86_64" ]; then
    bin="$OUT/bin/golangci-lint"
    mkdir -p "$OUT/bin"
    if curl -fsSL -o "$OUT/bin/golangci.tgz" \
      https://github.com/golangci/golangci-lint/releases/download/v2.15.0/golangci-lint-2.15.0-linux-amd64.tar.gz &&
      echo "$GOLANGCI_LINUX_AMD64_SHA256  $OUT/bin/golangci.tgz" | sha256sum -c --quiet - &&
      tar -xzf "$OUT/bin/golangci.tgz" -O golangci-lint-2.15.0-linux-amd64/golangci-lint > "$bin" && chmod +x "$bin"; then
      golangci=("$bin")
    fi
    rm -f "$OUT/bin/golangci.tgz"
  fi
  sdkcheck=""
  if [ -n "${SERVICEKIT:-}" ] && (cd "$SERVICEKIT" && GOWORK=off go build -o "$OUT/bin/sdkcheck" ./.github/scripts/sdkcheck/sdkcheck.go); then
    sdkcheck="$OUT/bin/sdkcheck"
  fi
  modules=$(list go_modules)
  changed=$(git -C "$REPO" diff --name-only "$BASE...HEAD" -- '*.go' '*go.mod' '*go.sum')
  # owner <file>: the innermost module that holds the file
  owner() { local m best=""; for m in $modules; do
    if { [ "$m" = . ] || [ "${1#"$m"/}" != "$1" ]; } && [ ${#m} -ge ${#best} ]; then best=$m; fi; done; echo "$best"; }
  touched=$(for f in $changed; do owner "$f"; done | sort -u)
  for dir in $modules; do
    slug=$(echo "$dir" | tr '/.' '__')
    if [ "$FULL" != true ] && ! printf '%s\n' "$touched" | grep -qxF "$dir"; then
      echo "golangci-lint, sdkcheck: skipped $dir (the PR changes no Go file in it)"
      continue
    fi
    module=$(sed -n 's/^module[[:space:]]*//p' "$REPO/$dir/go.mod" | head -1)
    sed "s#MODULE_PATH/#$module/#" "$CHECKS/go/.golangci.yml" > "$OUT/golangci-$slug.yml"
    code=0
    (cd "$REPO/$dir" && "${golangci[@]}" run --config "$OUT/golangci-$slug.yml" --path-mode abs --output.json.path=stdout \
      --output.text.path=/dev/null ./...) > "$OUT/golangci-$slug.out" 2>"$OUT/golangci-$slug.err" || code=$?
    if [ "$code" -le 1 ]; then # 0: clean, 1: issues; anything else is golangci-lint failing
      parse golangci-lint --in "$OUT/golangci-$slug.out" --dir "$dir" --root "$REPO" > "$OUT/golangci-$slug.jsonl"
    else
      failed golangci-lint "in $dir, exit $code: $(tail -c 300 "$OUT/golangci-$slug.err")" > "$OUT/golangci-$slug.jsonl"
    fi
    rm -f "$OUT/golangci-$slug.out" # it carries each finding's source line
    if [ -n "$sdkcheck" ]; then
      (cd "$REPO/$dir" && "$sdkcheck" ./...) > "$OUT/sdkcheck-$slug.out" 2>&1 || true
      parse sdkcheck --in "$OUT/sdkcheck-$slug.out" --dir "$dir" > "$OUT/sdkcheck-$slug.jsonl"
    elif [ -n "${SERVICEKIT:-}" ]; then
      failed sdkcheck "it didn't build from $SERVICEKIT" > "$OUT/sdkcheck-$slug.jsonl"
    fi
  done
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
code=0
"$CAIRN" checks report --root "$REPO" --base "$BASE" --mode "$MODE" ${full[@]+"${full[@]}"} "${findings[@]}" || code=$?

# every finding per check, changed lines or not: a check that suddenly reports far fewer is worth a look
counts=$(for f in "$OUT"/*.jsonl; do n=$(basename "$f" .jsonl); printf '%6d  %s\n' "$(grep -c . "$f" || true)" "${n/-/ }"; done)
printf '\nfindings per check, all lines:\n%s\n' "$counts"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  printf '\n<details><summary>Findings per check, all lines</summary>\n\n<pre>\n%s\n</pre>\n</details>\n' "$counts" >> "$GITHUB_STEP_SUMMARY"
fi
exit "$code"
