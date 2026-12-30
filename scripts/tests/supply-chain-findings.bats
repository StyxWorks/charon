#!/usr/bin/env bats
#
# scripts/ci/supply-chain-findings.sh: extraction, validation and rendering of the PR
# supply-chain findings. The publish job feeds it PR-controlled JSON, so these tests cover
# the rejection paths as much as the happy path.

SCRIPT="${BATS_TEST_DIRNAME}/../ci/supply-chain-findings.sh"

setup() {
  WORK="${BATS_TEST_TMPDIR}"
}

# write_grype <file> <jq-matches-array-json>: writes a minimal grype-style results file.
write_grype() {
  printf '{"matches": %s}\n' "$2" >"$1"
}

# match <severity> <id> <package> <version> [fix-json-array]
match_json() {
  local fix="${5:-[]}"
  jq -nc --arg s "$1" --arg id "$2" --arg p "$3" --arg v "$4" --argjson fix "${fix}" \
    '{vulnerability: {id: $id, severity: $s, fix: {versions: $fix}}, artifact: {name: $p, version: $v}}'
}

# write_summary <file> <critical> <high> <medium> <low> <total>
write_summary() {
  jq -n --arg c "$2" --arg h "$3" --arg m "$4" --arg l "$5" --arg t "$6" \
    '{component_count: "100", critical: $c, high: $h, medium: $m, low: $l, total: $t}' >"$1"
}

@test "extract keeps only Critical and High matches, most severe first" {
  write_grype "${WORK}/grype.json" "[
    $(match_json High CVE-2026-157324 busybox 1.38.0-r13),
    $(match_json Medium CVE-2026-157325 busybox 1.38.0-r13),
    $(match_json Critical CVE-2026-100001 openssl 3.0.1-r0 '["3.0.2-r0"]')
  ]"
  run bash "${SCRIPT}" extract "${WORK}/grype.json" "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [ "$(jq 'length' "${WORK}/findings.json")" -eq 2 ]
  [ "$(jq -r '.[0].severity' "${WORK}/findings.json")" = "Critical" ]
  [ "$(jq -r '.[1].id' "${WORK}/findings.json")" = "CVE-2026-157324" ]
}

@test "extract reports the first fixed version, or none when no fix exists" {
  write_grype "${WORK}/grype.json" "[
    $(match_json High CVE-2026-157324 busybox 1.38.0-r13),
    $(match_json High CVE-2026-100002 zlib 1.3.0-r0 '["1.3.1-r0","1.3.2-r0"]')
  ]"
  run bash "${SCRIPT}" extract "${WORK}/grype.json" "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [ "$(jq -r '.[] | select(.package == "busybox") | .fixed' "${WORK}/findings.json")" = "none" ]
  [ "$(jq -r '.[] | select(.package == "zlib") | .fixed' "${WORK}/findings.json")" = "1.3.1-r0" ]
}

@test "validation drops rows with markdown, HTML, mentions or command markers" {
  printf '%s\n' '[
    {"id":"CVE-2026-100003","severity":"High","package":"busybox","installed":"1.38.0-r13","fixed":"none"},
    {"id":"CVE-2026-100004","severity":"High","package":"@evil-team","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100005","severity":"High","package":"<img src=x>","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100006","severity":"High","package":"pkg","installed":"::set-output name=x::1","fixed":"none"},
    {"id":"[x](y)","severity":"High","package":"pkg","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100007","severity":"Low","package":"pkg","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100008","severity":"High","package":"pkg","installed":"1.0","fixed":"2.0\n::error::x"}
  ]' >"${WORK}/findings.json"
  run bash "${SCRIPT}" list "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"Total Critical/High: 1"* ]]
  [[ "${output}" != *"::"* ]]
  [[ "${output}" != *"@evil"* ]]
}

@test "list prints the table columns for the step log" {
  printf '%s\n' '[{"id":"CVE-2026-157324","severity":"High","package":"busybox","installed":"1.38.0-r13","fixed":"none"}]' >"${WORK}/findings.json"
  run bash "${SCRIPT}" list "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"CVE-2026-157324"* ]]
  [[ "${output}" == *"busybox"* ]]
  [[ "${output}" == *"1.38.0-r13"* ]]
  [[ "${output}" == *"Total Critical/High: 1"* ]]
}

@test "list reports no findings when the file is empty" {
  echo '[]' >"${WORK}/findings.json"
  run bash "${SCRIPT}" list "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"No Critical or High findings."* ]]
}

