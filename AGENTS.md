# AGENTS.md

Guidance for AI coding agents working in this repository.

## Overview

komit is a macOS CLI that sends the staged git diff to an OpenAI-compatible model, lets the
user pick a generated commit subject, then commits and pushes. Supported platform: macOS 15
(Sequoia) or later on Apple Silicon (`arm64`). `main.go` is a thin entry point; all
other code lives in `internal/app`. UI uses `charm.land/huh` and `bubbles`, flags use
`github.com/spf13/pflag`.

## Setup

Requires macOS 15 (Sequoia) or later on Apple Silicon (`arm64`), Go 1.27.3 or later (see
`go.mod`), and `git` on `PATH`.

```sh
go mod download
export KOMIT_BASE_URL=http://127.0.0.1:11434/v1
export KOMIT_MODEL=gemma3:4b
export KOMIT_API_KEY=            # optional; sent as Authorization: Bearer
export KOMIT_REASONING_EFFORT=   # optional; sent as reasoning_effort, e.g. none
```

Settings can also live in `~/.config/komit/config.toml` (keys `base_url`, `model`,
`api_key`, `api_key_env`, `reasoning_effort`, `count`, `push`; path override
`KOMIT_CONFIG`). Env vars override the file. `api_key_env` names an environment variable
holding the key and is mutually exclusive with `api_key`; `KOMIT_API_KEY` overrides both.
`count` and `push` have no env vars; `-n` and `--push`/`--no-push` override them.
`scripts/dev.sh` also loads `KOMIT_*` variables from a gitignored `.env` file. No build
step is required before running; use `scripts/dev.sh build` for a versioned binary.

## Commands

```sh
GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w -macos 15.0" -o komit .
go test -race -cover ./...
gofmt -l .
go vet ./...
golangci-lint run
go mod tidy
npx prettier@3 --write "**/*.md"
```

There is no separate typecheck; `go vet ./...` and `go build ./...` cover compilation and
static analysis.

## Conventions

- **One file per concern, single `internal/app` package.** Root `main.go` only holds
  `version` and calls `app.Run`. Keep the existing split in `internal/app`: `app.go`
  (flags, flow, exit codes), `config.go` (env and config file), `git.go` (git operations),
  `ai.go` (chat-completions client), `clean.go` (subject cleanup), `prompt.go` (interactive
  selection), `status.go` (`komit status`). Add new behavior to the matching file rather
  than creating a new package.
- **Standard library first.** Do not add a dependency unless it clearly earns its place
  (see `CONTRIBUTING.md`). Keep `go.mod` tidy and minimal.
- **Subject rules live only in `clean.go`.** Model output goes through
  `cleanSubjects`/`cleanLine` (prefixes stripped); user-typed subjects go through
  `cleanInput` (prefixes rejected): plain imperative, one line, ≤72 characters, no
  trailing period, no Conventional Commit prefix, no body. When changing these rules, add
  or update table cases in `clean_test.go`. Repo commit messages use the same style, e.g.
  `Add scripts`.
- **Target macOS 15+ on Apple Silicon.** Keep the guard at the top of `Run()`, and keep
  `GOARCH=arm64` with `-macos 15.0` in release builds.
- **Exit codes are a contract.** Return `int` from `Run()` and use exit codes `0` success,
  `1` error, `130` cancelled (see `README.md`). Never call `os.Exit` outside `main`. A failed
  push must keep the commit.
- **Changelog.** `CHANGELOG.md` is maintained with
  [flatlog](https://github.com/ernilambar/flatlog) 3.4.x. Record user-facing
  changes with `npx @nilambar/flatlog@3.4.0 bullet "Added: ..."` (allowed prefixes: `Added:`,
  `Changed:`, `Fixed:`; bullets are grouped in that order, and the first word after the
  prefix must be capitalized or backticked, e.g. `` `komit status` ``). Promote the
  unreleased block with `npx @nilambar/flatlog@3.4.0 release <version>` before tagging, then run
  `npx @nilambar/flatlog@3.4.0 next` to start the next block. `npx @nilambar/flatlog@3.4.0 validate`
  checks structure at any time; an empty unreleased block is only a warning.

## Releases

1. Add pending entries under the unreleased block, then promote them:
   `npx @nilambar/flatlog@3.4.0 release <version>`.
2. Validate the changelog: `npx @nilambar/flatlog@3.4.0 validate <version>`. This also requires
   the topmost version to match `<version>` and no unreleased block, so run it only after
   promoting the release.

## Quality gate

Run before declaring any task complete; every command must exit 0.

```sh
gofmt -l .            # must print nothing
go vet ./...
go test -race -cover ./...
GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w -macos 15.0" -o /tmp/komit .
/tmp/komit --version
npx prettier@3 --check "**/*.md"
```

PR CI lints, tests and cross-builds on Ubuntu. Tests and the `--version` smoke test run on
macOS 15 (Apple Silicon) only in the release workflow, before the build. Run `scripts/dev.sh check` for the gofmt/vet/test subset locally.
