#!/usr/bin/env bats
#
# Covers scripts/pre-commit-hooks/codeql-go-scan.sh and codeql-js-scan.sh against
# a synthetic repository under $BATS_TEST_TMPDIR with stubbed `codeql` and `go`
# binaries. The real CodeQL CLI is never run.
#
# Invariant under test (GitHub #2191): a failed scan never leaves a SARIF file
# behind, so the findings gate cannot read a stale result. The SARIF is published
# only after the whole scan succeeded.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  FIX="$BATS_TEST_TMPDIR/repo"
  STUB_BIN="$BATS_TEST_TMPDIR/bin"
  mkdir -p "$FIX/scripts/pre-commit-hooks" "$FIX/scripts/lib" "$FIX/backend" \
    "$FIX/frontend" "$FIX/.github/codeql" "$STUB_BIN" "$BATS_TEST_TMPDIR/goroot/bin"

  cp "$REPO_ROOT/scripts/pre-commit-hooks/codeql-go-scan.sh" \
    "$REPO_ROOT/scripts/pre-commit-hooks/codeql-js-scan.sh" "$FIX/scripts/pre-commit-hooks/"
  cp "$REPO_ROOT/scripts/lib/go-work-modules.sh" "$REPO_ROOT/scripts/lib/go-toolchain.sh" "$FIX/scripts/lib/"
  printf 'go 1.27.5\n\nuse (\n\t./backend\n)\n' >"$FIX/go.work"
  printf 'package main\n' >"$FIX/backend/main.go"
  : >"$FIX/.github/codeql/codeql-config.yml"
  git -C "$FIX" init -q

  SARIF_PAYLOAD="$BATS_TEST_TMPDIR/payload.sarif"
  printf '{"runs":[{"results":[]}]}\n' >"$SARIF_PAYLOAD"

  write_stubs
  export PATH="$STUB_BIN:$PATH"
  export STUB_CREATE_RC=0 STUB_ANALYZE_RC=0 STUB_SCANNED_LINE="CodeQL scanned 1 out of 1 Go files"
  export STUB_SARIF_PAYLOAD="$SARIF_PAYLOAD"
}

teardown() {
  cd "$BATS_TEST_DIRNAME" || true
  rm -rf "$BATS_TEST_TMPDIR/repo" "$BATS_TEST_TMPDIR/bin" "$BATS_TEST_TMPDIR/goroot" "$BATS_TEST_TMPDIR/payload.sarif"
}

# write_stubs: fake codeql and go. codeql writes the --output file (including a
# partial one on failure, which the scripts must not publish) and reports the
# extraction line; go answers the toolchain, go.work and `go list` queries.
write_stubs() {
  cat >"$STUB_BIN/codeql" <<'STUBEOF'
#!/usr/bin/env bash
case "$1 $2" in
  "database create")
    if [[ "${STUB_CREATE_RC:-0}" != 0 ]]; then
      echo "stub: database create failed" >&2
      exit "$STUB_CREATE_RC"
    fi
    ;;
  "database analyze")
    output=""
    for arg in "$@"; do
      case "$arg" in --output=*) output="${arg#--output=}" ;; esac
    done
    # Write the SARIF even on failure: a partial file must never be published.
    cp "$STUB_SARIF_PAYLOAD" "$output"
    echo "${STUB_SCANNED_LINE:-CodeQL scanned 1 out of 1 Go files}"
    exit "${STUB_ANALYZE_RC:-0}"
    ;;
  *)
    echo "stub codeql: unexpected args: $*" >&2
    exit 99
    ;;
esac
STUBEOF
  cat >"$STUB_BIN/go" <<GOSTUBEOF
#!/usr/bin/env bash
case "\$1 \$2" in
  "env GOROOT") echo "$BATS_TEST_TMPDIR/goroot" ;;
  "work edit") echo '{"Use":[{"DiskPath":"./backend"}]}' ;;
  "list -json") echo '{"GoFiles":["main.go"],"CgoFiles":[]}' ;;
  *) echo "stub go: unexpected args: \$*" >&2; exit 99 ;;
esac
GOSTUBEOF
  chmod +x "$STUB_BIN/codeql" "$STUB_BIN/go"
}

go_scan() {
  cd "$FIX" || return 1
  run bash "$FIX/scripts/pre-commit-hooks/codeql-go-scan.sh"
}

js_scan() {
  cd "$FIX" || return 1
  run bash "$FIX/scripts/pre-commit-hooks/codeql-js-scan.sh"
}

# no_partial_files: no leftover partial SARIF from an interrupted publish.
no_partial_files() {
  [ -z "$(find "$FIX" -maxdepth 1 -name '*.partial-*.sarif' -print -quit)" ]
}

@test "go: a successful scan publishes codeql-results-go.sarif" {
  go_scan
  [ "$status" -eq 0 ]
  [[ "$output" == *"Extraction parity OK"* ]]
  [ -f "$FIX/codeql-results-go.sarif" ]
  cmp -s "$SARIF_PAYLOAD" "$FIX/codeql-results-go.sarif"
  no_partial_files
}

@test "go: stale SARIF is removed when the analyze step fails" {
  printf 'stale\n' >"$FIX/codeql-results-go.sarif"
  export STUB_ANALYZE_RC=1
  go_scan
  [ "$status" -ne 0 ]
  [ ! -e "$FIX/codeql-results-go.sarif" ]
  no_partial_files
}

@test "go: a failed database create leaves no SARIF" {
  printf 'stale\n' >"$FIX/codeql-results-go.sarif"
  export STUB_CREATE_RC=1
  go_scan
  [ "$status" -ne 0 ]
  [ ! -e "$FIX/codeql-results-go.sarif" ]
}

@test "go: extraction parity drift fails and publishes no SARIF" {
  printf 'stale\n' >"$FIX/codeql-results-go.sarif"
  export STUB_SCANNED_LINE="CodeQL scanned 3 out of 9 Go files"
  go_scan
  [ "$status" -ne 0 ]
  [[ "$output" == *"CodeQL extraction drift detected"* ]]
  [ ! -e "$FIX/codeql-results-go.sarif" ]
  no_partial_files
}

@test "go: unparseable extraction metric fails and publishes no SARIF" {
  export STUB_SCANNED_LINE="no metric here"
  go_scan
  [ "$status" -ne 0 ]
  [ ! -e "$FIX/codeql-results-go.sarif" ]
}

@test "js: a successful scan publishes codeql-results-js.sarif" {
  js_scan
  [ "$status" -eq 0 ]
  [ -f "$FIX/codeql-results-js.sarif" ]
  cmp -s "$SARIF_PAYLOAD" "$FIX/codeql-results-js.sarif"
  no_partial_files
}

@test "js: stale SARIF is removed when the analyze step fails" {
  printf 'stale\n' >"$FIX/codeql-results-js.sarif"
  export STUB_ANALYZE_RC=1
  js_scan
  [ "$status" -ne 0 ]
  [ ! -e "$FIX/codeql-results-js.sarif" ]
  no_partial_files
}

@test "js: a failed database create is detected and publishes no SARIF" {
  printf 'stale\n' >"$FIX/codeql-results-js.sarif"
  export STUB_CREATE_RC=1
  js_scan
  [ "$status" -ne 0 ]
  [ ! -e "$FIX/codeql-results-js.sarif" ]
}
