#!/bin/bash

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"

cd "$REPO_ROOT/backend" && CHARON_UPDATE_GOLDEN=1 systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 5m -run '^TestProviderCatalog_MatchesGolden$' ./internal/services/ && git diff --stat internal/services/testdata
