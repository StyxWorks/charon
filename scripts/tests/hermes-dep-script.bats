#!/usr/bin/env bats
#
# Covers scripts/deps/backend/hermes.sh using a temporary git repository and
# stub go / systemd-run binaries so no network access or module downloads occur.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  SRC_SCRIPT="$REPO_ROOT/scripts/deps/backend/hermes.sh"

  FIXTURE="$BATS_TEST_TMPDIR/repo"
  mkdir -p "$FIXTURE/scripts/deps/backend" "$FIXTURE/backend"
  cp "$SRC_SCRIPT" "$FIXTURE/scripts/deps/backend/hermes.sh"
  chmod +x "$FIXTURE/scripts/deps/backend/hermes.sh"
  SCRIPT="$FIXTURE/scripts/deps/backend/hermes.sh"

  cat >"$FIXTURE/backend/go.mod" <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes v0.18.0
	github.com/styxworks/hermes-extra v0.2.0
	github.com/styxworks/hermes/providers/matrix/e2ee v0.1.11
	github.com/styxworks/hermes/providers/mqtt v0.1.1
)

require (
	github.com/styxworks/hermes/providers/indirect v0.0.1 // indirect
)
EOF
  touch "$FIXTURE/backend/go.sum"

  git -C "$FIXTURE" init -q
  git -C "$FIXTURE" config user.email "test@example.com"
  git -C "$FIXTURE" config user.name "Test"
  git -C "$FIXTURE" add .
  git -C "$FIXTURE" commit -q -m "fixture"

  STUB_BIN="$BATS_TEST_TMPDIR/bin"
  CALL_LOG="$BATS_TEST_TMPDIR/calls.log"
  AFTER_GOMOD="$BATS_TEST_TMPDIR/after.go.mod"
  mkdir -p "$STUB_BIN"
  : >"$CALL_LOG"
  REAL_GO="$(command -v go)"

  cat >"$STUB_BIN/go" <<EOF
#!/usr/bin/env bash
set -euo pipefail
echo "go \$*" >>"$CALL_LOG"
case "\${1:-} \${2:-}" in
  "mod edit")
    exec "$REAL_GO" "\$@"
    ;;
  "get "*)
    if [[ -f "$AFTER_GOMOD" ]]; then
      cp "$AFTER_GOMOD" go.mod
    fi
    ;;
  "mod tidy" | "mod verify" | "build ./..." | "vet ./..." | "test "*)
    ;;
  *)
    echo "unexpected go invocation: \$*" >&2
    exit 99
    ;;
esac
EOF
  chmod +x "$STUB_BIN/go"

  cat >"$STUB_BIN/systemd-run" <<EOF
#!/usr/bin/env bash
set -euo pipefail
echo "systemd-run \$*" >>"$CALL_LOG"
while [[ "\$#" -gt 0 ]]; do
  case "\$1" in
    -p) shift 2 ;;
    -q | --*) shift ;;
    *) break ;;
  esac
done
exec "\$@"
EOF
  chmod +x "$STUB_BIN/systemd-run"

  export PATH="$STUB_BIN:$PATH"
}

set_after_gomod() {
  cat >"$AFTER_GOMOD"
}

@test "default latest updates root and all direct hermes submodules only" {
  set_after_gomod <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes v0.19.0
	github.com/styxworks/hermes-extra v0.2.0
	github.com/styxworks/hermes/providers/matrix/e2ee v0.1.14
	github.com/styxworks/hermes/providers/mqtt v0.1.1
)

require (
	github.com/styxworks/hermes/providers/indirect v0.0.1 // indirect
)
EOF

  run "$SCRIPT"

  [ "$status" -eq 0 ]
  grep -Fxq "go get github.com/styxworks/hermes@latest github.com/styxworks/hermes/providers/matrix/e2ee@latest github.com/styxworks/hermes/providers/mqtt@latest" "$CALL_LOG"
  grep -Fxq "go build ./..." "$CALL_LOG"
  grep -Fxq "go vet ./..." "$CALL_LOG"
  [[ "$output" == *"github.com/styxworks/hermes: v0.18.0 -> v0.19.0"* ]]
  [[ "$output" == *"github.com/styxworks/hermes/providers/matrix/e2ee: v0.1.11 -> v0.1.14"* ]]
  [[ "$output" == *"github.com/styxworks/hermes/providers/mqtt: v0.1.1 (unchanged)"* ]]
  [[ "$output" == *"feat(notifications): bump Hermes to v0.19.0"* ]]
  [[ "$output" == *"fix(deps): update module github.com/styxworks/hermes to v0.19.0"* ]]
}

@test "explicit root version resolves submodules with @latest" {
  set_after_gomod <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes v0.19.0
	github.com/styxworks/hermes-extra v0.2.0
	github.com/styxworks/hermes/providers/matrix/e2ee v0.1.14
	github.com/styxworks/hermes/providers/mqtt v0.1.2
)

