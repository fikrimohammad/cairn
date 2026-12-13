# cairn

Turn a team's written engineering knowledge into what coding agents receive: validate, release and sync it into Hindsight.

Rules, conventions and decisions live as Markdown in a **knowledge repo**. cairn checks every change to it, packages
each tagged version as a release, and keeps [Hindsight](https://hindsight.ai) banks in step with the latest release.
Claude Code then gets the mandatory rules in every session and finds the rest by search.

## Install

Go 1.26 or later:

```sh
go install github.com/fikrimohammad/cairn/cmd/cairn@latest
```

## Usage

Check a knowledge repo:

```console
$ cairn validate --root ~/src/my-knowledge
ok: 22 documents, 182 rules
```

A problem is reported by check, file and line, and the command exits 1:

```console
$ cairn validate --root ~/src/my-knowledge
V9 teams/backend/api.md:8: looks like a github token: remove it, or reword if it isn't one

1 finding(s)
```

Build a release bundle for a tag:

```console
$ cairn bundle --root ~/src/my-knowledge --tag v2026.12.06 --out dist
bundle-v2026.12.06.tar.gz: 7 banks, 21 documents, 3 chains
```

### Commands

| Command | What it does |
|---|---|
| `cairn validate --root <dir>` | Check front matter, rule ids, the pinned-rule budget, links, secrets and proposals |
| `cairn bundle --root <dir> --tag <tag>` | Validate, then write `bundle-<tag>.tar.gz` and its `.sha256` |
| `cairn route --root <dir> [--dry-run]` | Move decided proposals to where their decision puts them |
| `cairn sync [--tag <tag>] [--verify-only]` | Apply the latest release to Hindsight |
| `cairn promote [--dry-run]` | Turn the week's captured lessons into proposals and open the PRs (`--dry-run` prints them) |
| `cairn scan [--bank <bank>]...` | Scan banks for secrets and contact details (default: the personal bank and every `org-` bank); prints labels and ids, never values |
| `cairn scan --reviewed` | Mark the last scan's hits as reviewed, after the engineer checked them |
| `cairn status` | One screen: applied release, last sync, promotion and scan, open proposals PRs, Hindsight health; `!` marks what needs attention |
| `cairn run` | Run `sync` every 10 minutes, `scan` every Monday at 06:30 when `CAIRN_SCAN=weekly`, and `promote` every Monday at 07:00 when `CAIRN_PROMOTE=weekly`, until stopped |

## The knowledge repo

```
company/          rules for every project
teams/<team>/     rules for one team
projects/<p>/     project.md (teams: [...], repos: [owner/name]) and project rules
decisions/        rejected, deferred and superseded records
proposals/        proposals under review
```

Each document has front matter and one bullet per rule:

```markdown
---
tier: mandatory          # mandatory | recommended | reference
decided: 2026-12-06
review_by: 2027-06-06    # mandatory only, at most 6 months after decided
---

# Service security

- SEC3. Every handler that takes an object id from the caller checks that the caller may access that object.
```

Mandatory rules are pinned into every session of the projects they apply to. Recommended and reference rules are
found by search.

### CI for the knowledge repo

Call cairn's reusable workflows, pinned to one commit, and pass the same commit as `cairn-ref`:

```yaml
# .github/workflows/validate.yml
on:
  pull_request:
  push:
    branches: [main]
jobs:
  validate:
    uses: fikrimohammad/cairn/.github/workflows/knowledge-validate.yml@<sha>
    with:
      cairn-ref: <sha>
```

`knowledge-release.yml` publishes a release for each `v*` tag; its caller needs `permissions: contents: write`.
`knowledge-route.yml` routes decided proposals inside a PR, and `knowledge-tag.yml` tags a merged `proposals` PR;
both act as the cairn bot App and take its `app-id` and `app-key` secrets. Pass `auto: true` to
`knowledge-validate.yml` on the promotion bot's auto PRs (branch `promotion/<date>-auto`) to add V15.

## Syncing into Hindsight

`cairn sync` and `cairn run` read their settings from the environment:

| Variable | Value |
|---|---|
| `CAIRN_HINDSIGHT_URL` | Hindsight's address, e.g. `http://hindsight:8888` |
| `CAIRN_HINDSIGHT_KEY` | Hindsight's API key |
| `CAIRN_REPO` | the knowledge repo, `owner/name` |
| `CAIRN_GITHUB_TOKEN` | a token that can read that repo's releases |
| `CAIRN_STATE_DIR` | where state is kept (default `/cairn/state`) |

Sync only creates, changes or deletes banks whose id starts with `org-`. To run it as a container:

```sh
docker build -t cairn:<version> --build-arg VERSION=<version> -f deploy/cairn/Dockerfile .
```

To connect Claude Code to those banks, see `deploy/onboard.sh --help`.

## Promotion

`cairn promote` turns lessons captured in the engineer's sessions into proposed rules:

1. It creates or refreshes `standing-lessons-<project>` on the personal bank, one per project, from that project's
   repos' sessions. These mental models are the only thing cairn writes there.
2. It secret-scans each export and keeps only those that changed since the last run.
3. It files them in `org-inbox-<team>` and builds that inbox's digest.
4. One LLM call classifies every digest item against the latest release.
5. A risk gate splits the proposals: low risk goes to an auto PR, which the bot merges and tags once `validate`
   passed on its own commit and on the routed head; high risk goes to an expert PR (at most 5) for the engineer.

On top of the sync settings it reads:

| Variable | Value |
|---|---|
| `CAIRN_TEAM` | the engineer's team id |
| `CAIRN_LLM_API_KEY` | the key of an OpenAI-compatible endpoint with structured output |
| `CAIRN_LLM_BASE_URL`, `CAIRN_LLM_MODEL` | default OpenCode Go and `claude-haiku-5-5` |
| `CAIRN_PERSONAL_BANK` | the bank sessions are captured in (default `claude-code`) |
| `CAIRN_BOT_APP_ID`, `CAIRN_BOT_KEY_FILE` | the cairn bot App, for every run but `--dry-run` |
| `CAIRN_PROMOTE` | `weekly` to schedule it in `cairn run` |

Each run is recorded in `promotion.json` in the state directory.

## Contributing

Issues and pull requests are welcome. Before you push:

```sh
go vet ./... && go test -race ./...
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...
```

`git config core.hooksPath githooks` runs these checks on every push.

## License

[Apache-2.0](LICENSE)
