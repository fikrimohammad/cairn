#!/usr/bin/env bash
# onboard.sh: connect this engineer's Claude Code to cairn's knowledge in local Hindsight (docs: agent-onboarding.md).
#
#   deploy/onboard.sh --stage a --project <project>=<repo path> [--project ...] [--dry-run]
#   deploy/onboard.sh --stage b [--dry-run | --sandbox <dir>]    (Stage B: only after the engineer's go-ahead)
#   deploy/onboard.sh --rollback <backup dir>
#   deploy/onboard.sh --check --project <project>=<repo path> [--project ...]
#
# Stage A registers MCP servers with `claude mcp` and merges permissions into ~/.claude/settings.json:
#   user scope:  cairn-company, cairn-decisions (knowledge search)
#   per repo:    cairn-rules (the project's pinned chain; every tool denied), cairn-project, cairn-team-<team>
# Knowledge servers get their read tools allowed and their write tools denied. Idempotent; --dry-run changes nothing.
# Stage B installs the Hindsight Coding Agents plugin (pinned tarball): three hooks (capture, session context) and its
# own MCP server beside the native `hindsight` one (as hindsight-plugin), read tools only (writeTools: false). Its hooks
# inject a guide to that server's tools every session, so the server must stay registered.
# --sandbox <dir> rehearses Stage B in a copy of this home (settings and plugin config copied in) and skips the bank.
# Settings (environment): CAIRN_KNOWLEDGE (or --knowledge) = the knowledge repo checkout, for projects/<p>/project.md;
# CAIRN_STACK = the Hindsight stack folder whose .env holds HINDSIGHT_TENANT_API_KEY; CAIRN_PLUGIN_TGZ = the inspected
# plugin tarball (Stage B and rollback only).
# Runs on bash 3.2 (macOS) and Linux; needs claude, curl, jq, git (Stage B: npx). Never prints the API key.
set -euo pipefail

KNOWLEDGE=${CAIRN_KNOWLEDGE:-}                                  # the knowledge repo checkout: projects/<p>/project.md
STACK=${CAIRN_STACK:-}                                          # the Hindsight stack: .env holds the tenant key
HS=${CAIRN_HINDSIGHT:-http://127.0.0.1:8888}
TGZ=${CAIRN_PLUGIN_TGZ:-}
PLUGIN_MCP=hindsight-plugin   # the plugin's own MCP server, beside the native `hindsight` server

READ_TOOLS="search_knowledge_bank list_knowledge_documents get_knowledge_document list_knowledge_tags get_knowledge_bank"
WRITE_TOOLS="ingest_knowledge_text delete_knowledge_document delete_knowledge_bank"

STAGE="" DRY=0 CHECK=0 PROJECTS="" SANDBOX="" ROLLBACK=""
die() { echo "onboard: $*" >&2; exit 1; }
say() { echo "$*"; }

usage() { sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }
while [ $# -gt 0 ]; do
  case "$1" in
    --stage) STAGE=${2:-}; shift 2 ;;
    --project) PROJECTS="$PROJECTS ${2:-}"; shift 2 ;;
    --knowledge) KNOWLEDGE=${2:-}; shift 2 ;;
    --dry-run) DRY=1; shift ;;
    --check) CHECK=1; shift ;;
    --sandbox) SANDBOX=${2:-}; shift 2 ;;
    --rollback) ROLLBACK=${2:-}; shift 2 ;;
    -h|--help|help) usage ;;
    *) die "unknown argument: $1" ;;
  esac
done
[ -n "$STAGE" ] || [ "$CHECK" = 1 ] || [ -n "$ROLLBACK" ] || usage
case $STAGE in ""|a|b) ;; *) die "--stage is a or b" ;; esac
for tool in claude curl jq git; do command -v "$tool" >/dev/null || die "$tool is not installed"; done
if [ -n "$SANDBOX" ]; then   # rehearsal: everything below sees the sandbox as home
  [ "$STAGE" = b ] || die "--sandbox is for --stage b"
  mkdir -p "$SANDBOX/.claude" "$SANDBOX/.hindsight"
  [ -f "$SANDBOX/.claude/settings.json" ] || cp -p "$HOME/.claude/settings.json" "$SANDBOX/.claude/settings.json"
  [ -f "$SANDBOX/.hindsight/coding-agent.json" ] || cp -p "$HOME/.hindsight/coding-agent.json" "$SANDBOX/.hindsight/coding-agent.json"
  [ -e "$SANDBOX/.claude/.credentials.json" ] || ln -s "$HOME/.claude/.credentials.json" "$SANDBOX/.claude/.credentials.json"
  HOME=$SANDBOX
  export HOME
