#!/bin/bash
# Bump github.com/styxworks/hermes and its direct submodules (e.g.
# providers/matrix/e2ee, providers/mqtt) in the Charon backend by hand.
#
# Submodules are versioned independently from the root module, so they are
# discovered from backend/go.mod and always resolved with @latest.
#
# Usage: scripts/deps/backend/hermes.sh [--test] [--provider NAME] [version]
#   version          a tag for the root module such as v0.18.0 (default: latest)
#   --test           also run the backend services tests, where the provider catalogue lives
#   --provider NAME  name a new provider in the suggested commit message, such as Bark

set -euo pipefail

MODULE_PATH="github.com/styxworks/hermes"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"

usage() {
    echo "Usage: $0 [--test] [--provider NAME] [version]" >&2
    exit 2
}

read_hermes_versions() {
    local -n out="$1"
    local raw path ver
    raw="$(go mod edit -json | jq -r --arg mod "$MODULE_PATH" '
        (.Require // [])[]
        | select((.Indirect | not) and (.Path == $mod or (.Path | startswith($mod + "/"))))
        | "\(.Path)\t\(.Version)"
    ' | sort)"
    while IFS=$'\t' read -r path ver; do
        [[ -n "$path" ]] || continue
        # shellcheck disable=SC2034  # nameref mutates the caller's associative array
        out["$path"]="$ver"
    done <<< "$raw"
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

if ! command -v jq >/dev/null 2>&1; then
    echo "jq is required to read backend/go.mod." >&2
    exit 1
fi

cd "$REPO_ROOT/backend"

if ! git diff --quiet HEAD -- go.mod go.sum; then
    echo "backend/go.mod or go.sum has uncommitted changes; commit or stash them first." >&2
    exit 1
fi

declare -A before=()
read_hermes_versions before
if [[ -z "${before[$MODULE_PATH]:-}" ]]; then
    echo "$MODULE_PATH is not a direct requirement in backend/go.mod." >&2
    exit 1
fi

submodules=()
while IFS= read -r mod; do
    [[ -n "$mod" && "$mod" != "$MODULE_PATH" ]] || continue
    submodules+=("$mod")
done < <(printf '%s\n' "${!before[@]}" | sort)

targets=("$MODULE_PATH@$version")
for mod in "${submodules[@]}"; do
    targets+=("$mod@latest")
done

go get "${targets[@]}"
go mod tidy
go mod verify

declare -A after=()
read_hermes_versions after
if [[ -z "${after[$MODULE_PATH]:-}" ]]; then
    echo "$MODULE_PATH is no longer a direct requirement in backend/go.mod after updating." >&2
    exit 1
fi

before_root="${before[$MODULE_PATH]}"
after_root="${after[$MODULE_PATH]}"

exact_semver='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$'
if [[ "$version" =~ $exact_semver && "$after_root" != "$version" ]]; then
    echo "Requested $MODULE_PATH@$version, but resolving imported modules at @latest resolved it to $after_root." >&2
    echo "Run 'git -C \"$REPO_ROOT\" checkout -- backend/go.mod backend/go.sum' to revert, or update the modules to compatible versions by hand." >&2
    exit 1
fi

all_submodules=()
while IFS= read -r mod; do
    [[ -n "$mod" && "$mod" != "$MODULE_PATH" ]] || continue
    all_submodules+=("$mod")
done < <(printf '%s\n' "${!before[@]}" "${!after[@]}" | sort -u)

changed=false
changed_submodules=()
if [[ "$before_root" != "$after_root" ]]; then
    changed=true
fi
for mod in "${all_submodules[@]}"; do
    if [[ "${before[$mod]:-none}" != "${after[$mod]:-none}" ]]; then
        changed=true
        if [[ -n "${after[$mod]:-}" ]]; then
            changed_submodules+=("$mod")
        fi
    fi
done

if ! "$changed"; then
    echo "Hermes and imported modules are already up to date:"
    echo "  $MODULE_PATH: $after_root"
    for mod in "${all_submodules[@]}"; do
        echo "  $mod: ${after[$mod]}"
    done
    exit 0
fi

if [[ "$before_root" != "$after_root" ]]; then
    echo "$MODULE_PATH: $before_root -> $after_root"
else
    echo "$MODULE_PATH: $after_root (unchanged)"
fi
for mod in "${all_submodules[@]}"; do
    b="${before[$mod]:-none}"
    a="${after[$mod]:-none}"
    if [[ "$b" != "$a" ]]; then
        echo "$mod: $b -> $a"
    else
        echo "$mod: $a (unchanged)"
    fi
done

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
    echo "  feat(notifications): add support for $provider provider and bump Hermes to $after_root"
elif [[ "$before_root" != "$after_root" ]]; then
    echo "  feat(notifications): bump Hermes to $after_root   # new setting; for a new provider use --provider"
    echo "  fix(deps): update module $MODULE_PATH to $after_root   # fixes only"
else
    for mod in "${changed_submodules[@]}"; do
        echo "  fix(deps): update module $mod to ${after[$mod]}"
    done
fi