require (
	github.com/styxworks/hermes/providers/indirect v0.0.1 // indirect
)
EOF

  run "$SCRIPT" --provider Bark --test v0.19.0

  [ "$status" -eq 0 ]
  grep -Fxq "go get github.com/styxworks/hermes@v0.19.0 github.com/styxworks/hermes/providers/matrix/e2ee@latest github.com/styxworks/hermes/providers/mqtt@latest" "$CALL_LOG"
  grep -q "^systemd-run .* go test -timeout 10m ./internal/services/..." "$CALL_LOG"
  [[ "$output" == *"feat(notifications): add support for Bark provider and bump Hermes to v0.19.0"* ]]
}

@test "submodule-only update does not exit early and suggests module commit message" {
  set_after_gomod <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes v0.18.0
	github.com/styxworks/hermes-extra v0.2.0
	github.com/styxworks/hermes/providers/matrix/e2ee v0.1.13
	github.com/styxworks/hermes/providers/mqtt v0.1.1
)

require (
	github.com/styxworks/hermes/providers/indirect v0.0.1 // indirect
)
EOF

  run "$SCRIPT"

  [ "$status" -eq 0 ]
  grep -Fxq "go build ./..." "$CALL_LOG"
  grep -Fxq "go vet ./..." "$CALL_LOG"
  [[ "$output" == *"github.com/styxworks/hermes: v0.18.0 (unchanged)"* ]]
  [[ "$output" == *"github.com/styxworks/hermes/providers/matrix/e2ee: v0.1.11 -> v0.1.13"* ]]
  [[ "$output" == *"github.com/styxworks/hermes/providers/mqtt: v0.1.1 (unchanged)"* ]]
  [[ "$output" == *"fix(deps): update module github.com/styxworks/hermes/providers/matrix/e2ee to v0.1.13"* ]]
}

@test "exits cleanly without building when root and submodules are unchanged" {
  run "$SCRIPT"

  [ "$status" -eq 0 ]
  ! grep -Fxq "go build ./..." "$CALL_LOG"
  ! grep -Fxq "go vet ./..." "$CALL_LOG"
  [[ "$output" == *"Hermes and imported modules are already up to date:"* ]]
  [[ "$output" == *"github.com/styxworks/hermes: v0.18.0"* ]]
  [[ "$output" == *"github.com/styxworks/hermes/providers/matrix/e2ee: v0.1.11"* ]]
  [[ "$output" == *"github.com/styxworks/hermes/providers/mqtt: v0.1.1"* ]]
}

@test "fails when explicit exact root version is overridden by a submodule" {
  set_after_gomod <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes v0.19.0
	github.com/styxworks/hermes-extra v0.2.0
	github.com/styxworks/hermes/providers/matrix/e2ee v0.1.14
	github.com/styxworks/hermes/providers/mqtt v0.1.1
)
EOF

  run "$SCRIPT" v0.18.0

  [ "$status" -eq 1 ]
  ! grep -Fxq "go build ./..." "$CALL_LOG"
  [[ "$output" == *"Requested github.com/styxworks/hermes@v0.18.0, but resolving imported modules at @latest resolved it to v0.19.0."* ]]
  [[ "$output" == *"checkout -- backend/go.mod backend/go.sum"* ]]
}

@test "fails when explicit downgrade is blocked by a submodule keeping root higher" {
  run "$SCRIPT" v0.17.1

  [ "$status" -eq 1 ]
  ! grep -Fxq "go build ./..." "$CALL_LOG"
  [[ "$output" == *"Requested github.com/styxworks/hermes@v0.17.1, but resolving imported modules at @latest resolved it to v0.18.0."* ]]
}

@test "accepts partial version query without false mismatch failure" {
  set_after_gomod <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes v0.18.1
	github.com/styxworks/hermes-extra v0.2.0
	github.com/styxworks/hermes/providers/matrix/e2ee v0.1.13
	github.com/styxworks/hermes/providers/mqtt v0.1.1
)
EOF

  run "$SCRIPT" v0.18

  [ "$status" -eq 0 ]
  [[ "$output" == *"github.com/styxworks/hermes: v0.18.0 -> v0.18.1"* ]]
}

@test "fails clearly when jq is unavailable" {
  NO_JQ_BIN="$BATS_TEST_TMPDIR/no-jq"
  mkdir -p "$NO_JQ_BIN"
  ln -s "$(command -v bash)" "$NO_JQ_BIN/bash"
  ln -s "$(command -v dirname)" "$NO_JQ_BIN/dirname"
  ln -s "$(command -v git)" "$NO_JQ_BIN/git"

  run env PATH="$NO_JQ_BIN" bash "$SCRIPT"

  [ "$status" -eq 1 ]
  [[ "$output" == *"jq is required"* ]]
}

@test "fails clearly when root hermes module is absent from go.mod" {
  cat >"$FIXTURE/backend/go.mod" <<'EOF'
module example.com/charon/backend

go 1.27.5

require (
	github.com/styxworks/hermes/providers/mqtt v0.1.1
)
EOF
  git -C "$FIXTURE" add backend/go.mod
  git -C "$FIXTURE" commit -q -m "drop root"

  run "$SCRIPT"

  [ "$status" -eq 1 ]
  [[ "$output" == *"github.com/styxworks/hermes is not a direct requirement"* ]]
}
