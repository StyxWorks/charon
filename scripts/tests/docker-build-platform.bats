#!/usr/bin/env bats
#
# scripts/ci/docker-build-platform.sh: the per-platform build used by docker-build.yml.
# Same-repo events must keep pushing by digest. Fork PRs must never push, must never
# write a digest, and must load only the amd64 image. Driven by a stub docker binary;
# no registry or daemon is contacted.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  SCRIPT="$REPO_ROOT/scripts/ci/docker-build-platform.sh"
  DBP_DIR="$BATS_TEST_TMPDIR/dbp"
  mkdir -p "$DBP_DIR/bin" "$DBP_DIR/runner"
  : > "$DBP_DIR/docker.log"

  cat > "$DBP_DIR/bin/docker" <<'STUB'
#!/usr/bin/env bash
set -u
printf '%s\n' "$*" >> "$DBP_DIR/docker.log"
if [[ "$1 $2" == "buildx build" ]]; then
  if [[ -n "${STUB_BUILD_FAIL:-}" ]]; then
    echo "stub build failure" >&2
    exit 1
  fi
  # --iidfile <path> is written by the real buildx on push.
  for ((i = 1; i <= $#; i++)); do
    if [[ "${!i}" == "--iidfile" ]]; then
      j=$((i + 1))
      printf '%s' "${STUB_IID:-sha256:$(printf 'a%.0s' {1..64})}" > "${!j}"
    fi
  done
  exit 0
fi
echo "unexpected docker call: $*" >&2
exit 99
STUB
  chmod +x "$DBP_DIR/bin/docker"

  GITHUB_OUTPUT="$BATS_TEST_TMPDIR/github_output"
  : > "$GITHUB_OUTPUT"

  export DBP_DIR GITHUB_OUTPUT
  export PATH="$DBP_DIR/bin:$PATH"
  export RUNNER_TEMP="$DBP_DIR/runner"
  export GHCR_REGISTRY=ghcr.io DOCKERHUB_REGISTRY=docker.io
  export IMAGE_NAME=styxworks/charon GITHUB_RUN_ID=4242
  export BUILD_VERSION=1.2.3 BUILD_DATE=2026-12-26T00:00:00Z VCS_REF=0123456789abcdef
  export ALPINE_IMAGE='alpine:3.22@sha256:0000000000000000000000000000000000000000000000000000000000000000'
  export CADDY_BUILDER_SRC=toolchain-prebuilt CROWDSEC_BUILDER_SRC=toolchain-prebuilt
  export FORK_LOCAL_IMAGE=charon:fork-pr-4242-amd64
  unset HAS_DOCKERHUB_TOKEN STUB_BUILD_FAIL STUB_IID
}

build_log() {
  cat "$DBP_DIR/docker.log"
}

@test "same-repo amd64 pushes to GHCR and Docker Hub and records the digest" {
  export BUILD_ARCH=amd64 IS_FORK_PR=false HAS_DOCKERHUB_TOKEN=true
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  log="$(build_log)"
  grep -qF -- "--push" <<< "$log"
  grep -qF -- "--tag ghcr.io/styxworks/charon:build-4242-amd64" <<< "$log"
  grep -qF -- "--tag docker.io/styxworks/charon:build-4242-amd64" <<< "$log"
  grep -qF -- "--platform linux/amd64" <<< "$log"
  grep -qF -- "--cache-to type=gha,mode=max,scope=docker-build-amd64" <<< "$log"
  grep -qF -- "--iidfile $DBP_DIR/runner/image-digest-amd64.txt" <<< "$log"
  grep -qx "digest=sha256:$(printf 'a%.0s' {1..64})" "$GITHUB_OUTPUT"
  ! grep -qF -- "--load" <<< "$log"
}

@test "same-repo arm64 without the Docker Hub token pushes to GHCR only" {
  export BUILD_ARCH=arm64 IS_FORK_PR=false
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  log="$(build_log)"
  grep -qF -- "--push" <<< "$log"
  grep -qF -- "--tag ghcr.io/styxworks/charon:build-4242-arm64" <<< "$log"
  ! grep -qF -- "docker.io" <<< "$log"
  grep -qF -- "--cache-from type=gha,scope=docker-build-arm64" <<< "$log"
  grep -q "^digest=sha256:" "$GITHUB_OUTPUT"
}

@test "every platform build fails without the country database" {
  export BUILD_ARCH=arm64 IS_FORK_PR=true
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  grep -qF -- "--build-arg REQUIRE_GEOIP_DB=true" <<< "$(build_log)"
}

@test "fork PR amd64 loads the image locally and never pushes" {
  export BUILD_ARCH=amd64 IS_FORK_PR=true HAS_DOCKERHUB_TOKEN=true
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  log="$(build_log)"
  grep -qF -- "--load" <<< "$log"
  grep -qF -- "--tag charon:fork-pr-4242-amd64" <<< "$log"
  ! grep -qF -- "--push" <<< "$log"
  ! grep -qF -- "--iidfile" <<< "$log"
  ! grep -qF -- "ghcr.io" <<< "$log"
  ! grep -qF -- "docker.io" <<< "$log"
  [ ! -s "$GITHUB_OUTPUT" ]
}

@test "fork PR arm64 builds with no output at all and writes no digest" {
  export BUILD_ARCH=arm64 IS_FORK_PR=true
  run bash "$SCRIPT"
  [ "$status" -eq 0 ]
  log="$(build_log)"
  grep -qF -- "--platform linux/arm64" <<< "$log"
  ! grep -qE -- "--push|--load|--tag|--iidfile" <<< "$log"
  [ ! -s "$GITHUB_OUTPUT" ]
}

@test "fork PR amd64 without FORK_LOCAL_IMAGE fails instead of guessing a tag" {
  export BUILD_ARCH=amd64 IS_FORK_PR=true
  unset FORK_LOCAL_IMAGE
  run bash "$SCRIPT"
  [ "$status" -ne 0 ]
  [ ! -s "$DBP_DIR/docker.log" ]
}

@test "a failed buildx build fails the script so the retry wrapper sees it" {
  export BUILD_ARCH=amd64 IS_FORK_PR=false STUB_BUILD_FAIL=1
  run bash "$SCRIPT"
  [ "$status" -ne 0 ]
  [ ! -s "$GITHUB_OUTPUT" ]
}

@test "a malformed digest is rejected and not written to the outputs" {
  export BUILD_ARCH=amd64 IS_FORK_PR=false STUB_IID='sha256:not-a-digest'
  run bash "$SCRIPT"
  [ "$status" -ne 0 ]
  [ ! -s "$GITHUB_OUTPUT" ]
}

@test "an unknown architecture is refused before docker runs" {
  export BUILD_ARCH=riscv64 IS_FORK_PR=false
  run bash "$SCRIPT"
  [ "$status" -ne 0 ]
  [[ "$output" == *"unsupported BUILD_ARCH"* ]]
  [ ! -s "$DBP_DIR/docker.log" ]
}
