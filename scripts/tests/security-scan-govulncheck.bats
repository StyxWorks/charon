#!/usr/bin/env bats
#
# Covers scripts/security-scan.sh and scripts/lib/{go-toolchain,govulncheck}.sh
# against a synthetic repository under $BATS_TEST_TMPDIR with a stubbed `go`.
# The stubbed `go install` writes a fake govulncheck whose exit status and output
# the test controls. No real govulncheck or Go toolchain is run.
#
# Invariants under test (GitHub #2400): govulncheck exit 0 is clean, exit 3 fails
# the scan, and any other status is a scan error that fails loudly. A failed scan
# is never reported as "No known vulnerabilities". The pinned version is the one
# that runs.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  FIX="$BATS_TEST_TMPDIR/repo"
  STUB_BIN="$BATS_TEST_TMPDIR/bin"
  export STUB_GOPATH="$BATS_TEST_TMPDIR/gopath"
  export STUB_GOROOT="$BATS_TEST_TMPDIR/goroot"
  mkdir -p "$FIX/scripts/lib" "$FIX/backend" "$STUB_BIN" "$STUB_GOPATH/bin" "$STUB_GOROOT/bin"

  cp "$REPO_ROOT/scripts/security-scan.sh" "$FIX/scripts/"
  cp "$REPO_ROOT/scripts/lib/go-toolchain.sh" "$REPO_ROOT/scripts/lib/govulncheck.sh" \
    "$REPO_ROOT/scripts/lib/go-work-modules.sh" "$FIX/scripts/lib/"
  printf 'go 1.27.5\n\nuse (\n\t./backend\n)\n' >"$FIX/go.work"
  printf 'module example.test/backend\n' >"$FIX/backend/go.mod"

  write_templates
  write_go_stub
  export PATH="$STUB_BIN:$PATH"
  export STUB_VULN_RC=0 STUB_VULN_OUTPUT="" STUB_INSTALL_RC=0
}

teardown() {
  cd "$BATS_TEST_DIRNAME" || true
  rm -rf "$BATS_TEST_TMPDIR/repo" "$BATS_TEST_TMPDIR/bin" "$BATS_TEST_TMPDIR/gopath" "$BATS_TEST_TMPDIR/goroot" \
    "$BATS_TEST_TMPDIR/govulncheck.tmpl"
}

# write_templates: the fake govulncheck. @VERSION@ is substituted at install time.
write_templates() {
  cat >"$BATS_TEST_TMPDIR/govulncheck.tmpl" <<'TMPLEOF'
#!/usr/bin/env bash
if [[ "$1" == "-version" ]]; then
  echo "Scanner: govulncheck@@VERSION@"
  exit 0
fi
printf '%s\n' "${STUB_VULN_OUTPUT:-}"
exit "${STUB_VULN_RC:-0}"
TMPLEOF
}

# write_go_stub: answers the toolchain, env and go.work queries. `go install`
# writes the fake govulncheck into GOPATH/bin, stamped with the requested version.
write_go_stub() {
  cat >"$STUB_BIN/go" <<'GOSTUBEOF'
#!/usr/bin/env bash
if [[ "$1" == "install" ]]; then
  if [[ "${STUB_INSTALL_RC:-0}" != 0 ]]; then
    echo "stub go: install failed" >&2
    exit "$STUB_INSTALL_RC"
  fi
  version="${2##*@}"
  sed "s/@VERSION@/$version/" "$BATS_TEST_TMPDIR/govulncheck.tmpl" >"$STUB_GOPATH/bin/govulncheck"
  chmod +x "$STUB_GOPATH/bin/govulncheck"
  exit 0
fi
case "$1 $2" in
  "env GOROOT") echo "$STUB_GOROOT" ;;
  "env GOBIN") echo "" ;;
  "env GOPATH") echo "$STUB_GOPATH" ;;
  "work edit") echo '{"Use":[{"DiskPath":"./backend"}]}' ;;
  "list -m") exit 0 ;;
  *) echo "stub go: unexpected args: $*" >&2; exit 99 ;;
esac
GOSTUBEOF
  chmod +x "$STUB_BIN/go"
}

# install_fake <version>: place a fake govulncheck reporting <version> in GOPATH/bin.
install_fake() {
  sed "s/@VERSION@/$1/" "$BATS_TEST_TMPDIR/govulncheck.tmpl" >"$STUB_GOPATH/bin/govulncheck"
  chmod +x "$STUB_GOPATH/bin/govulncheck"
}