@test "render marks High findings as FAILED and lists them in a table" {
  printf '%s\n' '[{"id":"CVE-2026-157324","severity":"High","package":"busybox","installed":"1.38.0-r13","fixed":"none"}]' >"${WORK}/findings.json"
  write_summary "${WORK}/summary.json" 0 1 0 0 1
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 2590 StyxWorks/charon https://github.com 123
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"**FAILED**"* ]]
  [[ "${output}" != *"WARNING"* ]]
  [[ "${output}" == *'| High | CVE-2026-157324 | `busybox` | 1.38.0-r13 | none yet |'* ]]
  [[ "${output}" == *"query=pr%3A2590"* ]]
}

@test "render reports PASSED when only Medium findings exist" {
  echo '[]' >"${WORK}/findings.json"
  write_summary "${WORK}/summary.json" 0 0 4 0 4
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 7 StyxWorks/charon https://github.com 1
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"**PASSED**"* ]]
  [[ "${output}" == *"No Critical or High findings."* ]]
}

@test "render caps the table at 25 rows and says so" {
  jq -n '[range(0; 30) | {id: ("CVE-2026-" + ((100000 + .) | tostring)), severity: "High", package: "pkg", installed: "1.0", fixed: "none"}]' >"${WORK}/findings.json"
  write_summary "${WORK}/summary.json" 0 30 0 0 30
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 9 StyxWorks/charon https://github.com 1
  [ "${status}" -eq 0 ]
  [ "$(grep -c '^| High | CVE-' <<<"${output}")" -eq 25 ]
  [[ "${output}" == *"Showing 25 of 30 findings"* ]]
}

@test "render says how many findings were withheld by validation" {
  printf '%s\n' '[{"id":"CVE-2026-157324","severity":"High","package":"busybox","installed":"1.38.0-r13","fixed":"none"}]' >"${WORK}/findings.json"
  write_summary "${WORK}/summary.json" 0 2 0 0 2
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 9 StyxWorks/charon https://github.com 1
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"1 finding(s) were withheld"* ]]
}

@test "render rejects a non-numeric PR number" {
  echo '[]' >"${WORK}/findings.json"
  write_summary "${WORK}/summary.json" 0 0 0 0 0
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" "2590;rm" StyxWorks/charon https://github.com 1
  [ "${status}" -ne 0 ]
}

@test "render rejects a non-HTTPS server URL and a malformed repository" {
  echo '[]' >"${WORK}/findings.json"
  write_summary "${WORK}/summary.json" 0 0 0 0 0
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 1 StyxWorks/charon "javascript:alert(1)" 1
  [ "${status}" -ne 0 ]
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 1 "StyxWorks/charon]" https://github.com 1
  [ "${status}" -ne 0 ]
}

@test "render rejects a count that is not digits" {
  echo '[]' >"${WORK}/findings.json"
  jq -n '{component_count: "1", critical: "0 <script>", high: "0", medium: "0", low: "0", total: "0"}' >"${WORK}/summary.json"
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 1 StyxWorks/charon https://github.com 1
  [ "${status}" -ne 0 ]
}

@test "unknown subcommand and missing files fail" {
  run bash "${SCRIPT}" bogus
  [ "${status}" -ne 0 ]
  run bash "${SCRIPT}" list "${WORK}/missing.json"
  [ "${status}" -ne 0 ]
}

@test "validation accepts a scoped npm package and renders it in backticks" {
  printf '%s\n' '[{"id":"CVE-2026-100009","severity":"High","package":"@scope/name","installed":"1.0.0","fixed":"1.0.1"}]' >"${WORK}/findings.json"
  run bash "${SCRIPT}" list "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"Total Critical/High: 1"* ]]
  write_summary "${WORK}/summary.json" 0 1 0 0 1
  run bash "${SCRIPT}" render "${WORK}/summary.json" "${WORK}/findings.json" 3 StyxWorks/charon https://github.com 1
  [ "${status}" -eq 0 ]
  [[ "${output}" == *'| High | CVE-2026-100009 | `@scope/name` | 1.0.0 | 1.0.1 |'* ]]
}

@test "validation rejects mention-like and malformed scoped package names" {
  printf '%s\n' '[
    {"id":"CVE-2026-100010","severity":"High","package":"@team","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100011","severity":"High","package":"@a/b@c","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100012","severity":"High","package":"@scope/na me","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100013","severity":"High","package":"@@scope/name","installed":"1.0","fixed":"none"},
    {"id":"CVE-2026-100014","severity":"High","package":"@scope/`cmd`","installed":"1.0","fixed":"none"}
  ]' >"${WORK}/findings.json"
  run bash "${SCRIPT}" list "${WORK}/findings.json"
  [ "${status}" -eq 0 ]
  [[ "${output}" == *"No Critical or High findings."* ]]
}