fi
SETTINGS=${CLAUDE_SETTINGS:-$HOME/.claude/settings.json}
PLUGIN_CFG=$HOME/.hindsight/coding-agent.json
BACKUPS=$HOME/.local/state/cairn

key() {
  local k
  [ -n "$STACK" ] || die "set CAIRN_STACK to the Hindsight stack folder (the one whose .env holds the tenant key)"
  k=$(grep '^HINDSIGHT_TENANT_API_KEY=' "$STACK/.env" | cut -d= -f2-)
  [ -n "$k" ] || die "HINDSIGHT_TENANT_API_KEY is empty in $STACK/.env"
  printf '%s' "$k"
}

# project_field <project> <teams|repos>: the flow list from project.md, space-separated.
project_field() {
  [ -n "$KNOWLEDGE" ] || die "set --knowledge (or CAIRN_KNOWLEDGE) to the knowledge repo checkout"
  local f="$KNOWLEDGE/projects/$1/project.md" v
  [ -f "$f" ] || die "no projects/$1/project.md in $KNOWLEDGE"
  v=$(sed -n "s/^$2: *\[\(.*\)\] *$/\1/p" "$f" | tr -d ' ' | tr ',' ' ')
  [ -n "$v" ] || die "projects/$1/project.md has no '$2: [...]' line"
  printf '%s' "$v"
}

# repo_of <path>: owner/name of the clone's origin remote.
repo_of() {
  git -C "$1" remote get-url origin 2>/dev/null | sed -e 's#^git@github.com:##' -e 's#^https://github.com/##' -e 's#\.git$##'
}

# current_url <name> <dir>: the URL of the server visible from dir, or nothing.
current_url() {
  { (cd "$2" && claude mcp get "$1" 2>/dev/null) || true; } | sed -n 's/^ *URL: *//p' | head -1
}

# ensure_server <scope> <name> <url> <dir>: register name with url in scope, from dir; replace a different URL.
ensure_server() {
  local scope=$1 name=$2 url=$3 dir=$4 cur
  cur=$(current_url "$name" "$dir")
  if [ "$cur" = "$url" ]; then
    say "ok      $name ($scope) → $url"
    return
  fi
  if [ "$DRY" = 1 ]; then
    say "would   ${cur:+replace }add $name ($scope, in $dir) → $url"
    return
  fi
  if [ -n "$cur" ]; then
    (cd "$dir" && claude mcp remove "$name" -s "$scope" >/dev/null)
  fi
  (cd "$dir" && claude mcp add --transport http -s "$scope" "$name" "$url" \
    --header "Authorization: Bearer $(key)" >/dev/null)
  say "added   $name ($scope, in $dir) → $url"
}

