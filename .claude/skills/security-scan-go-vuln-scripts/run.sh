#!/usr/bin/env bash
# Security Scan Go Vulnerability - Execution Script
#
# This script runs the pinned govulncheck to detect known vulnerabilities in Go
# code and dependencies. The pin is read from scripts/security-scan.sh so the
# skill and the repo scan can never disagree.
#
# govulncheck exit codes: 0 clean, 3 vulnerabilities found, anything else is a
# scan error. The binary is run directly, not through `go run`, which would
# collapse exit code 3 into 1 (GitHub #2400).

set -euo pipefail

# Source helper scripts
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SKILLS_SCRIPTS_DIR="$(cd "${SCRIPT_DIR}/../scripts" && pwd)"

# shellcheck source=../scripts/_logging_helpers.sh
source "${SKILLS_SCRIPTS_DIR}/_logging_helpers.sh"
# shellcheck source=../scripts/_error_handling_helpers.sh
source "${SKILLS_SCRIPTS_DIR}/_error_handling_helpers.sh"
# shellcheck source=../scripts/_environment_helpers.sh
source "${SKILLS_SCRIPTS_DIR}/_environment_helpers.sh"

PROJECT_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"

# shellcheck source=../../../scripts/lib/go-toolchain.sh
source "${PROJECT_ROOT}/scripts/lib/go-toolchain.sh"
# shellcheck source=../../../scripts/lib/govulncheck.sh
source "${PROJECT_ROOT}/scripts/lib/govulncheck.sh"

# Validate environment
log_step "ENVIRONMENT" "Validating prerequisites"
validate_go_environment "1.23" || error_exit "Go 1.23+ is required"

# Set defaults
set_default_env "GOVULNCHECK_FORMAT" "text"

# Parse arguments
FORMAT="${1:-${GOVULNCHECK_FORMAT}}"
MODE="${2:-source}"

# Validate format
case "${FORMAT}" in
    text|json|sarif)
        ;;
    *)
        log_error "Invalid format: ${FORMAT}. Must be one of: text, json, sarif"
        exit 1
        ;;
esac

# Validate mode
case "${MODE}" in
    source|binary)
        ;;
    *)
        log_error "Invalid mode: ${MODE}. Must be one of: source, binary"
        exit 1
        ;;
esac

# Change to backend directory
cd "${PROJECT_ROOT}/backend"

# Check for go.mod
if [[ ! -f "go.mod" ]]; then
    log_error "go.mod not found in backend directory"
    exit 1
fi

# Use the workspace toolchain, then resolve the pinned govulncheck binary.
go_toolchain_on_path "${PROJECT_ROOT}" || error_exit "Could not select the Go workspace toolchain"
GOVULNCHECK_VERSION="$(govulncheck_pinned_version "${PROJECT_ROOT}/scripts/security-scan.sh")" \
    || error_exit "Could not read the pinned govulncheck version"
GOVULNCHECK_BIN="$(govulncheck_ensure "${GOVULNCHECK_VERSION}")" \
    || error_exit "Could not install govulncheck@${GOVULNCHECK_VERSION}"

# Build govulncheck arguments
GOVULNCHECK_ARGS=()
if [[ "${FORMAT}" != "text" ]]; then
    GOVULNCHECK_ARGS+=("-format=${FORMAT}")
fi
if [[ "${MODE}" != "source" ]]; then
    GOVULNCHECK_ARGS+=("-mode=${MODE}")
fi
GOVULNCHECK_ARGS+=("./...")

# Execute the scan
log_step "SCANNING" "Running Go vulnerability check (govulncheck@${GOVULNCHECK_VERSION})"
log_info "Format: ${FORMAT}"
log_info "Mode: ${MODE}"
log_info "Working directory: $(pwd)"

exit_code=0
"${GOVULNCHECK_BIN}" "${GOVULNCHECK_ARGS[@]}" || exit_code=$?

if [[ ${exit_code} -eq 0 ]]; then
    log_success "No vulnerabilities found"
    exit 0
fi

if [[ ${exit_code} -eq 3 ]]; then
    log_error "Vulnerabilities detected (exit code 3)"
    log_info "Review the output above for details and remediation advice"
else
    log_error "Vulnerability scan failed with exit code: ${exit_code}"
fi
exit "${exit_code}"
