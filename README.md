# komit

A CLI that writes your commit subject with an AI model, then commits and pushes.

[![Latest release](https://img.shields.io/github/v/release/ernilambar/komit?style=flat&logo=github&label=release&color=007ec6)](https://github.com/ernilambar/komit/releases/latest)
[![CI](https://img.shields.io/github/actions/workflow/status/ernilambar/komit/lint.yml?branch=main&style=flat&logo=github&label=CI)](https://github.com/ernilambar/komit/actions/workflows/lint.yml)
[![macOS 15 or later, Apple Silicon](https://img.shields.io/badge/macOS%2015%2B-Apple%20Silicon-007ec6?style=flat&logo=apple)](#install)
[![License](https://img.shields.io/github/license/ernilambar/komit?style=flat&label=License&color=007ec6)](LICENSE)

**komit pushes to the remote after every commit by default. Pass `--no-push` or set `push = false` in the config file to commit only.**

Subjects follow one style: plain imperative mood, single line, at most 72 characters, no trailing period, no Conventional Commit prefix, no body.

Requires macOS 15 (Sequoia) or later on Apple Silicon, [git](https://git-scm.com) on `PATH`, and an OpenAI-compatible chat-completions endpoint.

## Install

### Homebrew (recommended)

```sh
brew install ernilambar/tap/komit
```

The formula lives in [ernilambar/homebrew-tap](https://github.com/ernilambar/homebrew-tap). No separate `brew tap` is needed: the fully qualified name taps it on first use.

Upgrade:

```sh
brew upgrade komit
```

### Prebuilt binary

Each release on the [releases page](https://github.com/ernilambar/komit/releases) ships a `komit-darwin-arm64.tar.gz` archive. Download the latest, extract, and move `komit` onto your `PATH`:

```sh
curl -LO https://github.com/ernilambar/komit/releases/latest/download/komit-darwin-arm64.tar.gz
tar -xzf komit-darwin-arm64.tar.gz
sudo mv komit /usr/local/bin/
```

For a specific release, download `komit-v<version>-darwin-arm64.tar.gz` from that release instead.

### From source

Requires Go 1.27.3 or later:

```sh
go install github.com/ernilambar/komit@latest
```

`go install` drops the binary in `$(go env GOPATH)/bin`, which must be on your `PATH`.

## Configuration

komit reads settings from `~/.config/komit/config.toml` (or `$XDG_CONFIG_HOME/komit/config.toml`). The file is read on every run, so edits apply in every open terminal without re-sourcing your shell.

Run `komit status` to see the path komit reads, then edit the file in any editor. komit rejects syntax errors and unknown keys.

A hosted provider, with the key read from `OPENAI_API_KEY`:

```toml
base_url = "https://api.openai.com/v1"
model = "gpt-5-mini"
api_key_env = "OPENAI_API_KEY"
```

```sh
export OPENAI_API_KEY=sk-...
```

Or keep the key in the file itself (`chmod 600` it first):

```toml
base_url = "https://api.openai.com/v1"
model = "gpt-5-mini"
api_key = "sk-..."
```

```sh
chmod 600 ~/.config/komit/config.toml
```

A local server such as Ollama needs no key:

```toml
base_url = "http://127.0.0.1:11434/v1"
model = "gemma3:4b"
```

| File key | Env override | Required | Description |
|---|---|---|---|
| `base_url` | `KOMIT_BASE_URL` | Yes | OpenAI-compatible API base URL, e.g. `http://127.0.0.1:11434/v1` |
| `model` | `KOMIT_MODEL` | Yes, unless `--model` is passed | Model name |
| `api_key` | `KOMIT_API_KEY` | No | Sent as `Authorization: Bearer` when set |
| `api_key_env` | — | No | Name of an environment variable holding the key, e.g. `OPENAI_API_KEY`; set only one of `api_key` and `api_key_env` |
| `reasoning_effort` | `KOMIT_REASONING_EFFORT` | No | Sent as `reasoning_effort` when set; use the lowest value the model accepts, e.g. `none` or `minimal`, to make reasoning models faster and cheaper. If the server rejects the value, komit retries without it |
| `count` | — | No | Number of candidates, 1 or 2 (default 1) |
| `push` | — | No | Push after committing (default `true`) |

Precedence, first non-empty value wins: `--model` flag, then environment variable, then config file.
For the key, `KOMIT_API_KEY` wins over the file; otherwise the file supplies `api_key` or the value of the variable named by `api_key_env`. Setting both `api_key` and `api_key_env` is an error.

For `count` and `push`, flags override the file, which overrides the default (`count` 1, `push` true). These two keys have no environment variable: use `-n`/`--count` and `--push`/`--no-push`.

- Set `KOMIT_CONFIG` to use a different file path. A missing file at that path is an error.
- Unknown keys are rejected, so a typo such as `baseUrl` fails instead of being ignored.
- Prefer the key out of the file? Set `api_key_env = "OPENAI_API_KEY"` and export `OPENAI_API_KEY`; komit warns if it is unset. Switching providers then changes only `base_url`, `model`, and `api_key_env` in the one file, keeping each provider's key in its own environment variable.
- An exported `KOMIT_*` variable overrides the file. When moving to the file, remove old `export KOMIT_*` lines from your shell profile; `komit status` shows where each value came from, including `(env OPENAI_API_KEY)` for `api_key_env`.

komit exits with an error if a required setting is missing.

## Usage

```sh
komit [flags]
komit status
```

Stage changes, then run `komit`. It sends the staged diff to the model, shows the candidates, commits the one you pick, and pushes the branch (`git push -u origin HEAD` if it has no upstream).

Before committing, komit checks that the branch can be pushed. It stops if there is neither an upstream nor an `origin` remote, or if the branch tracks a differently named one, such as `feature` created from `origin/main`. Run `git push -u origin HEAD` to give the branch its own upstream, or pass `--no-push`. If the different name is deliberate, set `git config push.default upstream`.

Before the menu, komit prints a staged-change summary: the file count and total insertions and deletions, followed by one row per file with its status (`A`, `M`, `D`, `R`). Rows are capped at 10, while the header still counts every staged file. With `-y` the summary goes to stderr and the subject to stdout, so command substitution keeps only the subject. `--dry-run` prints no summary, keeping its output parseable.

After committing and pushing, komit prints one result line each on stderr:

```
✓ Committed abc1234  Fix login validation
✓ Pushed main → origin/main
```

Git's own output, including hook output, is streamed live to stderr, so stdout holds only the subject with `-y`.

The menu offers the generated subjects, `↻ Regenerate`, and `✎ Write my own` (submit empty to go back). Press `e` to edit the highlighted subject, or `r` to regenerate. `Esc` or `Ctrl+C` cancels without committing.

### Flags

| Flag | Description |
|---|---|
| `-a`, `--all` | Stage all changes first, including untracked files (`git add -A`) |
| `-y`, `--yes` | Commit the first suggestion without prompting |
| `-n`, `--count <n>` | Number of candidates, 1 or 2 (default 1, or `count`). With 2, the first is specific and the second shorter and broader. Cannot be combined with `-y` unless `-n 1` or `--dry-run`; `-y` uses 1, ignoring `count` from the config file |
| `-d`, `--dry-run` | Print the candidates and exit without committing. With `-a`, previews all changes without staging them |
| `--push` | Push after committing, overriding `push = false` |
| `--no-push` | Commit without pushing, overriding `push = true` |
| `--model <name>` | Override `KOMIT_MODEL` and `model` |
| `--hint <text>` | Extra guidance for the model, such as the intent of the change or a naming preference. Advisory only; the subject rules still apply |
| `-V`, `--version` | Print version and exit |
| `-h`, `--help` | Print help and exit |

Short flags can be combined, e.g. `-ay`.

### Examples

```sh
komit                  # generate a subject, commit, push
komit -a -n 2          # stage all changes, pick from 2 candidates
komit -ay              # stage, commit the first suggestion, push
komit --dry-run        # preview candidates only
komit --hint="pure refactor, no behavior change"
```

The interactive menu needs a terminal. In scripts or with piped stdin, use `-y` or `--dry-run`.

### Status

`komit status` prints the configuration and checks the server:

```
$ komit status
Config     /Users/you/.config/komit/config.toml (found)
Base URL   http://127.0.0.1:11434/v1 (file)
Model      gemma3:4b (env)
API key    not set
Reasoning  not set
Count      2 (file)
Push       true

✓ Server reachable        42ms
✓ Model available
✓ Generation works        810ms
```

Server and model problems are warnings; missing required config or a failed generation check exits 1. Providers that have no `/models` endpoint, or that reject the API key for it, show a warning and fall back to the generation check.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | Error: unsupported platform, invalid flags, missing config, nothing staged, branch cannot be pushed, server unreachable, commit or push failed |
| `130` | Cancelled at a prompt (Esc or Ctrl+C) or during generation (Ctrl+C) |

If the push fails, the commit is kept.

## What gets sent

- `git diff --cached --name-status`, capped at 50 files with a count of the rest.
- The staged diff with one line of context, capped at 8 KB and split evenly across files, so every file keeps its header and a share of its hunks. Changes to `*.lock`, `package-lock.json`, `pnpm-lock.yaml`, `bun.lockb`, `go.sum`, `*.min.*`, `*.map` and `*.svg` files, and to `dist/`, `vendor/` and `__snapshots__/` directories, are left out.
- On regenerate, the subjects already rejected, with sampling loosened so the new list differs.
- The text passed with `--hint`, used for intent and naming without overriding the subject rules.

8 KB is roughly 2.3k tokens. An Ollama context window below 4096 tokens (older or customized setups) can overflow and drop the start of the prompt; set `OLLAMA_CONTEXT_LENGTH=4096` and restart the server to raise it.

## License

[MIT](LICENSE) © [Nilambar Sharma](https://www.nilambar.net)
