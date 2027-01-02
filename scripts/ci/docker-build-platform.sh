#!/usr/bin/env bash
# Builds one platform of the Charon image for docker-build.yml (build-amd64 and
# build-arm64). Both jobs run this script inside the same retry wrapper, so the
# build command lives in one place.
#
# Same-repo events (push, same-repo PR, release): pushes the platform image to GHCR,
# and to Docker Hub when HAS_DOCKERHUB_TOKEN=true, under a run-scoped tag. The
# registry digest is written to $GITHUB_OUTPUT as "digest=" for merge-and-publish.
#
# Fork PRs: the GITHUB_TOKEN is read-only and no secrets are passed, so nothing is
# pushed and no digest is written. Downstream jobs that need a published digest are
# skipped for fork PRs (see is_fork_pr in docker-build.yml).
#   amd64  --load into the local Docker daemon as FORK_LOCAL_IMAGE. The workflow saves
#          that image as a tester artifact and scans it on the runner.
#   arm64  built with no output. The build still runs to completion (proves the
#          platform builds and warms the layer cache); the result is discarded.
#
# Usage:
#   docker-build-platform.sh
#
# Environment (set by the calling job or the workflow-level env):
#   BUILD_ARCH           amd64 or arm64 (required)
#   IS_FORK_PR           true or false (required)
#   GHCR_REGISTRY        registry host, e.g. ghcr.io (required on same-repo events)
#   IMAGE_NAME           lowercase image path, e.g. styxworks/charon (required)
#   DOCKERHUB_REGISTRY   Docker Hub host, e.g. docker.io (used with HAS_DOCKERHUB_TOKEN)
#   HAS_DOCKERHUB_TOKEN  true when the Docker Hub token secret is set
#   FORK_LOCAL_IMAGE     local tag for the fork amd64 image (required on fork PRs)
#   GITHUB_RUN_ID        set by the runner
#   BUILD_VERSION, BUILD_DATE, VCS_REF, ALPINE_IMAGE,
#   CADDY_BUILDER_SRC, CROWDSEC_BUILDER_SRC
#                        build arguments (required)
#   GITHUB_OUTPUT        set by the runner
#   RUNNER_TEMP          set by the runner; falls back to /tmp

set -euo pipefail

arch="${BUILD_ARCH:?BUILD_ARCH must be amd64 or arm64}"
case "${arch}" in
  amd64|arm64) ;;
  *)
    echo "::error::unsupported BUILD_ARCH '${arch}' (want amd64 or arm64)" >&2
    exit 1
    ;;
esac

: "${IS_FORK_PR:?IS_FORK_PR must be true or false}"
: "${IMAGE_NAME:?IMAGE_NAME is required}"
: "${BUILD_VERSION:?BUILD_VERSION is required}"
: "${BUILD_DATE:?BUILD_DATE is required}"
: "${VCS_REF:?VCS_REF is required}"
: "${ALPINE_IMAGE:?ALPINE_IMAGE is required}"
: "${CADDY_BUILDER_SRC:?CADDY_BUILDER_SRC is required}"
: "${CROWDSEC_BUILDER_SRC:?CROWDSEC_BUILDER_SRC is required}"

digest_file="${RUNNER_TEMP:-/tmp}/image-digest-${arch}.txt"

BUILD_ARGS=(
  --platform "linux/${arch}"
  --cache-from "type=gha,scope=docker-build-${arch}"
  --cache-to "type=gha,mode=max,scope=docker-build-${arch}"
  --pull
  --build-arg "VERSION=${BUILD_VERSION}"
  --build-arg "BUILD_DATE=${BUILD_DATE}"
  --build-arg "VCS_REF=${VCS_REF}"
  --build-arg "ALPINE_IMAGE=${ALPINE_IMAGE}"
  --build-arg "CADDY_BUILDER_SRC=${CADDY_BUILDER_SRC}"
  --build-arg "CROWDSEC_BUILDER_SRC=${CROWDSEC_BUILDER_SRC}"
  --build-arg REQUIRE_GEOIP_DB=true
)

OUTPUT_ARGS=()
if [[ "${IS_FORK_PR}" == "true" ]]; then
  echo "Fork PR: nothing is pushed (read-only token, no secrets)."
  if [[ "${arch}" == "amd64" ]]; then
    : "${FORK_LOCAL_IMAGE:?FORK_LOCAL_IMAGE is required for fork PR amd64 builds}"
    OUTPUT_ARGS=(--load --tag "${FORK_LOCAL_IMAGE}")
  fi
else
  : "${GHCR_REGISTRY:?GHCR_REGISTRY is required}"
  : "${GITHUB_RUN_ID:?GITHUB_RUN_ID is required}"
  tags=(--tag "${GHCR_REGISTRY}/${IMAGE_NAME}:build-${GITHUB_RUN_ID}-${arch}")
  if [[ "${HAS_DOCKERHUB_TOKEN:-false}" == "true" ]]; then
    : "${DOCKERHUB_REGISTRY:?DOCKERHUB_REGISTRY is required with HAS_DOCKERHUB_TOKEN}"
    tags+=(--tag "${DOCKERHUB_REGISTRY}/${IMAGE_NAME}:build-${GITHUB_RUN_ID}-${arch}")
  fi
  OUTPUT_ARGS=(--push "${tags[@]}" --iidfile "${digest_file}")
fi

if [[ "${arch}" == "amd64" ]]; then
  echo "🔨 Building linux/amd64 image with retry logic..."
else
  echo "🔨 Building linux/arm64 image (QEMU) with retry logic..."
fi
echo "Executing: docker buildx build ${BUILD_ARGS[*]} ${OUTPUT_ARGS[*]} ."
docker buildx build "${BUILD_ARGS[@]}" "${OUTPUT_ARGS[@]}" .

if [[ "${IS_FORK_PR}" == "true" ]]; then
  echo "✅ ${arch} fork PR build complete (not published)."
  exit 0
fi

digest="$(cat "${digest_file}")"
if [[ ! "${digest}" =~ ^sha256:[0-9a-f]{64}$ ]]; then
  echo "::error::${arch} build produced a malformed digest: '${digest}'" >&2
  exit 1
fi
echo "digest=${digest}" >> "${GITHUB_OUTPUT:?GITHUB_OUTPUT is required}"
echo "✅ ${arch} build complete. Digest: ${digest}"
