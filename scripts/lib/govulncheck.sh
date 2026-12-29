#!/usr/bin/env bash
# Pinned govulncheck helpers shared by scripts/security-scan.sh and the
# security-scan-go-vuln skill. Sourced, not executed: it only defines functions.
#
# The single version pin lives in scripts/security-scan.sh as an unquoted line
#   GOVULNCHECK_PIN=govulncheck@vX.Y.Z
# which Renovate tracks (renovate.json, "Track govulncheck version in scripts").
# Keep it unquoted: the Renovate regex reads to the end of the line.

# govulncheck_pinned_version <security-scan-script> -> prints the pinned version
# (for example v1.11.0). Returns 1 when the pin line is missing.
govulncheck_pinned_version() {
    local pin_file="$1" version
    version="$(sed -n 's/^GOVULNCHECK_PIN=govulncheck@\(v[^[:space:]]*\)[[:space:]]*$/\1/p' "$pin_file" | head -n 1)"
    if [[ -z "$version" ]]; then
        echo "govulncheck_pinned_version: no GOVULNCHECK_PIN=govulncheck@vX.Y.Z line in $pin_file" >&2
        return 1
    fi
    printf '%s\n' "$version"
}

# govulncheck_version_matches <binary> <version>: true when the binary reports
# govulncheck@<version>. Output is captured first so grep never closes a pipe early.
govulncheck_version_matches() {
    local bin="$1" version="$2" reported
    reported="$("$bin" -version 2>/dev/null || true)"
    [[ "$reported" == *"govulncheck@${version}"* ]]
}

# govulncheck_ensure <version> -> installs govulncheck@<version> into the Go bin
# directory when that exact version is not already there, then prints the
# absolute path of the binary. Callers run the printed path, never a bare
# `govulncheck`, so a stale binary earlier on PATH cannot be the one that runs.
# Call go_toolchain_on_path first so `go install` uses the
# workspace toolchain.
govulncheck_ensure() {
    local version="$1" gobin bin
    gobin="$(go env GOBIN)"
    if [[ -z "$gobin" ]]; then
        gobin="$(go env GOPATH)/bin"
    fi
    bin="$gobin/govulncheck"
    if [[ ! -x "$bin" ]] || ! govulncheck_version_matches "$bin" "$version"; then
        echo "Installing govulncheck@${version} into ${gobin}..." >&2
        if ! go install "golang.org/x/vuln/cmd/govulncheck@${version}" >&2; then
            echo "govulncheck_ensure: go install govulncheck@${version} failed" >&2
            return 1
        fi
    fi
    if ! govulncheck_version_matches "$bin" "$version"; then
        echo "govulncheck_ensure: $bin does not report govulncheck@${version}" >&2
        return 1
    fi
    printf '%s\n' "$bin"
}
