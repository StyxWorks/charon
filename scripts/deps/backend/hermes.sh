#!/bin/bash
# Bump github.com/styxworks/hermes in the Charon backend by hand.
#
# Usage: scripts/deps/backend/hermes.sh [--test] [--provider NAME] [version]
#   version          a tag such as v0.15.0 (default: latest)
#   --test           also run the backend services tests, where the provider catalogue lives
#   --provider NAME  name a new provider in the suggested commit message, such as Bark

set -euo pipefail

MODULE_PATH="github.com/styxworks/hermes"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"

usage() {
    echo "Usage: $0 [--test] [--provider NAME] [version]" >&2
    exit 2
}

run_tests=false
version=latest
provider=""
while [[ $# -gt 0 ]]; do
    case "$1" in
        --test) run_tests=true ;;
        --provider)
            [[ $# -ge 2 && -n "$2" && "$2" != -* ]] || usage
            provider="$2"
            shift
            ;;
        v[0-9]* | latest) version="$1" ;;
        *) usage ;;
    esac
    shift
done

cd "$REPO_ROOT/backend"

if ! git diff --quiet HEAD -- go.mod go.sum; then
    echo "backend/go.mod or go.sum has uncommitted changes; commit or stash them first." >&2
    exit 1
fi

before="$(go list -m -f '{{.Version}}' "$MODULE_PATH")"

go get "$MODULE_PATH@$version"
go mod tidy
go mod verify

after="$(go list -m -f '{{.Version}}' "$MODULE_PATH")"
if [[ "$before" == "$after" ]]; then
    echo "Hermes is already at $after."
    exit 0
fi
echo "Hermes: $before -> $after"

# vet also compiles the tests, so a changed Hermes API shows up here.
go build ./...
go vet ./...

if "$run_tests"; then
    # Capped so that a runaway test cannot take the desktop down with it.
    systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 \
        go test -timeout 10m ./internal/services/...
fi

echo
git diff --stat -- go.mod go.sum
echo
echo "Suggested commit message:"
if [[ -n "$provider" ]]; then
    echo "  feat(notifications): add support for $provider provider and bump Hermes to $after"
else
    echo "  feat(notifications): bump Hermes to $after   # new setting; for a new provider use --provider"
    echo "  fix(deps): update module $MODULE_PATH to $after   # fixes only"
fi
