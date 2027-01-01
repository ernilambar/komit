# Contributing

See [AGENTS.md](AGENTS.md) for setup, commands, conventions and the quality gate.

## Pull requests

1. Create a branch (fork first if you lack write access).
2. Make your changes, one concern per pull request, and pass the quality gate.
3. Open a pull request explaining what changed and why.

Report bugs through [GitHub issues](https://github.com/ernilambar/komit/issues).

## Releasing

1. Promote the unreleased changelog block: `npx @nilambar/flatlog@3.4.0 release <version>`.
2. Validate it: `npx @nilambar/flatlog@3.4.0 validate <version>`. This requires the topmost
   version to match and no unreleased block, so run it only after step 1.
3. Commit, then push a `v<version>` tag. The release workflow tests, builds, publishes the
   GitHub release and bumps the Homebrew tap.
4. Start the next block: `npx @nilambar/flatlog@3.4.0 next`.
