#!/usr/bin/env bats
#
# Wiring guards for fork pull requests in .github/workflows/docker-build.yml and the
# workflows that consume its artifacts. Fork PRs have a read-only token and no secrets,
# so nothing may push, merge, sign, or upload SARIF for them, and no job may treat a
# local image as a published one. actionlint cannot check these rules.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  WORKFLOW="$REPO_ROOT/.github/workflows/docker-build.yml"
  SECURITY_PR="$REPO_ROOT/.github/workflows/security-pr.yml"
}

# job_block <job id>: the job's lines, from its key up to the next job key.
job_block() {
  awk -v job="  $1:" '
    /^  [a-zA-Z0-9_-]+:$/ { injob = ($0 == job) }
    injob { print }
  ' "$WORKFLOW"
}

# step_block <file> <exact step name>: one step, from its "- name:" line to the next step.
step_block() {
  awk -v name="      - name: $2" '
    /^      - name: / { inblock = ($0 == name) }
    inblock { print }
  ' "$1"
}

# steps_containing <file> <fixed text>: the names of the steps whose block contains the text.
steps_containing() {
  awk -v needle="$2" '
    /^      - name: / { if (block ~ needle && name != "") print name; block = ""; name = $0; sub(/^      - name: /, "", name) }
    { block = block "\n" $0 }
    END { if (block ~ needle && name != "") print name }
  ' "$1"
}

@test "the amd64 and arm64 build jobs keep their names and run the shared build script under retry" {
  for job in build-amd64 build-arm64; do
    block="$(job_block "$job")"
    [ -n "$block" ]
    grep -qF "uses: nick-fields/retry@ad984534de44a9489a53aefd81eb77f87c70dc60 # v4.0.0" <<< "$block"
    grep -qF "command: bash scripts/ci/docker-build-platform.sh" <<< "$block"
  done
}

@test "the build commands live only in the shared script, not in either job" {
  for job in build-amd64 build-arm64; do
    ! grep -qF "docker buildx build" <<< "$(job_block "$job")"
  done
  grep -qF "docker buildx build" "$REPO_ROOT/scripts/ci/docker-build-platform.sh"
}

@test "the build jobs keep their original if guard, so fork PRs still reach them" {
  # Fork PRs build through the same jobs; only the script's output mode differs.
  grep -qF "if: needs.setup.result == 'success' && needs.setup.outputs.skip_build != 'true'" <<< "$(job_block build-amd64)"
  grep -qF "if: needs.setup.result == 'success' && needs.setup.outputs.skip_build != 'true'" <<< "$(job_block build-arm64)"
}

@test "fork amd64 image is saved and uploaded under a name no same-repo consumer reads" {
  save="$(step_block "$WORKFLOW" "Save fork PR image")"
  upload="$(step_block "$WORKFLOW" "Upload fork PR image artifact")"
  [ -n "$save" ]
  [ -n "$upload" ]
  grep -qF "if: env.IS_FORK_PR == 'true'" <<< "$save"
  grep -qF "if: env.IS_FORK_PR == 'true'" <<< "$upload"
  grep -qF 'docker save "${FORK_LOCAL_IMAGE}"' <<< "$save"
  grep -qF "uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2" <<< "$upload"
  grep -qF "name: fork-pr-image-\${{ env.TRIGGER_PR_NUMBER }}" <<< "$upload"
  grep -qF "retention-days: 3" <<< "$upload"
  ! grep -qE "name: pr-image-" <<< "$upload"
}

@test "the fork save and upload steps only run inside build-amd64, never arm64" {
  ! grep -qF "Save fork PR image" <<< "$(job_block build-arm64)"
  ! grep -qF "Upload fork PR image artifact" <<< "$(job_block build-arm64)"
}

@test "merge-and-publish never runs for fork PRs" {
  block="$(job_block merge-and-publish)"
  grep -qF "needs.setup.outputs.is_fork_pr != 'true'" <<< "$block"
  # The old fork exception accepted a skipped smoke test. Fork PRs now never reach this job.
  ! grep -qF "smoke-whats-new.result == 'skipped'" <<< "$block"
}

@test "smoke-whats-new is skipped for fork PRs by the setup output" {
  grep -qF "needs.setup.outputs.is_fork_pr != 'true'" <<< "$(job_block smoke-whats-new)"
}

@test "scan-pr-image waits for both the build and the merge, and scans the fork image without merge" {
  block="$(job_block scan-pr-image)"
  grep -qF "needs: [setup, build-amd64, merge-and-publish]" <<< "$block"
  grep -qF "needs.setup.outputs.is_fork_pr == 'true' && needs.build-amd64.result == 'success'" <<< "$block"
  grep -qF "needs.setup.outputs.is_fork_pr != 'true' && needs.merge-and-publish.result == 'success'" <<< "$block"
}

@test "scan-pr-image loads the fork image from the artifact and never pulls it from a registry" {
  download="$(step_block "$WORKFLOW" "Download fork PR image artifact")"
  load="$(step_block "$WORKFLOW" "Load fork PR image")"
  [ -n "$download" ]
  [ -n "$load" ]
  grep -qF "name: fork-pr-image-\${{ env.TRIGGER_PR_NUMBER }}" <<< "$download"
  grep -qF 'docker load -i "${RUNNER_TEMP}/fork-pr-image/charon-pr-image.tar"' <<< "$load"

  ref="$(step_block "$WORKFLOW" "Load PR image reference")"
  grep -qF 'image_ref=${FORK_LOCAL_IMAGE}' <<< "$ref"

  inspect="$(step_block "$WORKFLOW" "Inspect PR image metadata")"
  grep -qF 'if [[ "${IS_FORK_PR}" != "true" ]]; then' <<< "$inspect"
  grep -qF 'docker pull "${PR_IMAGE_REF}"' <<< "$inspect"
}

@test "every step that uploads SARIF to code scanning is skipped for fork PRs" {
  scan="$BATS_TEST_TMPDIR/scan-pr-image.yml"
  job_block scan-pr-image > "$scan"
  steps="$(steps_containing "$scan" "upload-sarif")"
  [ -n "$steps" ]
  while IFS= read -r name; do
    block="$(step_block "$scan" "$name")"
    grep -qF "env.IS_FORK_PR != 'true'" <<< "$block" || { echo "SARIF upload not gated: $name"; return 1; }
  done <<< "$steps"
}

@test "the workflow defines the fork flag from the event and the fork-only local image tag" {
  grep -qF "IS_FORK_PR: \${{ github.event_name == 'pull_request' && github.event.pull_request.head.repo.full_name != github.repository }}" "$WORKFLOW"
  grep -qF "FORK_LOCAL_IMAGE: charon:fork-pr-\${{ github.run_id }}-amd64" "$WORKFLOW"
}

@test "setup exposes is_fork_pr as a job output for job-level if guards" {
  grep -qF "is_fork_pr: \${{ steps.skip.outputs.is_fork_pr }}" <<< "$(job_block setup)"
  grep -qF 'echo "is_fork_pr=$IS_FORK_PR"' "$WORKFLOW"
}

@test "security-pr replay falls back to the fork artifact and keeps the same tar name" {
  grep -qF 'FORK_ARTIFACT_NAME="fork-pr-image-${PR_NUMBER}"' "$SECURITY_PR"
  grep -qF 'ARTIFACT_NAME="${FORK_ARTIFACT_NAME}"' "$SECURITY_PR"
  grep -qF 'charon-pr-image.tar' "$SECURITY_PR"
}