scan() {
  cd "$FIX" || return 1
  run bash "$FIX/scripts/security-scan.sh"
}

@test "clean govulncheck exit 0 passes the scan" {
  export STUB_VULN_RC=0
  scan
  [ "$status" -eq 0 ]
  [[ "$output" == *"No known vulnerabilities in backend"* ]]
  [[ "$output" != *"Vulnerabilities found"* ]]
}

@test "govulncheck exit 3 fails the scan and shows the finding" {
  export STUB_VULN_RC=3 STUB_VULN_OUTPUT="Vulnerability #1: GO-2026-0001"
  scan
  [ "$status" -eq 3 ]
  [[ "$output" == *"Vulnerabilities found in backend"* ]]
  [[ "$output" == *"GO-2026-0001"* ]]
  [[ "$output" != *"No known vulnerabilities"* ]]
}

@test "govulncheck exit 2 is a scan error: fails loudly with its output" {
  export STUB_VULN_RC=2 STUB_VULN_OUTPUT="loading packages: boom"
  scan
  [ "$status" -eq 1 ]
  [[ "$output" == *"govulncheck failed for backend (exit 2)"* ]]
  [[ "$output" == *"loading packages: boom"* ]]
  [[ "$output" != *"No known vulnerabilities"* ]]
}

@test "govulncheck exit 1 is a scan error, not a pass" {
  export STUB_VULN_RC=1 STUB_VULN_OUTPUT="go: toolchain mismatch"
  scan
  [ "$status" -eq 1 ]
  [[ "$output" == *"go: toolchain mismatch"* ]]
  [[ "$output" != *"No known vulnerabilities"* ]]
}

@test "a stale govulncheck with the wrong version is replaced by the pinned one" {
  install_fake v1.0.0
  export STUB_VULN_RC=0
  scan
  [ "$status" -eq 0 ]
  [[ "$output" == *"Installing govulncheck@v1.11.0"* ]]
  "$STUB_GOPATH/bin/govulncheck" -version | grep -qF "govulncheck@v1.11.0"
}

@test "an already-installed pinned govulncheck is not reinstalled" {
  install_fake v1.11.0
  export STUB_VULN_RC=0 STUB_INSTALL_RC=1
  scan
  [ "$status" -eq 0 ]
  [[ "$output" != *"Installing govulncheck"* ]]
}

@test "a failed go install is a scan error" {
  export STUB_INSTALL_RC=1
  scan
  [ "$status" -eq 1 ]
  [[ "$output" == *"go install govulncheck@v1.11.0 failed"* ]]
}

@test "a missing pin line is a scan error" {
  sed -i '/^GOVULNCHECK_PIN=/d' "$FIX/scripts/security-scan.sh"
  scan
  [ "$status" -eq 1 ]
  [[ "$output" == *"no GOVULNCHECK_PIN=govulncheck@vX.Y.Z line"* ]]
}

@test "the real pin is an unquoted govulncheck@vX.Y.Z line Renovate can read" {
  run grep -cE '^GOVULNCHECK_PIN=govulncheck@v[0-9]+\.[0-9]+\.[0-9]+$' "$REPO_ROOT/scripts/security-scan.sh"
  [ "$status" -eq 0 ]
  [ "$output" -eq 1 ]
  run bash -c "source '$REPO_ROOT/scripts/lib/govulncheck.sh' && govulncheck_pinned_version '$REPO_ROOT/scripts/security-scan.sh'"
  [ "$status" -eq 0 ]
  [[ "$output" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
}

@test "go_toolchain_on_path puts the workspace GOROOT bin first" {
  run bash -c "source '$REPO_ROOT/scripts/lib/go-toolchain.sh' && go_toolchain_on_path '$FIX' && printf '%s' \"\$PATH\""
  [ "$status" -eq 0 ]
  [[ "$output" == "$STUB_GOROOT/bin:"* ]]
}

@test "go_toolchain_on_path fails when go cannot report GOROOT" {
  printf '#!/usr/bin/env bash\nexit 1\n' >"$STUB_BIN/go"
  chmod +x "$STUB_BIN/go"
  run bash -c "source '$REPO_ROOT/scripts/lib/go-toolchain.sh' && go_toolchain_on_path '$FIX'"
  [ "$status" -ne 0 ]
  [[ "$output" == *"could not resolve GOROOT"* ]]
}
