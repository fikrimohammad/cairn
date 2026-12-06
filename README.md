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
| `cairn run` | Run `sync` every 10 minutes until stopped |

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
check: agent             # mandatory only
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

## Syncing into Hindsight

`cairn sync` and `cairn run` read their settings from the environment:

| Variable | Value |
|---|---|
| `CAIRN_HINDSIGHT_URL` | Hindsight's address, e.g. `http://hindsight:8888` |
| `CAIRN_HINDSIGHT_KEY` | Hindsight's API key |
| `CAIRN_REPO` | the knowledge repo, `owner/name` |
| `CAIRN_GITHUB_TOKEN` | a token that can read that repo's releases |
| `CAIRN_STATE_DIR` | where state is kept (default `/cairn/state`) |

It only creates, changes or deletes banks whose id starts with `org-`. To run it as a container:

```sh
docker build -t cairn:<version> --build-arg VERSION=<version> -f deploy/cairn/Dockerfile .
```

To connect Claude Code to those banks, see `deploy/onboard.sh --help`.

## Contributing

Issues and pull requests are welcome. Before you push:

```sh
go vet ./... && go test -race ./...
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...
```

`git config core.hooksPath githooks` runs these checks on every push.

## License

[Apache-2.0](LICENSE)
