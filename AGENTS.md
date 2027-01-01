# AGENTS.md

Guidance for AI coding agents and contributors working in this repository.

## Overview

komit is a macOS CLI that sends the staged git diff to an OpenAI-compatible model, lets the
user pick a generated commit subject, then commits and pushes. Written in Go; UI uses
`charm.land/huh` and `bubbles`, flags use `github.com/spf13/pflag`.

## Setup

Requires macOS 15 (Sequoia) or later on Apple Silicon (`arm64`), Go 1.27.3 or later (see
`go.mod`), and `git` on `PATH`. Linting needs `golangci-lint` v2 (CI pins v2.15.0); Markdown
and changelog commands need Node.js for `npx`.

```sh
git clone https://github.com/ernilambar/komit.git
cd komit
go mod download
```

To try changes against a model, run any OpenAI-compatible server and point komit at it.
Export these or put them in a gitignored `.env`, which `scripts/dev.sh` loads:

```sh
KOMIT_BASE_URL=http://127.0.0.1:11434/v1
KOMIT_MODEL=gemma3:4b
```

All settings, the config file and precedence are documented in
[README.md](README.md#configuration).

## Commands

| Command                                | Purpose                                                   |
| -------------------------------------- | --------------------------------------------------------- |
| `scripts/dev.sh build`                 | Build `./komit` with a version from git                   |
| `scripts/dev.sh run [args]`            | Run from source, always with `--dry-run`, e.g. `run -n 2` |
| `scripts/dev.sh status`                | Check the configuration and model connection              |
| `scripts/dev.sh check`                 | Run gofmt, vet, `golangci-lint` and tests                 |
| `scripts/dev.sh install` / `uninstall` | Add or remove the binary in the Go bin directory          |
| `go test -race -cover ./...`           | Run tests                                                 |
| `gofmt -w .`                           | Format Go code                                            |
| `golangci-lint run`                    | Lint                                                      |
| `go mod tidy`                          | Tidy dependencies                                         |
| `npx prettier@3 --write "**/*.md"`     | Format Markdown                                           |

## Conventions

- **One file per concern, single `internal/app` package.** Root `main.go` only holds
  `version` and calls `app.Run`. Add new behavior to the matching file rather than creating
  a new package: `app.go` (flags, flow, exit codes), `config.go` (env and config file),
  `git.go` (git operations), `ai.go` (chat-completions client, system prompt), `clean.go`
  (subject cleanup), `prompt.go` (interactive selection), `status.go` (`komit status`).
- **Standard library first.** Do not add a dependency unless it clearly earns its place.
- **Subject rules live only in `clean.go`.** Model output goes through
  `cleanSubjects`/`cleanLine` (prefixes stripped); user-typed subjects go through
  `cleanInput` (prefixes rejected). When changing the rules, add or update table cases in
  `clean_test.go`.
- **Commit messages follow komit's own style:** plain imperative, one line, ≤72 characters,
  no trailing period, no Conventional Commit prefix, no body, e.g. `Add endpoint validation`.
- **Exit codes are a contract:** `0` success, `1` error, `130` cancelled. Return `int` from
  `Run()`; never call `os.Exit` outside `main`. A failed push must keep the commit.

## Changelog

Record user-facing changes in `CHANGELOG.md` with [flatlog](https://github.com/ernilambar/flatlog):
`npx @nilambar/flatlog@3.4.0 bullet "Added: ..."`. Allowed prefixes, in order: `Added:`,
`Changed:`, `Fixed:`. The first word after the prefix must be capitalized or backticked.
Check structure with `npx @nilambar/flatlog@3.4.0 validate`; an empty unreleased block is
only a warning. Release steps are in [CONTRIBUTING.md](CONTRIBUTING.md#releasing).

## Gotchas

- `Run()` refuses any platform except `darwin/arm64`. Keep that guard, and keep
  `GOARCH=arm64` with `-macos 15.0` in release builds.
- PR CI runs on Ubuntu, so it never runs the binary. Tests and the `--version` smoke test
  run on macOS 15 only in the release workflow.

## Quality gate

Run before declaring any task complete; every command must exit 0.

```sh
gofmt -l .            # must also print nothing
npx prettier@3 --check "**/*.md"
go vet ./...
golangci-lint run
go test -race -cover ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w -macos 15.0" -o /tmp/komit .
/tmp/komit --version
```
