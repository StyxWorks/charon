#!/usr/bin/env bash
# Supply chain PR findings helper (used by .github/workflows/supply-chain-pr.yml).
#
# Subcommands:
#   extract <grype-results.json> <findings.json>
#       Keeps Critical and High matches and writes one validated row per match.
#   list <findings.json>
#       Prints the validated rows for the CI step log.
#   render <summary.json> <findings.json> <pr-number> <owner/repo> <server-url> <run-id>
#       Prints the PR comment body (Markdown) built only from validated fields.
#
# Trust model: the scan job runs PR code and writes these files. The publish job holds
# write scopes and treats every field as untrusted. Each row is checked against a strict
# pattern before it is printed or rendered, so no markdown, HTML, @mention or workflow
# command can reach the comment or the log. This script never evaluates its input.
set -euo pipefail

# Comment rows are capped so a large scan cannot flood the PR. The full list stays in the log.
MAX_ROWS=25

ID_RE='^(CVE-[0-9]{4}-[0-9]{4,7}|GHSA(-[a-z0-9]{4}){3})$'
SEVERITY_RE='^(Critical|High)$'
# Optional npm scope (@scope/name), then a path-like name. A bare "@name" is rejected.
PACKAGE_RE='^(@[A-Za-z0-9._-]{1,100}/)?[A-Za-z0-9._/+~-]{1,200}$'
VERSION_RE='^[A-Za-z0-9._+~-]{1,64}$'
COUNT_RE='^[0-9]{1,9}$'
PR_RE='^[0-9]{1,10}$'
RUN_ID_RE='^[0-9]{1,15}$'
REPO_RE='^[A-Za-z0-9._-]{1,100}/[A-Za-z0-9._-]{1,100}$'
SERVER_RE='^https://[A-Za-z0-9.-]{1,253}$'

die() {
  echo "supply-chain-findings: $*" >&2
  exit 1
}

# is_valid_row <json-object>: succeeds when every field matches its pattern.
is_valid_row() {
  local row="$1" id severity package installed fixed
  id=$(jq -r '.id // ""' <<<"${row}")
  severity=$(jq -r '.severity // ""' <<<"${row}")
  package=$(jq -r '.package // ""' <<<"${row}")
  installed=$(jq -r '.installed // ""' <<<"${row}")
  fixed=$(jq -r '.fixed // ""' <<<"${row}")

  [[ "${id}" =~ ${ID_RE} ]] || return 1
  [[ "${severity}" =~ ${SEVERITY_RE} ]] || return 1
  [[ "${package}" =~ ${PACKAGE_RE} ]] || return 1
  [[ "${installed}" =~ ${VERSION_RE} ]] || return 1
  [[ "${fixed}" == "none" || "${fixed}" =~ ${VERSION_RE} ]] || return 1
}

# validated_rows <findings.json>: prints a JSON array of the rows that pass validation,
# most severe first. Rows that fail are dropped and only their count is reported.
validated_rows() {
  local file="$1" row dropped=0
  local -a kept=()

  [[ -f "${file}" ]] || die "findings file not found: ${file}"
  jq -e 'type == "array"' "${file}" >/dev/null 2>&1 || die "findings file is not a JSON array"

  while IFS= read -r row; do
    if is_valid_row "${row}"; then
      kept+=("${row}")
    else
      dropped=$((dropped + 1))
    fi
  done < <(jq -c '.[]' "${file}")

  if [[ "${dropped}" -gt 0 ]]; then
    echo "supply-chain-findings: ${dropped} row(s) failed validation and were dropped" >&2
  fi

  printf '%s\n' "${kept[@]+"${kept[@]}"}" | jq -s 'sort_by(.severity != "Critical", .id, .package)'
}