# merge_permissions <allow json array> <deny json array>: add missing entries to settings.json, keeping order.
merge_permissions() {
  local allow=$1 deny=$2 cur next
  cur=$(cat "$SETTINGS" 2>/dev/null || echo '{}')
  next=$(printf '%s' "$cur" | jq --argjson a "$allow" --argjson d "$deny" '
    def add($xs): reduce $xs[] as $x (.; if index([$x]) then . else . + [$x] end);
    .permissions.allow = ((.permissions.allow // []) | add($a)) |
    .permissions.deny  = ((.permissions.deny  // []) | add($d))')
  if [ "$(printf '%s' "$cur" | jq -S .)" = "$(printf '%s' "$next" | jq -S .)" ]; then
    say "ok      permissions in $SETTINGS"
    return
  fi
  if [ "$DRY" = 1 ]; then
    say "would   add to $SETTINGS:"
    { diff <(printf '%s' "$cur" | jq '.permissions // {}') <(printf '%s' "$next" | jq '.permissions') || true; } |
      sed -n 's/^> /          /p'
    return
  fi
  local dir
  dir="$BACKUPS/backup-$(date -u +%Y%m%dT%H%M%SZ)"
  mkdir -p "$dir"
  [ -f "$SETTINGS" ] && cp -p "$SETTINGS" "$dir/settings.json"
  printf '%s\n' "$next" >"$SETTINGS.cairn-tmp" && mv "$SETTINGS.cairn-tmp" "$SETTINGS"
  say "merged  permissions into $SETTINGS (backup: $dir/settings.json)"
}

# perms_for <server>: the allow and deny entries of one knowledge server, one per line, prefixed a/d.
perms_for() {
  local t
  for t in $READ_TOOLS; do echo "a mcp__$1__$t"; done
  for t in $WRITE_TOOLS; do echo "d mcp__$1__$t"; done
}

stage_a() {
  local entries="" p path proj repo team teams
  ensure_server user cairn-company "$HS/mcp/kb/org-company/" "$HOME"
  ensure_server user cairn-decisions "$HS/mcp/kb/org-decisions/" "$HOME"
  entries="$(perms_for cairn-company)
$(perms_for cairn-decisions)
$(perms_for cairn-project)
d mcp__cairn-rules"
  for p in $PROJECTS; do
    proj=${p%%=*} path=${p#*=}
    [ -d "$path/.git" ] || die "$path is not a git clone"
    repo=$(repo_of "$path")
    case " $(project_field "$proj" repos) " in
      *" $repo "*) ;;
      *) die "$path is a clone of $repo, which projects/$proj/project.md doesn't list" ;;
    esac
    teams=$(project_field "$proj" teams)
    say "project $proj → $path ($repo; teams: $teams)"
    ensure_server local cairn-rules "$HS/mcp/org-chain-$proj/" "$path"
    ensure_server local cairn-project "$HS/mcp/kb/org-project-$proj/" "$path"
    for team in $teams; do
      ensure_server local "cairn-team-$team" "$HS/mcp/kb/org-team-$team/" "$path"
      entries="$entries
$(perms_for "cairn-team-$team")"
    done
  done
  local allow deny
  allow=$(printf '%s\n' "$entries" | sed -n 's/^a //p' | jq -R . | jq -s .)
  deny=$(printf '%s\n' "$entries" | sed -n 's/^d //p' | jq -R . | jq -s .)
  merge_permissions "$allow" "$deny"
}

RETAIN_MISSION="Extract durable knowledge a later coding session on this codebase would act on: decisions and why \
they were made, conventions and team rules, lessons from mistakes, interface or behaviour changes, and work that \
remains open. Skip session narration: test counts and pass/fail tallies, commit or push status, sandbox and tool \
quirks, the steps of investigations that found nothing, and anything true only during this session."
REFLECT_MISSION="You are a coding assistant with this developer's past work in memory. Always factor in past \
technical decisions, lessons from incidents, agreed rules and stated preferences. Lead with the ones that apply to \
the current task. A rule recorded as applying to all future projects applies to a new project too, even when the new \
project has no history in memory."
LESSONS_QUERY="Which lessons, incidents and agreed rules from past projects and reviews must be applied in all \
future projects? For each, state exactly what it requires."

# api <method> <path> [json]: one Hindsight call with the tenant key; prints the body.
api() {
  curl -sf -X "$1" -H "Authorization: Bearer $(key)" -H 'Content-Type: application/json' "$HS$2" ${3:+-d "$3"}
}

stage_b() {
  [ -n "$TGZ" ] && [ -f "$TGZ" ] || die "set CAIRN_PLUGIN_TGZ to the inspected plugin tarball (got '$TGZ')"
  command -v npx >/dev/null || die "npx is not installed"
  local cfg
  cfg=$(jq -n --arg url "$HS" --arg token "$(key)" '{serverMode: "self-hosted", apiUrl: $url, apiToken: $token,
    bankId: "claude-code", sessionContext: ["mental_model:standing-lessons"], autoInject: "none",
    autoUpdate: false, codebaseSurvey: false, autoSeed: false, retainTags: ["repo:{gitProject}"], writeTools: false, gitIngest: "none"}')
  if [ "$DRY" = 1 ]; then
    say "would   back up $SETTINGS and $PLUGIN_CFG to $BACKUPS/backup-<time>/"
    say "would   npx --package=$(basename "$TGZ") hindsight-coding-agents install claude-code --server self-hosted --api-url $HS --mcp-name $PLUGIN_MCP"
    say "would   merge into $PLUGIN_CFG (mode 600): $(printf '%s' "$cfg" | jq -c '.apiToken = "[the tenant key]"')"
    say "would   set claude-code's retain_mission and reflect_mission, and create the standing-lessons mental model"
    return
  fi
  local dir
  dir="$BACKUPS/backup-$(date -u +%Y%m%dT%H%M%SZ)"
  mkdir -p "$dir"
  cp -p "$SETTINGS" "$dir/settings.json"
  [ -f "$PLUGIN_CFG" ] && cp -p "$PLUGIN_CFG" "$dir/coding-agent.json"
  say "backup  $dir"
  npx --yes --package="$TGZ" hindsight-coding-agents install claude-code --server self-hosted --api-url "$HS" \
    --mcp-name "$PLUGIN_MCP" </dev/null >"$dir/install.log" 2>&1 || die "install failed: see $dir/install.log"
  say "install plugin 0.9.0: hooks in $SETTINGS (log: $dir/install.log)"
  local merged
  merged=$(jq -s '.[0] * .[1]' "$PLUGIN_CFG" <(printf '%s' "$cfg"))
  ( umask 077 && printf '%s\n' "$merged" >"$PLUGIN_CFG.cairn-tmp" ) && mv "$PLUGIN_CFG.cairn-tmp" "$PLUGIN_CFG"
  chmod 600 "$PLUGIN_CFG"
  say "config  $PLUGIN_CFG (mode 600)"
  if [ -n "$SANDBOX" ]; then
    say "sandbox: skipped the claude-code bank changes"
    return
  fi
  api PATCH /v1/default/banks/claude-code/config "$(jq -n --arg r "$RETAIN_MISSION" --arg f "$REFLECT_MISSION" \
    '{updates: {retain_mission: $r, reflect_mission: $f}}')" >/dev/null
  say "bank    claude-code: retain_mission and reflect_mission set"
  if api GET /v1/default/banks/claude-code/mental-models/standing-lessons >/dev/null 2>&1; then
    say "ok      mental model standing-lessons exists"
  else
    api POST /v1/default/banks/claude-code/mental-models "$(jq -n --arg q "$LESSONS_QUERY" \
      '{id: "standing-lessons", name: "Standing lessons", source_query: $q}')" >/dev/null
    say "bank    claude-code: mental model standing-lessons created"
  fi
}

# rollback <backup dir>: uninstall the plugin, then restore settings.json and coding-agent.json byte for byte.
rollback() {
  [ -f "$1/settings.json" ] || die "$1 has no settings.json backup"
  [ -n "$TGZ" ] && [ -f "$TGZ" ] && npx --yes --package="$TGZ" hindsight-coding-agents uninstall claude-code </dev/null >/dev/null 2>&1 || true
  cp -p "$1/settings.json" "$SETTINGS"
  if [ -f "$1/coding-agent.json" ]; then cp -p "$1/coding-agent.json" "$PLUGIN_CFG"; else rm -f "$PLUGIN_CFG"; fi
  say "restored $SETTINGS and $PLUGIN_CFG from $1"
}

FAILS=0
pass() { say "PASS $*"; }
fail() { say "FAIL $*"; FAILS=$((FAILS + 1)); }

# ask <dir> <prompt>: one non-interactive session in dir with no built-in tools; prints its answer. The checks test
# delivery and search, not answer quality, so they use the cheapest model (about $0.15 a session in these repos).
ask() {
  (cd "$1" && claude -p "$2" --model haiku --tools "" --no-session-persistence --max-budget-usd 1 2>&1) || true
}

check() {
  local p path proj team teams names list cfg perms first="" out
  perms=$(jq -c '.permissions // {}' "$SETTINGS" 2>/dev/null || echo '{}')
  if printf '%s' "$perms" | jq -e '.deny | index("mcp__cairn-rules")' >/dev/null; then
    pass "cairn-rules: every tool denied"
  else
    fail "cairn-rules is not denied in $SETTINGS"
  fi
  for p in $PROJECTS; do
    proj=${p%%=*} path=${p#*=}
    [ -n "$first" ] || first=$path
    teams=$(project_field "$proj" teams)
    list=$(cd "$path" && claude mcp list 2>&1)
    names="hindsight cairn-company cairn-decisions cairn-rules cairn-project"
    for team in $teams; do names="$names cairn-team-$team"; done
    for team in $names; do
      if printf '%s\n' "$list" | grep -q "^$team: .*Connected"; then
        pass "$proj: $team connected"
      else
        fail "$proj: $team not connected"
      fi
      case $team in cairn-company|cairn-decisions|cairn-project|cairn-team-*)
        for t in $WRITE_TOOLS; do
          printf '%s' "$perms" | jq -e --arg x "mcp__${team}__$t" '.deny | index($x)' >/dev/null ||
            fail "$team: write tool $t is not denied"
        done ;;
      esac
    done
  done
  cfg=$(curl -s -H "Authorization: Bearer $(key)" "$HS/v1/default/banks/claude-code/config" |
    jq -r '.config.mcp_server_instructions // ""')
  if printf '%s' "$cfg" | grep -q 'Standing rules'; then
    fail "claude-code instructions still have a Standing rules section"
  else
    pass "claude-code instructions: no Standing rules section"
  fi
  if [ -f "$PLUGIN_CFG" ] && jq -e '.hooks.Stop' "$SETTINGS" >/dev/null 2>&1; then   # Stage B is installed
    if [ -n "$(find "$PLUGIN_CFG" -perm 600)" ] && jq -e '.bankId == "claude-code" and .retainTags == ["repo:{gitProject}"] and
        .sessionContext == ["mental_model:standing-lessons"] and .autoInject == "none" and .autoUpdate == false and
        .codebaseSurvey == false and .autoSeed == false and .writeTools == false and .gitIngest == "none" and (.apiToken | type) == "string"' "$PLUGIN_CFG" >/dev/null; then
      pass "plugin config: mode 600 with the spec's values"
    else
      fail "plugin config: not mode 600, or wrong values, in $PLUGIN_CFG"
    fi
    if (cd "$HOME" && claude mcp list 2>&1) | grep -q "^$PLUGIN_MCP: .*Connected"; then
      pass "the plugin's MCP server $PLUGIN_MCP is connected (its hooks advertise its tools)"
    else
      fail "the plugin's MCP server $PLUGIN_MCP is not connected, but its hooks advertise its tools"
    fi
    if api GET /v1/default/banks/claude-code/config | jq -e '.config.retain_mission and .config.reflect_mission' >/dev/null &&
        api GET /v1/default/banks/claude-code/mental-models/standing-lessons >/dev/null 2>&1; then
      pass "claude-code: both missions set, standing-lessons exists"
    else
      fail "claude-code: a mission or the standing-lessons mental model is missing"
    fi
  fi
  [ -n "$first" ] || { say "no --project given: skipped the session checks"; return; }
  out=$(ask "$first" "Without using any tool, quote verbatim the first sentence of rule KP1 from your pinned rules. Reply with the sentence only.")
  case $out in
    *"When company, team and project knowledge disagree"*) pass "pinned rules delivered (KP1 quoted with no tools)" ;;
    *) fail "pinned rules not delivered: $(printf '%s' "$out" | head -c 200)" ;;
  esac
  for p in $PROJECTS; do
    case ${p%%=*} in monster-hunter-wilds-builder) path=${p#*=} ;; *) continue ;; esac
    out=$(ask "$path" "Search the cairn-team-backend knowledge server for the backend rule about integration tests that need an environment variable. Reply with that rule's id only.")
    case $out in *BE1*) pass "team rule found by search (BE1)" ;; *) fail "team rule not found: $(printf '%s' "$out" | head -c 200)" ;; esac
    out=$(ask "$path" "Search the cairn-project knowledge server: which teams work on this project? Reply with the team names only, comma-separated.")
    case $out in *backend*frontend*infra*|*backend*infra*frontend*) pass "project knowledge found by search (its teams)" ;;
      *) fail "project knowledge not found: $(printf '%s' "$out" | head -c 200)" ;; esac
  done
}

if [ -n "$ROLLBACK" ]; then rollback "$ROLLBACK"; exit 0; fi
case $STAGE in a) stage_a ;; b) stage_b ;; esac
if [ "$CHECK" = 1 ]; then
  check
  [ "$FAILS" = 0 ] || die "$FAILS check(s) failed"
  say "ALL PASS"
fi
