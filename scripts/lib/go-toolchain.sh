#!/usr/bin/env bash
# Shared Go toolchain selection for the security scanners (CodeQL Go extraction,
# govulncheck). Sourced by scripts that run Go tools. Do not execute directly:
# it only defines functions.

# go_toolchain_on_path [root] -> prepends the GOROOT/bin of the toolchain that
# `go` resolves for the workspace at root (default: the git repository top
# level) to PATH, and returns 1 when go cannot report that GOROOT.
#
# Why: a host `go` can be a launcher (for example a distro go 1.26 wrapper) that
# auto-switches to the toolchain go.work pins (go 1.27.x) only for builds. Tools
# that type-check with the launcher's own version then fail with "requires
# go1.27 or later" (GitHub #2400). The CodeQL Go autobuilder forces
# GOTOOLCHAIN=local, so the go it runs must already satisfy go.work. Putting the
# resolved toolchain first on PATH fixes both. CI gets the same result from
# setup-go on PATH.
go_toolchain_on_path() {
    local root="${1:-}" goroot
    if [[ -z "$root" ]]; then
        root="$(git rev-parse --show-toplevel)"
    fi
    if ! goroot="$(cd "$root" && GOTOOLCHAIN=auto go env GOROOT)" || [[ -z "$goroot" ]]; then
        echo "go_toolchain_on_path: could not resolve GOROOT for $root" >&2
        return 1
    fi
    export PATH="$goroot/bin:$PATH"
}
