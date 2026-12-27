#!/usr/bin/env bash
set -euo pipefail

# Checks the Caddy config of every DNS provider against the Caddy binary in a built image.
#
# CHARON_CONTRACT_IMAGE  image to check (default: charon:local)

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TEST_NAME="TestDNSProviderCaddyConfig"

output="$(mktemp)"
trap 'rm -f "${output}"' EXIT

cd "${PROJECT_ROOT}/backend"
go test -v -tags=integration -count=1 -run "^${TEST_NAME}\$" ./integration | tee "${output}"

# go test also exits 0 when no test matches, for example after a rename.
if ! grep -q "^--- PASS: ${TEST_NAME} " "${output}"; then
  echo "ERROR: ${TEST_NAME} did not run" >&2
  exit 1
fi

echo "=== ALL DNS PROVIDER CONFIG CHECKS PASSED ==="
