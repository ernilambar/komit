#!/usr/bin/env bash
# Local development helper. Run from anywhere: scripts/dev.sh <command> [args]
set -euo pipefail

cd "$(dirname "$0")/.."

# hw.optional.arm64 stays 1 on Apple Silicon under Rosetta, where uname -m
# reports x86_64.
if [[ "$(uname -s)" != "Darwin" || "$(sysctl -n hw.optional.arm64 2>/dev/null || echo 0)" != "1" ]]; then
	echo "komit requires macOS 15 or later on Apple Silicon" >&2
	exit 1
fi

# Load KOMIT_* settings from .env (gitignored) if present.
if [[ -f .env ]]; then
	set -a
	# shellcheck disable=SC1091
	source .env
	set +a
fi

version="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
ldflags="-X main.version=${version} -macos 15.0"

usage() {
	cat <<EOF
Usage: scripts/dev.sh <command> [args]

Commands:
  build          Build ./komit with version ${version}
  run [args]     Run from source in dry-run mode (e.g. run -n 2)
  status         Run 'komit status' from source
  check          gofmt, go vet, golangci-lint, go test
  install        Install to \$(go env GOPATH)/bin
  uninstall      Remove the go-installed binary, leaving any Homebrew copy
EOF
}

cmd="${1:-}"
[[ $# -gt 0 ]] && shift

case "$cmd" in
build)
	go build -trimpath -ldflags="$ldflags" -o komit .
	./komit --version
	;;
run)
	go run -ldflags="$ldflags" . --dry-run "$@"
	;;
status)
	go run -ldflags="$ldflags" . status
	;;
check)
	unformatted="$(gofmt -l .)"
	if [[ -n "$unformatted" ]]; then
		echo "Run gofmt on:"
		echo "$unformatted"
		exit 1
	fi
	go vet ./...
	golangci-lint run
	go test -race -cover ./...
	;;
install)
	go install -trimpath -ldflags="$ldflags" .
	;;
uninstall)
	bin="$(go env GOBIN)"
	[[ -n "$bin" ]] || bin="$(go env GOPATH)/bin"
	target="$bin/komit"
	prefix="$(brew --prefix 2>/dev/null || true)"
	if [[ -L "$target" || ( -n "$prefix" && "$target" == "$prefix"/* ) ]]; then
		echo "refusing: $target is not a go-installed binary; use the owning package manager" >&2
		exit 1
	fi
	if [[ -e "$target" ]]; then
		rm -f "$target"
		echo "removed $target"
	else
		echo "not installed at $target"
	fi
	if other="$(command -v komit)"; then
		echo "komit now resolves to $other"
	fi
	;;
*)
	usage
	[[ -z "$cmd" || "$cmd" == "-h" || "$cmd" == "--help" ]] || exit 1
	;;
esac