cmd_extract() {
  local results="$1" out="$2" raw
  [[ -f "${results}" ]] || die "grype results not found: ${results}"
  raw=$(mktemp)
  jq '[.matches[]
        | select(.vulnerability.severity == "Critical" or .vulnerability.severity == "High")
        | {
            id: (.vulnerability.id // ""),
            severity: (.vulnerability.severity // ""),
            package: (.artifact.name // ""),
            installed: (.artifact.version // ""),
            fixed: (((.vulnerability.fix.versions // []) | first) // "none")
          }]' "${results}" >"${raw}"
  validated_rows "${raw}" >"${out}"
  rm -f "${raw}"
}

cmd_list() {
  local findings="$1" rows count
  rows=$(validated_rows "${findings}")
  count=$(jq 'length' <<<"${rows}")

  if [[ "${count}" -eq 0 ]]; then
    echo "No Critical or High findings."
    return 0
  fi

  printf '%-9s %-24s %-44s %-22s %s\n' "SEVERITY" "ID" "PACKAGE" "INSTALLED" "FIXED"
  jq -r '.[] | [.severity, .id, .package, .installed, .fixed] | @tsv' <<<"${rows}" |
    while IFS=$'\t' read -r severity id package installed fixed; do
      printf '%-9s %-24s %-44s %-22s %s\n' "${severity}" "${id}" "${package}" "${installed}" "${fixed}"
    done
  echo "Total Critical/High: ${count}"
}

# count_field <summary.json> <key>: reads one count and rejects anything that is not digits.
count_field() {
  local value
  value=$(jq -r --arg key "$2" '.[$key] // ""' "$1")
  [[ "${value}" =~ ${COUNT_RE} ]] || die "summary field '$2' is not a count"
  printf '%s' "${value}"
}

cmd_render() {
  local summary="$1" findings="$2" pr="$3" repo="$4" server="$5" run_id="$6"
  local component_count critical high medium low total rows status emoji
  local fixed_label row_count withheld link run_url

  [[ "${pr}" =~ ${PR_RE} ]] || die "pr number is not digits"
  [[ "${repo}" =~ ${REPO_RE} ]] || die "repository name is not valid"
  [[ "${server}" =~ ${SERVER_RE} ]] || die "server url is not valid"
  [[ "${run_id}" =~ ${RUN_ID_RE} ]] || die "run id is not digits"
  [[ -f "${summary}" ]] || die "summary file not found: ${summary}"

  component_count=$(count_field "${summary}" component_count)
  critical=$(count_field "${summary}" critical)
  high=$(count_field "${summary}" high)
  medium=$(count_field "${summary}" medium)
  low=$(count_field "${summary}" low)
  total=$(count_field "${summary}" total)

  rows=$(validated_rows "${findings}")
  row_count=$(jq 'length' <<<"${rows}")
  withheld=$((critical + high - row_count))
  if [[ "${withheld}" -lt 0 ]]; then
    withheld=0
  fi

  if [[ "${critical}" -gt 0 || "${high}" -gt 0 ]]; then
    status="FAILED"
    emoji="🚨"
  else
    status="PASSED"
    emoji="✅"
  fi

  link="${server}/${repo}/security/code-scanning?query=pr%3A${pr}"
  run_url="${server}/${repo}/actions/runs/${run_id}"

  echo "## ${emoji} Supply Chain Verification Results"
  echo
  echo "**${status}**"
  echo
  echo "### 📦 SBOM Summary"
  echo "- **Components**: ${component_count}"
  echo
  echo "### 🔍 Vulnerability Scan"
  echo "| Severity | Count |"
  echo "|----------|-------|"
  echo "| Critical | ${critical} |"
  echo "| High | ${high} |"
  echo "| Medium | ${medium} |"
  echo "| Low | ${low} |"
  echo "| **Total** | **${total}** |"
  echo

  if [[ "${row_count}" -eq 0 ]]; then
    echo "No Critical or High findings."
  else
    echo "### 🚨 Critical and High findings"
    echo
    echo "| Severity | ID | Package | Installed | Fixed |"
    echo "|----------|----|---------|-----------|-------|"
    while IFS=$'\t' read -r severity id package installed fixed; do
      if [[ "${fixed}" == "none" ]]; then
        fixed_label="none yet"
      else
        fixed_label="${fixed}"
      fi
      # Package is backticked so a scoped name such as @scope/name cannot become a mention.
      echo "| ${severity} | ${id} | \`${package}\` | ${installed} | ${fixed_label} |"
    done < <(jq -r --argjson max "${MAX_ROWS}" '.[:$max][] | [.severity, .id, .package, .installed, .fixed] | @tsv' <<<"${rows}")
    echo
    if [[ "${row_count}" -gt "${MAX_ROWS}" ]]; then
      echo "Showing ${MAX_ROWS} of ${row_count} findings. The full list is in the workflow log and the code scanning view."
      echo
    fi
    if [[ "${withheld}" -gt 0 ]]; then
      echo "${withheld} finding(s) were withheld from this table because their fields failed validation."
      echo
    fi
    echo "[Code scanning results for this PR](${link})"
    echo
  fi

  echo "### 📎 Artifacts"
  echo "- SBOM (CycloneDX JSON) and Grype results available in workflow artifacts"
  echo
  echo "---"
  echo "<sub>Generated by Supply Chain Verification workflow • [View Details](${run_url})</sub>"
}

main() {
  local cmd="${1:-}"
  shift || true
  case "${cmd}" in
    extract)
      [[ $# -eq 2 ]] || die "usage: extract <grype-results.json> <findings.json>"
      cmd_extract "$1" "$2"
      ;;
    list)
      [[ $# -eq 1 ]] || die "usage: list <findings.json>"
      cmd_list "$1"
      ;;
    render)
      [[ $# -eq 6 ]] || die "usage: render <summary.json> <findings.json> <pr> <owner/repo> <server-url> <run-id>"
      cmd_render "$@"
      ;;
    *)
      die "usage: supply-chain-findings.sh {extract|list|render} ..."
      ;;
  esac
}

main "$@"
