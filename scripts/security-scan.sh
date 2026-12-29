#!/bin/bash
# Local security scanning script
# Scans Go dependencies for vulnerabilities using the pinned govulncheck (fast, no Docker needed)
# For full Trivy scans, run: make security-scan-full
#
# Exit status:
#   0  every Go module scanned clean
#   3  govulncheck reported vulnerabilities (fails the scan)
#   1  the scan itself failed: govulncheck could not be installed, or it exited with
#      any other status. A failed scan is never reported as "no vulnerabilities".
#
# The govulncheck version is pinned on the GOVULNCHECK_PIN line below. Renovate
# tracks that line. Helpers live in scripts/lib/ (GitHub #2400).

set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
NC='\033[0m' # No Color

# renovate: datasource=go depName=golang.org/x/vuln
GOVULNCHECK_PIN=govulncheck@v1.11.0

# Get script directory and repo root
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(dirname "$SCRIPT_DIR")"

# shellcheck source=lib/go-toolchain.sh
source "$SCRIPT_DIR/lib/go-toolchain.sh"
# shellcheck source=lib/govulncheck.sh
source "$SCRIPT_DIR/lib/govulncheck.sh"
# shellcheck source=lib/go-work-modules.sh
source "$SCRIPT_DIR/lib/go-work-modules.sh"

echo "🔒 Running local security scan..."

# Use the workspace toolchain, then run the pinned govulncheck by absolute path.
go_toolchain_on_path "$REPO_ROOT" || exit 1
GOVULNCHECK_VERSION="$(govulncheck_pinned_version "$SCRIPT_DIR/security-scan.sh")" || exit 1
GOVULNCHECK_BIN="$(govulncheck_ensure "$GOVULNCHECK_VERSION")" || exit 1

# Run govulncheck in every go.work module (backend, agent, plugins/powerdns).
MODULES_LIST="$(go_work_modules "$REPO_ROOT")" || {
    echo -e "${RED}❌ Could not read the go.work module list; the scan cannot run${NC}"
    exit 1
}
mapfile -t MODULES <<<"$MODULES_LIST"

VULN_MODULES=()
ERROR_MODULES=()
for module in "${MODULES[@]}"; do
    echo "📦 Scanning Go dependencies for vulnerabilities in $module..."

    rc=0
    VULN_OUTPUT="$(cd "$REPO_ROOT/$module" && "$GOVULNCHECK_BIN" ./... 2>&1)" || rc=$?

    case "$rc" in
        0)
            echo -e "${GREEN}✅ No known vulnerabilities in $module Go dependencies${NC}"
            ;;
        3)
            echo -e "${RED}❌ Vulnerabilities found in $module Go dependencies:${NC}"
            echo "$VULN_OUTPUT"
            VULN_MODULES+=("$module")
            ;;
        *)
            echo -e "${RED}❌ govulncheck failed for $module (exit $rc). This is a scan error, not a clean result:${NC}"
            echo "$VULN_OUTPUT"
            ERROR_MODULES+=("$module")
            ;;
    esac
done

if [ "${#ERROR_MODULES[@]}" -gt 0 ]; then
    echo -e "${RED}Scan error in: ${ERROR_MODULES[*]}. Fix the scanner setup and re-run.${NC}"
    exit 1
fi

if [ "${#VULN_MODULES[@]}" -gt 0 ]; then
    echo -e "${RED}Vulnerabilities found in: ${VULN_MODULES[*]}. Please fix before committing.${NC}"
    exit 3
fi

cd "$REPO_ROOT"

# Check for outdated dependencies with known CVEs (quick check).
# Backend-only by design: the outdated-package check is a quick signal for the
# main shipped module; agent and plugins/powerdns are covered by govulncheck above.
echo ""
echo "📋 Checking for outdated security-sensitive packages (backend only)..."

# Check key packages - only show those with updates available (indicated by [...])
cd "$REPO_ROOT/backend"
OUTDATED=$(go list -m -u all 2>/dev/null | grep -E "(crypto|net|quic)" | grep '\[' | head -10 || true)
if [ -n "$OUTDATED" ]; then
    echo -e "⚠️  Outdated packages found:"
    echo "$OUTDATED"
else
    echo -e "${GREEN}All security-sensitive packages are up to date${NC}"
fi
cd "$REPO_ROOT"

echo ""
echo -e "${GREEN}✅ Security scan complete${NC}"
echo ""
echo "💡 For a full container scan, run: make security-scan-full"
