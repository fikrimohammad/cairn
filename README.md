# cairn

cairn turns a team's written engineering knowledge into what coding agents receive. It works on a separate,
private **knowledge repo** of Markdown rules and decisions, and delivers it to [Hindsight](https://hindsight.ai)
banks that Claude Code reads:

- **validate** a knowledge repo on every PR: front matter, rule ids, the pinned-rule budget, secrets, links, proposals;
- **bundle** a tagged release of it into a checksummed tarball;
- **sync** the latest release into Hindsight, touching only banks whose id starts with `org-`;
- **route** decided proposals into place inside the PR;
- **onboard** an engineer's Claude Code: pinned rules and knowledge search per repo, optional session capture.

This repo holds only code. Rules live in the knowledge repo.

## A knowledge repo

```
company/            rules for every project
teams/<team>/       rules for one team
projects/<p>/       project.md (teams: [...], repos: [owner/name]) and project rules
decisions/          rejected/, deferred/, superseded/ records
proposals/          proposals under review
```

Each document has front matter (`tier: mandatory | recommended | reference`, `decided`, and for mandatory rules
`review_by` and `check`) and one bullet per rule: `- ABC1. Rule text.` Mandatory rules are pinned into every session
of the projects they reach, within the 4,000-character limit of Hindsight's MCP server instructions; the rest are
found by search.

Its CI calls the reusable workflows here, pinned by commit SHA:

```yaml
# .github/workflows/validate.yml
on:
  pull_request:
    types: [opened, synchronize, reopened, labeled, unlabeled]
  push:
    branches: [main]
jobs:
  validate:
    uses: fikrimohammad/cairn/.github/workflows/knowledge-validate.yml@<sha>
    with:
      cairn-ref: <sha>
      require-decided: ${{ contains(github.event.pull_request.labels.*.name, 'proposals') }}

# .github/workflows/release.yml
on:
  push:
    tags: ["v*"]
permissions:
  contents: write
jobs:
  release:
    uses: fikrimohammad/cairn/.github/workflows/knowledge-release.yml@<sha>
    with:
      cairn-ref: <sha>
```

Releases are tagged `vYYYY.MM.DD[.N]`.

## Commands

```
go run ./cmd/cairn validate --root <knowledge repo> [--require-decided]
go run ./cmd/cairn bundle   --root <knowledge repo> --tag v2026.12.04 --out dist
go run ./cmd/cairn route    --root <knowledge repo> [--dry-run]
go run ./cmd/cairn sync     [--tag <tag>] [--verify-only]     # reads CAIRN_* from the environment
go run ./cmd/cairn run                                         # sync every 10 minutes until SIGTERM
deploy/onboard.sh --help
```

`sync` and `run` read `CAIRN_HINDSIGHT_URL`, `CAIRN_HINDSIGHT_KEY`, `CAIRN_REPO` (the knowledge repo, `owner/name`),
`CAIRN_GITHUB_TOKEN` (read-only access to that repo's releases) and `CAIRN_STATE_DIR` (default `/cairn/state`).

The container image runs `cairn run`:

```
docker build -t cairn:<version> --build-arg VERSION=<version> -f deploy/cairn/Dockerfile .
```

## Development

```
go vet ./... && go test -race ./...
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...
GOOS=darwin GOARCH=arm64 go build ./...
git config core.hooksPath githooks      # pre-push: no direct push to main; vet and tests
```

In a knowledge repo clone, `git config core.hooksPath <this checkout>/githooks` runs `cairn validate` before each push.
