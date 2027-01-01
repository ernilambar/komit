# Changelog

## X.X.X - YYYY-MM-DD

- Changed: Suggested subjects name a file only when it is the point of the change
- Changed: Suggested subjects aim for 50 characters and state only what the diff shows

## 0.1.18 - 2026-12-30

- Changed: Show the commit hash in brackets in the commit result line

## 0.1.17 - 2026-12-30

- Changed: Commit and push print one result line each instead of raw git output
- Fixed: `-y` no longer writes git output to stdout

## 0.1.16 - 2026-12-30

- Fixed: Strip control and invisible characters from commit subjects and reject them in custom input

## 0.1.15 - 2026-12-25

- Changed: Retry without `reasoning_effort` when the server rejects its value
- Fixed: Refuse to push to a differently named upstream, such as `feature` tracking `origin/main`
- Fixed: Keep backticks, quotes and asterisks that do not wrap the whole subject

## 0.1.14 - 2026-12-21

- Added: `--hint` flag for extra guidance to the model

## 0.1.13 - 2026-12-21

- Added: `api_key_env` config key to read the API key from a named environment variable

## 0.1.12 - 2026-12-13

- Changed: Show staged files with status and total line counts
- Fixed: `komit status` with providers that have no /models endpoint or require a key for it

## 0.1.11 - 2026-12-09

- Fixed: `komit status` rejects unexpected arguments

## 0.1.10 - 2026-12-08

- Changed: Offer manual entry when subject generation fails
- Changed: Send up to 8 KB of staged diff to the model
- Fixed: Reject stdin from /dev/null as non-interactive
- Fixed: Never use a subject from a reply cut off by the token limit

## 0.1.9 - 2026-12-07

- Added: Count and push config keys
- Added: `komit status` shows count and push
- Changed: -n defaults to 1 and accepts only 1 or 2
- Changed: With two subjects, the second is a shorter, broader version of the first
- Fixed: -n 2 and -y can be combined with --dry-run

## 0.1.8 - 2026-11-30

- Changed: Config file is now config.toml
- Changed: `komit status` marks the config file as found or not found

## 0.1.7 - 2026-11-30

- Added: -d short flag for --dry-run
- Fixed: --dry-run -a no longer stages changes

## 0.1.6 - 2026-11-30

- Fixed: Subjects describe the whole diff, not one part of it

## 0.1.5 - 2026-11-29

- Added: Config file at ~/.config/komit/config.json, overridden by KOMIT_* env vars
- Added: `komit status` shows whether each setting came from env or the config file
- Added: Warn when the config file holds api_key and is readable by other users

## 0.1.4 - 2026-11-28

- Fixed: Reasoning models hitting the token limit
- Fixed: Push on a detached HEAD or renamed upstream
- Fixed: OpenAI reasoning models rejecting max_tokens or temperature
- Fixed: Invalid flags exit with code 1, not 2
- Fixed: Diff truncation with color.ui=always

## 0.1.3 - 2026-11-28

- Changed: Split the 4 KB diff budget evenly across staged files so every file keeps its header
- Changed: Regenerate asks for new subjects instead of repeating the same list
- Changed: Leave source maps, SVGs, dist, vendor and snapshot files out of the diff
- Changed: Cap the staged file list sent to the model at 50 files

## 0.1.2 - 2026-11-28

- Added: KOMIT_REASONING_EFFORT to set the model's reasoning effort, e.g. none for faster replies
- Added: Suggest KOMIT_REASONING_EFFORT=none when the reply hits the token limit
- Changed: Send at most 4 KB of the staged diff to the model
- Changed: Ask the model for a short, deterministic reply and regenerate only when requested

## 0.1.1 - 2026-11-27

- Added: Press e to edit a suggestion and r to regenerate
- Added: Show a spinner while generating subjects
- Added: Unversioned release archive for a stable latest download URL
- Fixed: Send the full staged diff when run from a subdirectory
- Fixed: Reject unexpected arguments instead of committing
- Fixed: Drop model preamble and stray text from suggestions

## 0.1.0 - 2026-11-27

- Added: Generate commit subjects from the staged diff with an OpenAI-compatible model
- Added: Subject picker with regenerate and write-your-own options
- Added: `komit status` to check configuration and server connectivity
- Added: Flags for staging all changes, dry run, skipping the push, candidate count, and model override
