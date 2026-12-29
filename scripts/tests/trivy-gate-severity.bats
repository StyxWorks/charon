#!/usr/bin/env bats
#
# aquasecurity/trivy-action ignores `severity` for SARIF output unless the step also sets
# `limit-severities-for-sarif: 'true'`. A blocking SARIF scan without it fails on MEDIUM and LOW
# findings too, against .github/security-severity-policy.yml.
#
# The extractor is a small awk pass over the raw YAML (no yq in CI). A step starts at `- name:` or `- uses:`.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  EXTRACTOR="$BATS_TEST_TMPDIR/trivy-gates.awk"
  cat > "$EXTRACTOR" <<'AWK'
# Prints "ok" or "unlimited" plus the step name for every blocking SARIF Trivy step.
function flush() {
  if (trivy && sarif && blocking) print (limited ? "ok" : "unlimited") ": " name
  trivy = sarif = blocking = limited = 0
  name = ""
}
FNR == 1 { flush() }
/^ *#/ { next }
/^ *- (name|uses):/ { flush(); name = $0; sub(/^ *- (name|uses): */, "", name) }
/uses: aquasecurity\/trivy-action@/ { trivy = 1 }
/^ *format: *['"]?sarif['"]? *$/ { sarif = 1 }
/^ *exit-code: *['"]?[1-9]/ { blocking = 1 }
/^ *limit-severities-for-sarif: *['"]?true['"]? *$/ { limited = 1 }
END { flush() }
AWK
}

@test "the extractor flags only a blocking SARIF step without the severity limit" {
  fixture="$BATS_TEST_TMPDIR/fixture.yml"
  cat > "$fixture" <<'YAML'
steps:
  - name: Unlimited gate
    uses: aquasecurity/trivy-action@abc # v0
    with:
      format: 'sarif'
      # limit-severities-for-sarif: 'true'
      exit-code: '1'
  - name: Limited gate
    uses: aquasecurity/trivy-action@abc # v0
    with:
      format: 'sarif'
      limit-severities-for-sarif: 'true'
      exit-code: '1'
  - name: Report only
    uses: aquasecurity/trivy-action@abc # v0
    with:
      format: 'sarif'
  - name: Table gate
    uses: aquasecurity/trivy-action@abc # v0
    with:
      format: 'table'
      exit-code: '1'
YAML
  run awk -f "$EXTRACTOR" "$fixture"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 2 ]
  [ "${lines[0]}" = "unlimited: Unlimited gate" ]
  [ "${lines[1]}" = "ok: Limited gate" ]
}

@test "every blocking SARIF Trivy scan in the workflows limits its severities" {
  run awk -f "$EXTRACTOR" "$REPO_ROOT"/.github/workflows/*.yml
  [ "$status" -eq 0 ]
  [[ "$output" != *"unlimited: "* ]]
  [[ "$output" == *"ok: Run Trivy scan on PR image (SARIF - blocking)"* ]]
}
