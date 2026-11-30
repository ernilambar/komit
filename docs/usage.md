# Usage

Configuration, flags, examples, status checks, and what gets sent to the model.

## Configuration

komit reads settings from `~/.config/komit/config.toml` (or `$XDG_CONFIG_HOME/komit/config.toml`). The file is read on every run, so edits apply in every open terminal without re-sourcing your shell.

Run `komit config edit` to open the file in your editor. It is created from a commented template, with mode `600`, when missing. The editor is `$VISUAL`, then `$EDITOR`, then `open -W -t`. After the editor closes, komit re-reads the file and exits 1 if it has a syntax error or an unknown key, so you can fix it and run the command again.

A hosted provider, with everything in one file:

```toml
base_url = "https://api.openai.com/v1"
model = "gpt-5-mini"
api_key = "sk-..."
```

```sh
chmod 600 ~/.config/komit/config.toml
```

komit warns when the file contains `api_key` and is readable by other users.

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
| `reasoning_effort` | `KOMIT_REASONING_EFFORT` | No | Sent as `reasoning_effort` when set; use `none` to make reasoning models faster and cheaper |

Precedence, first non-empty value wins: `--model` flag, then environment variable, then config file.

- Set `KOMIT_CONFIG` to use a different file path. A missing file at that path is an error.
- Unknown keys are rejected, so a typo such as `baseUrl` fails instead of being ignored.
- Prefer the key out of the file? Leave `api_key` out and export `KOMIT_API_KEY` instead.
- An exported `KOMIT_*` variable overrides the file. When moving to the file, remove old `export KOMIT_*` lines from your shell profile; `komit status` shows where each value came from.

komit exits with an error if a required setting is missing.

## Running komit

```sh
komit [flags]
komit status
komit config edit
```

Stage changes, then run `komit`. It sends the staged diff to the model, shows the candidates, commits the one you pick, and pushes the branch (`git push -u origin HEAD` if it has no upstream).

The menu offers the generated subjects, `↻ Regenerate`, and `✎ Write my own` (submit empty to go back). Press `e` to edit the highlighted subject, or `r` to regenerate. `Esc` or `Ctrl+C` cancels without committing.

### Flags

| Flag | Description |
|---|---|
| `-a`, `--all` | Stage all changes first, including untracked files (`git add -A`) |
| `-y`, `--yes` | Commit the first suggestion without prompting |
| `-n`, `--count <n>` | Number of candidates, 1–5 (default 2). Cannot be combined with `-y` unless `-n 1` |
| `-d`, `--dry-run` | Print the candidates and exit without committing. With `-a`, previews all changes without staging them |
| `--no-push` | Commit without pushing |
| `--model <name>` | Override `KOMIT_MODEL` and `model` |
| `-V`, `--version` | Print version and exit |
| `-h`, `--help` | Print help and exit |

Short flags can be combined, e.g. `-ay`.

### Examples

```sh
komit                  # pick from 2 candidates, commit, push
komit -a -n 4          # stage all changes, pick from 4 candidates
komit -ay              # stage, commit the first suggestion, push
komit --dry-run        # preview candidates only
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

✓ Server reachable        42ms
✓ Model available
✓ Generation works        810ms
```

Server and model problems are warnings; missing required config or a failed generation check exits 1.

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | Error: unsupported platform, invalid flags, missing config, nothing staged, server unreachable, commit or push failed |
| `130` | Cancelled in the interactive prompt |

If the push fails, the commit is kept.

## What gets sent

- `git diff --cached --name-status`, capped at 50 files with a count of the rest.
- The staged diff with one line of context, capped at 4 KB and split evenly across files, so every file keeps its header and a share of its hunks. Changes to `*.lock`, `package-lock.json`, `go.sum`, `*.min.*`, `*.map` and `*.svg` files, and to `dist/`, `vendor/` and `__snapshots__/` directories, are left out.
- On regenerate, the subjects already rejected, with sampling loosened so the new list differs.

Back: [README](../README.md).
