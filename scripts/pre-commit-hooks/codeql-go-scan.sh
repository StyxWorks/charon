#!/usr/bin/env bash
# Pre-commit CodeQL Go scan - CI-aligned, covers every go.work module.
#
# Scans a clean staged copy of the Go workspace (go.work, go.work.sum and the
# go.work module directories) rather than the live working tree. The copy
# holds tracked files plus untracked-but-not-ignored files, so uncommitted
# edits are scanned while git-ignored output (.claude/worktrees/**, build
# artifacts, plugins/powerdns/go.sum) is left out. Result paths are therefore
# repo-root-relative (backend/..., agent/..., plugins/powerdns/...), matching CI.
#
# codeql-results-go.sarif is published only after the whole scan succeeded,
# including the extraction-parity check. The old file is removed first, so a
# failed run can never leave a stale result for the findings gate to read
# (GitHub #2191).
set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
BLUE='\033[0;34m'
NC='\033[0m'

echo -e "${BLUE}🔍 Running CodeQL Go scan (CI-aligned, all go.work modules)...${NC}"
echo ""

if ! command -v jq >/dev/null 2>&1; then
  echo -e "${RED}❌ jq is required for CodeQL extraction metric validation${NC}"
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(git rev-parse --show-toplevel)"
SARIF_FILE="$ROOT/codeql-results-go.sarif"
# Same directory as the final file so the publish step is an atomic rename.
SARIF_TMP="$ROOT/codeql-results-go.partial-$$.sarif"
STAGE="$(mktemp -d)"
ANALYZE_LOG="$(mktemp)"
trap 'rm -rf "$STAGE" "$ANALYZE_LOG" "$SARIF_TMP"' EXIT

rm -f "$SARIF_FILE"

# shellcheck source=../lib/go-work-modules.sh
source "$SCRIPT_DIR/../lib/go-work-modules.sh"
# shellcheck source=../lib/go-toolchain.sh
source "$SCRIPT_DIR/../lib/go-toolchain.sh"

# go.work pins go 1.27.5, but a host Go can be older (a distro go 1.26 wrapper
# switches toolchains on demand). The CodeQL Go autobuilder forces
# GOTOOLCHAIN=local, so the go it runs must already satisfy go.work. CI gets this
# from setup-go on PATH; locally, put the toolchain that the auto-switching go
# resolves for this workspace on PATH first.
go_toolchain_on_path "$ROOT" || exit 1

mapfile -t MODULES < <(go_work_modules "$ROOT")
if [ "${#MODULES[@]}" -eq 0 ]; then
  echo -e "${RED}❌ No modules found in $ROOT/go.work${NC}"
  exit 1
fi

echo "📂 Staging go.work modules into a clean copy: ${MODULES[*]}"
# Existence filter drops tracked-but-locally-deleted files; tar then copies the rest
# with paths preserved. Runs against the repo root regardless of cwd.
git -C "$ROOT" ls-files -z --cached --others --exclude-standard -- go.work go.work.sum "${MODULES[@]}" \
  | (cd "$ROOT" && while IFS= read -r -d '' f; do
      if [ -e "$f" ]; then printf '%s\0' "$f"; fi
    done) \
  | tar -C "$ROOT" --null -T - -cf - \
  | tar -xf - -C "$STAGE"

# Clean previous database
rm -rf "$ROOT/codeql-db-go"

# Create database from the staged copy (autobuild picks up go.work inside it)
echo "📦 Creating CodeQL database..."
codeql database create "$ROOT/codeql-db-go" \
  --language=go \
  --source-root="$STAGE" \
  --codescanning-config="$ROOT/.github/codeql/codeql-config.yml" \
  --threads="${CODEQL_THREADS:-0}" \
  --overwrite

echo ""
echo "📊 Analyzing with security-and-quality suite..."
# Analyze with CI-aligned suite (mirrors codeql.yml queries: security-and-quality)
# plus the repo model pack that code scanning auto-loads from .github/codeql/extensions.
# The extensions directory is not staged, so it is referenced by absolute path.
codeql database analyze "$ROOT/codeql-db-go" \
  codeql/go-queries:codeql-suites/go-security-and-quality.qls \
  --additional-packs="$ROOT/.github/codeql/extensions" \
  --model-packs=charon/safehttp-models@0.0.1 \
  --format=sarif-latest \
  --output="$SARIF_TMP" \
  --sarif-add-baseline-file-info \
  --threads="${CODEQL_THREADS:-0}" 2>&1 | tee "$ANALYZE_LOG"

echo ""
echo "🧮 Validating extraction metric against go list baseline (all modules)..."
BASELINE_COUNT=0
for module in "${MODULES[@]}"; do
  module_count="$(cd "$STAGE/$module" && go list -json ./... | jq -s 'map((.GoFiles|length)+(.CgoFiles|length))|add // 0')"
  echo "  - $module: $module_count compiled Go files"
  BASELINE_COUNT=$((BASELINE_COUNT + module_count))
done
SCAN_LINE=$(grep -Eo 'CodeQL scanned [0-9]+ out of [0-9]+ Go files' "$ANALYZE_LOG" | tail -1 || true)

if [ -z "$SCAN_LINE" ]; then
  echo -e "${RED}❌ Could not parse CodeQL extraction metric from analyze output${NC}"
  echo "Expected a line like: CodeQL scanned X out of Y Go files"
  exit 1
fi

EXTRACTED_COUNT=$(echo "$SCAN_LINE" | awk '{print $3}')
RAW_COUNT=$(echo "$SCAN_LINE" | awk '{print $6}')

if [ "$EXTRACTED_COUNT" != "$BASELINE_COUNT" ]; then
  echo -e "${RED}❌ CodeQL extraction drift detected${NC}"
  echo "  - go list compiled-file baseline (all go.work modules): $BASELINE_COUNT"
  echo "  - CodeQL extracted compiled files: $EXTRACTED_COUNT"
  echo "  - CodeQL raw-repo denominator:     $RAW_COUNT"
  echo "Resolve suite/trigger/build-tag drift before merging."
  exit 1
fi

echo -e "${GREEN}✅ Extraction parity OK${NC} (compiled baseline=$BASELINE_COUNT, extracted=$EXTRACTED_COUNT, raw=$RAW_COUNT)"

# Publish only now: every step above succeeded.
mv -f "$SARIF_TMP" "$SARIF_FILE"

echo -e "${GREEN}✅ CodeQL Go scan complete${NC}"
echo "Results saved to: codeql-results-go.sarif"
echo ""
echo "Run 'lefthook run pre-commit' (which includes codeql-check-findings) to validate findings"
