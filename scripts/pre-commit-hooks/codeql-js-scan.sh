#!/usr/bin/env bash
# Pre-commit CodeQL JavaScript/TypeScript scan - CI-aligned.
#
# codeql-results-js.sarif is published only after the whole scan succeeded. The
# old file is removed first, so a failed run can never leave a stale result for
# the findings gate to read (GitHub #2191).
set -euo pipefail

GREEN='\033[0;32m'
BLUE='\033[0;34m'
NC='\033[0m'

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
cd "$ROOT"

SARIF_FILE="$ROOT/codeql-results-js.sarif"
# Same directory as the final file so the publish step is an atomic rename.
SARIF_TMP="$ROOT/codeql-results-js.partial-$$.sarif"
trap 'rm -f "$SARIF_TMP"' EXIT

rm -f "$SARIF_FILE"

echo -e "${BLUE}🔍 Running CodeQL JavaScript/TypeScript scan (CI-aligned)...${NC}"
echo ""

# Remove generated artifacts that can create noisy/false findings during CodeQL analysis
rm -rf frontend/coverage frontend/dist playwright-report test-results coverage

# Clean previous database
rm -rf codeql-db-js

# Create database
echo "📦 Creating CodeQL database..."
codeql database create codeql-db-js \
  --language=javascript \
  --build-mode=none \
  --source-root=frontend \
  --codescanning-config=.github/codeql/codeql-config.yml \
  --threads="${CODEQL_THREADS:-0}" \
  --overwrite

echo ""
echo "📊 Analyzing with security-and-quality suite..."
# Analyze with CI-aligned suite (mirrors codeql.yml queries: security-and-quality)
codeql database analyze codeql-db-js \
  codeql/javascript-queries:codeql-suites/javascript-security-and-quality.qls \
  --format=sarif-latest \
  --output="$SARIF_TMP" \
  --sarif-add-baseline-file-info \
  --threads="${CODEQL_THREADS:-0}"

# Publish only now: every step above succeeded.
mv -f "$SARIF_TMP" "$SARIF_FILE"

echo -e "${GREEN}✅ CodeQL JavaScript/TypeScript scan complete${NC}"
echo "Results saved to: codeql-results-js.sarif"
echo ""
echo "Run 'lefthook run pre-commit' (which includes codeql-check-findings) to validate findings"
