#!/usr/bin/env bats
#
# scripts/ci/geolite2-release.sh: validation of the provider's country database,
# publishing our own copy as a release, moving the Dockerfile pin, deleting old
# copies and reporting a failed run. `gh` and `curl` are stubs on PATH that keep
# releases as folders below $STUB_DIR/releases, so no network is used.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  SCRIPT="$REPO_ROOT/scripts/ci/geolite2-release.sh"
  STUB_DIR="$BATS_TEST_TMPDIR/stubs"
  mkdir -p "$STUB_DIR/bin" "$STUB_DIR/releases" "$STUB_DIR/branches"
  : > "$STUB_DIR/calls"
  export STUB_DIR
  export GEOLITE2_RELEASE_RETRY_DELAY=0
  unset STUB_FAIL
  write_stubs
  PATH="$STUB_DIR/bin:$PATH"

  DOCKERFILE="$BATS_TEST_TMPDIR/Dockerfile"
  OLD_TAG="$(tag_days_ago 10)"
  OLD_SHA="$(printf 'a%.0s' {1..64})"
  write_dockerfile "$DOCKERFILE" "$OLD_TAG" "$OLD_SHA"
  NEW_TAG="$(tag_days_ago 3)"
  provider_file "$(epoch_days_ago 3)"
}

# ---- fixtures --------------------------------------------------------------

epoch_days_ago() { date -u -d "-$1 days" +%s; }
tag_days_ago() { date -u -d "-$1 days" +geolite2-country-%Y%m%d; }
sha_of() { sha256sum "$1" | cut -d' ' -f1; }

write_dockerfile() {
  printf 'FROM scratch\nARG GEOLITE2_RELEASE_TAG=%s\nARG GEOLITE2_COUNTRY_SHA256=%s\nRUN true\n' "$2" "$3" > "$1"
}

# make_mmdb <file> <build epoch> [database type] [padding bytes]: padding, then the
# metadata section of a MaxMind DB file with a length-prefixed type and a 4-byte epoch.
make_mmdb() {
  local file="$1" epoch="$2" type="${3:-GeoLite2-Country}" padding="${4:-2097152}"
  {
    head -c "$padding" /dev/zero
    printf '\xab\xcd\xefMaxMind.com\xe9'
    printf '\x4bbuild_epoch\x04\x02%b' "$(printf '\\x%02x\\x%02x\\x%02x\\x%02x' \
      $(( epoch >> 24 & 255 )) $(( epoch >> 16 & 255 )) $(( epoch >> 8 & 255 )) $(( epoch & 255 )))"
    printf '\x4ddatabase_type%b%s' "$(printf '\\x%02x' $(( 0x40 + ${#type} )))" "$type"
    printf '\x4aip_version\xa1\x06'
  } > "$file"
}

# provider_file <build epoch> [type] [padding]: what the provider serves, with a
# matching release digest.
provider_file() {
  make_mmdb "$STUB_DIR/provider.mmdb" "$@"
  echo "sha256:$(sha_of "$STUB_DIR/provider.mmdb")" > "$STUB_DIR/provider.digest"
}

# have_release <tag> <draft|published> [asset file]
have_release() {
  mkdir -p "$STUB_DIR/releases/$1"
  echo "$2" > "$STUB_DIR/releases/$1/state"
  if [[ -n "${3:-}" ]]; then
    cp "$3" "$STUB_DIR/releases/$1/GeoLite2-Country.mmdb"
  fi
}

release_state() { cat "$STUB_DIR/releases/$1/state"; }

# branches_pin <main> <development> <nightly>: release tags pinned on each branch.
branches_pin() {
  write_dockerfile "$STUB_DIR/branches/main" "$1" "$OLD_SHA"
  write_dockerfile "$STUB_DIR/branches/development" "$2" "$OLD_SHA"
  write_dockerfile "$STUB_DIR/branches/nightly" "$3" "$OLD_SHA"
}

# STUB_FAIL is a text; a stub call that contains it fails before it does anything.
write_stubs() {
  cat > "$STUB_DIR/bin/gh" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'gh %s\n' "$*" >> "$STUB_DIR/calls"
if [[ -n "${STUB_FAIL:-}" && "$*" == *"$STUB_FAIL"* ]]; then
  echo "HTTP 500: stub failure" >&2
  exit 1
fi
R="$STUB_DIR/releases"
case "$1 $2" in
  "api repos/P3TERX/GeoLite.mmdb/releases/latest") cat "$STUB_DIR/provider.digest" ;;
  "api -H") cat "$STUB_DIR/branches/${4##*ref=}" ;;
  "release list")
    for dir in "$R"/*/; do
      [[ -d "$dir" ]] || continue
      jq -cn --arg t "$(basename "$dir")" --arg s "$(cat "$dir/state")" '{tagName: $t, isDraft: ($s == "draft")}'
    done | jq -s .
    ;;
  "release create") mkdir "$R/$3"; echo draft > "$R/$3/state"; cp "$4" "$R/$3/"; echo "https://example.invalid/$3" ;;
  "release upload") cp "$4" "$R/$3/" ;;
  "release download")
    dir="$(sed -n 's/.* --dir \([^ ]*\).*/\1/p' <<< "$*")"
    mkdir -p "$dir"
    cp "$R/$3/GeoLite2-Country.mmdb" "$dir/"
    [[ -z "${STUB_CORRUPT_DRAFT:-}" ]] || echo damaged >> "$dir/GeoLite2-Country.mmdb"
    ;;
  "release edit") [[ -d "$R/$3" ]]; echo published > "$R/$3/state"; echo "https://example.invalid/$3" ;;
  "release delete") rm -r "${R:?}/$3" ;;
  "issue list") cat "$STUB_DIR/issues.json" ;;
  "issue create" | "issue comment") ;;
  *) echo "unexpected gh call: $*" >&2; exit 99 ;;
esac
STUB

  cat > "$STUB_DIR/bin/curl" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'curl %s\n' "$*" >> "$STUB_DIR/calls"
if [[ -n "${STUB_FAIL:-}" && "$*" == *"$STUB_FAIL"* ]]; then exit 22; fi
while (( $# > 0 )); do
  case "$1" in
    -o) out="$2"; shift ;;
    https://*) url="$1" ;;
  esac
  shift
done
case "$url" in
  https://github.com/P3TERX/GeoLite.mmdb/*) cp "$STUB_DIR/provider.mmdb" "$out" ;;
  https://github.com/StyxWorks/charon/releases/download/*)
    tag="$(basename "$(dirname "$url")")"
    [[ "$(cat "$STUB_DIR/releases/$tag/state" 2>/dev/null)" == published ]] || exit 22
    cp "$STUB_DIR/releases/$tag/$(basename "$url")" "$out"
    ;;
  *) exit 99 ;;
esac
STUB
  chmod +x "$STUB_DIR/bin/gh" "$STUB_DIR/bin/curl"
}

run_script() { run bash "$SCRIPT" "$@"; }
run_publish() { run_script publish --dockerfile "$DOCKERFILE"; }
calls() { grep -cF -- "$1" "$STUB_DIR/calls" || true; }

# ---- publish: refusing a bad provider file ---------------------------------

# refuses <text>: publish fails, says why, and never creates a release.
refuses() {
  run_publish
  [ "$status" -eq 1 ]
  [[ "$output" == *"$1"* ]]
  [ "$(calls 'gh release create')" -eq 0 ]
  [ "$(calls 'gh release upload')" -eq 0 ]
}

@test "publish refuses a file that differs from the provider's release digest" {
  echo "sha256:$(printf 'f%.0s' {1..64})" > "$STUB_DIR/provider.digest"
  refuses "does not match the digest"
}

@test "publish refuses a file when the provider publishes no digest for it" {
  : > "$STUB_DIR/provider.digest"
  refuses "does not match the digest"
}

@test "publish refuses a file without the MaxMind metadata marker" {
  head -c 2097152 /dev/zero > "$STUB_DIR/provider.mmdb"
  echo "sha256:$(sha_of "$STUB_DIR/provider.mmdb")" > "$STUB_DIR/provider.digest"
  refuses "no MaxMind metadata"
}

@test "publish refuses another database type" {
  provider_file "$(epoch_days_ago 3)" GeoLite2-City
  refuses "not a GeoLite2-Country database"
}

@test "publish refuses a file that is too small or too large" {
  provider_file "$(epoch_days_ago 3)" GeoLite2-Country 1000
  refuses "implausible size"
  provider_file "$(epoch_days_ago 3)" GeoLite2-Country 33554432
  refuses "implausible size"
}

@test "publish refuses a build date in the future" {
  provider_file "$(date -u -d '+2 days' +%s)"
  refuses "in the future"
}

@test "publish refuses a build date older than the pinned one" {
  provider_file "$(epoch_days_ago 20)"
  refuses "older than the pinned"
}

@test "publish fails when the download keeps failing" {
  export STUB_FAIL="P3TERX/GeoLite.mmdb/raw"
  refuses "could not download"
}

@test "publish refuses a Dockerfile whose pin is not a country database tag" {
  write_dockerfile "$DOCKERFILE" v1.2.3 "$OLD_SHA"
  refuses "GEOLITE2_RELEASE_TAG"
}

# ---- publish: our own copy -------------------------------------------------

@test "publish drafts, uploads, publishes and checks a new copy, and reports that the pin moved" {
  run bash -c "bash '$SCRIPT' publish --dockerfile '$DOCKERFILE' 2>/dev/null"
  [ "$status" -eq 0 ]
  # stdout goes to $GITHUB_OUTPUT, so it must hold nothing but these lines.
  [ "${#lines[@]}" -eq 5 ]
  [ "${lines[0]}" = "tag=$NEW_TAG" ]
  [ "${lines[1]}" = "sha256=$(sha_of "$STUB_DIR/provider.mmdb")" ]
  [ "${lines[2]}" = "old_tag=$OLD_TAG" ]
  [ "${lines[3]}" = "old_sha256=$OLD_SHA" ]
  [ "${lines[4]}" = "moved=true" ]
  [ "$(release_state "$NEW_TAG")" = published ]
  cmp "$STUB_DIR/provider.mmdb" "$STUB_DIR/releases/$NEW_TAG/GeoLite2-Country.mmdb"
  grep -qF "curl -fsSL" "$STUB_DIR/calls"
  grep -qF "https://github.com/StyxWorks/charon/releases/download/$NEW_TAG/GeoLite2-Country.mmdb" "$STUB_DIR/calls"
}

@test "a country database release is a pre-release and never the latest release" {
  run_publish
  [ "$status" -eq 0 ]
  grep -qE "^gh release create $NEW_TAG .*--draft --prerelease" "$STUB_DIR/calls"
  grep -qE "^gh release edit $NEW_TAG .*--draft=false --prerelease --latest=false" "$STUB_DIR/calls"
}

@test "the release notes say what the file is and credit MaxMind" {
  run_publish
  [ "$status" -eq 0 ]
  grep -qF "nothing to install" "$STUB_DIR/calls"
  grep -qF "This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com." "$STUB_DIR/calls"
}

@test "publish with the current file already pinned publishes the missing release and reports no move" {
  write_dockerfile "$DOCKERFILE" "$NEW_TAG" "$(sha_of "$STUB_DIR/provider.mmdb")"
  run_publish
  [ "$status" -eq 0 ]
  [ "$(release_state "$NEW_TAG")" = published ]
  [[ "$output" == *"moved=false"* ]]
}

@test "publish leaves an existing release alone when it holds the same file" {
  have_release "$NEW_TAG" published "$STUB_DIR/provider.mmdb"
  run_publish
  [ "$status" -eq 0 ]
  [[ "$output" == *"moved=true"* ]]
  [ "$(calls 'gh release create')" -eq 0 ]
  [ "$(calls 'gh release upload')" -eq 0 ]
  [ "$(calls 'gh release edit')" -eq 0 ]
}

@test "publish stops when the existing release holds a different file" {
  echo different > "$BATS_TEST_TMPDIR/other"
  have_release "$NEW_TAG" published "$BATS_TEST_TMPDIR/other"
  run_publish
  [ "$status" -eq 1 ]
  [[ "$output" == *"$NEW_TAG"*"different file"* ]]
  [[ "$output" != *"moved="* ]]
}

@test "a run cut off after the draft is finished by running it again" {
  export STUB_FAIL="release edit"
  run_publish
  [ "$status" -ne 0 ]
  [[ "$output" != *"moved="* ]]
  [ "$(release_state "$NEW_TAG")" = draft ]
  unset STUB_FAIL
  run_publish
  [ "$status" -eq 0 ]
  [ "$(release_state "$NEW_TAG")" = published ]
  [ "$(calls 'gh release create')" -eq 1 ]
}

@test "a draft that was cut off before its upload gets the file on the next run" {
  have_release "$NEW_TAG" draft
  run_publish
  [ "$status" -eq 0 ]
  [ "$(release_state "$NEW_TAG")" = published ]
  cmp "$STUB_DIR/provider.mmdb" "$STUB_DIR/releases/$NEW_TAG/GeoLite2-Country.mmdb"
}

@test "a damaged upload is never published" {
  export STUB_CORRUPT_DRAFT=1
  run_publish
  [ "$status" -eq 1 ]
  [[ "$output" == *"draft"*"different file"* ]]
  [ "$(release_state "$NEW_TAG")" = draft ]
}

@test "publish fails when the releases cannot be listed" {
  export STUB_FAIL="release list"
  refuses "HTTP 500"
}

# ---- pin -------------------------------------------------------------------

@test "pin moves both ARGs and nothing else" {
  sha="$(printf 'b%.0s' {1..64})"
  run_script pin --dockerfile "$DOCKERFILE" --tag "$NEW_TAG" --sha256 "$sha"
  [ "$status" -eq 0 ]
  write_dockerfile "$BATS_TEST_TMPDIR/expected" "$NEW_TAG" "$sha"
  diff "$BATS_TEST_TMPDIR/expected" "$DOCKERFILE"
}

@test "pin rejects a malformed tag or checksum and leaves the file unchanged" {
  cp "$DOCKERFILE" "$BATS_TEST_TMPDIR/before"
  run_script pin --dockerfile "$DOCKERFILE" --tag v1.2.3 --sha256 "$OLD_SHA"
  [ "$status" -eq 2 ]
  run_script pin --dockerfile "$DOCKERFILE" --tag "$NEW_TAG" --sha256 abc
  [ "$status" -eq 2 ]
  diff "$BATS_TEST_TMPDIR/before" "$DOCKERFILE"
}

@test "pin fails when the Dockerfile has no pin to move" {
  printf 'FROM scratch\nARG GEOLITE2_COUNTRY_SHA256=%s\n' "$OLD_SHA" > "$DOCKERFILE"
  run_script pin --dockerfile "$DOCKERFILE" --tag "$NEW_TAG" --sha256 "$OLD_SHA"
  [ "$status" -eq 1 ]
  [[ "$output" == *"GEOLITE2_RELEASE_TAG"* ]]
}

@test "the repository's Dockerfile has a pin that the script can read and move" {
  cp "$REPO_ROOT/Dockerfile" "$DOCKERFILE"
  sha="$(printf 'c%.0s' {1..64})"
  run_script pin --dockerfile "$DOCKERFILE" --tag "$NEW_TAG" --sha256 "$sha"
  [ "$status" -eq 0 ]
  [ "$(diff "$REPO_ROOT/Dockerfile" "$DOCKERFILE" | grep -c '^>')" -eq 2 ]
}

# ---- clean-up --------------------------------------------------------------

@test "clean-up deletes an unpinned copy and its tag once a newer database is 21 days old" {
  have_release "$(tag_days_ago 28)" published
  have_release "$(tag_days_ago 21)" published
  branches_pin "$(tag_days_ago 21)" "$(tag_days_ago 21)" "$(tag_days_ago 21)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ ! -d "$STUB_DIR/releases/$(tag_days_ago 28)" ]
  [ -d "$STUB_DIR/releases/$(tag_days_ago 21)" ]
  grep -qE "^gh release delete $(tag_days_ago 28) .*--cleanup-tag" "$STUB_DIR/calls"
}

@test "clean-up keeps a copy until the next newer database is 21 days old" {
  have_release "$(tag_days_ago 60)" published
  have_release "$(tag_days_ago 20)" published
  have_release "$(tag_days_ago 6)" published
  branches_pin "$(tag_days_ago 6)" "$(tag_days_ago 6)" "$(tag_days_ago 6)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ "$(calls 'gh release delete')" -eq 0 ]
}

@test "clean-up keeps a pinned copy and warns with the branch and the license deadline" {
  have_release "$(tag_days_ago 40)" published
  have_release "$(tag_days_ago 25)" published
  branches_pin "$(tag_days_ago 40)" "$(tag_days_ago 25)" "$(tag_days_ago 40)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ "$(calls 'gh release delete')" -eq 0 ]
  [[ "$output" == *"::warning"*"$(tag_days_ago 40)"*"main nightly"*"$(date -u -d '+5 days' +%Y-%m-%d)"* ]]
}

@test "clean-up never deletes the newest copy, however old it is" {
  have_release "$(tag_days_ago 300)" published
  branches_pin "$(tag_days_ago 400)" "$(tag_days_ago 400)" "$(tag_days_ago 400)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ "$(calls 'gh release delete')" -eq 0 ]
}

@test "clean-up never touches a release with any other tag" {
  have_release v0.1.0 published
  have_release geolite2-country-2026 published
  have_release "$(tag_days_ago 90)-rc1" published
  have_release "x$(tag_days_ago 90)" published
  have_release geolite2-city-20260101 draft
  have_release "$(tag_days_ago 30)" published
  branches_pin "$(tag_days_ago 30)" "$(tag_days_ago 30)" "$(tag_days_ago 30)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ "$(calls 'gh release delete')" -eq 0 ]
}

@test "clean-up deletes a leftover draft as soon as a newer copy is public" {
  have_release "$(tag_days_ago 9)" draft
  have_release "$(tag_days_ago 2)" published
  branches_pin "$(tag_days_ago 2)" "$(tag_days_ago 2)" "$(tag_days_ago 2)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ ! -d "$STUB_DIR/releases/$(tag_days_ago 9)" ]
}

@test "a draft does not count as a newer copy and is kept while it is the newest" {
  have_release "$(tag_days_ago 60)" published
  have_release "$(tag_days_ago 30)" draft
  branches_pin "$(tag_days_ago 90)" "$(tag_days_ago 90)" "$(tag_days_ago 90)"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ "$(calls 'gh release delete')" -eq 0 ]
}

@test "clean-up treats a Dockerfile from before our own copies as pinning none" {
  have_release "$(tag_days_ago 40)" published
  have_release "$(tag_days_ago 25)" published
  branches_pin "$(tag_days_ago 25)" "$(tag_days_ago 25)" "$(tag_days_ago 25)"
  printf 'FROM scratch\nARG GEOLITE2_COUNTRY_SHA256=%s\n' "$OLD_SHA" > "$STUB_DIR/branches/main"
  run_script clean-up
  [ "$status" -eq 0 ]
  [ ! -d "$STUB_DIR/releases/$(tag_days_ago 40)" ]
}

@test "clean-up deletes nothing when a branch's pin cannot be read" {
  have_release "$(tag_days_ago 40)" published
  have_release "$(tag_days_ago 25)" published
  branches_pin "$(tag_days_ago 25)" "$(tag_days_ago 25)" "$(tag_days_ago 25)"
  STUB_FAIL="ref=nightly" run_script clean-up
  [ "$status" -eq 1 ]
  : > "$STUB_DIR/branches/nightly"
  run_script clean-up
  [ "$status" -eq 1 ]
  write_dockerfile "$STUB_DIR/branches/nightly" geolite2-country-oops "$OLD_SHA"
  run_script clean-up
  [ "$status" -eq 1 ]
  [[ "$output" == *"nightly"* ]]
  [ "$(calls 'gh release delete')" -eq 0 ]
}

@test "clean-up succeeds when there is no copy yet" {
  branches_pin "$OLD_TAG" "$OLD_TAG" "$OLD_TAG"
  run_script clean-up
  [ "$status" -eq 0 ]
}

# ---- report-failure --------------------------------------------------------

@test "report-failure opens one issue, and comments on it while it is open" {
  echo '[{"number":7,"title":"Something else about the country database"}]' > "$STUB_DIR/issues.json"
  run_script report-failure --run-url https://example.invalid/run/1
  [ "$status" -eq 0 ]
  [ "$(calls 'gh issue create')" -eq 1 ]
  grep -qF "https://example.invalid/run/1" "$STUB_DIR/calls"
  title="$(sed -n 's/^gh issue create .*--title \(.*\) --body .*/\1/p' "$STUB_DIR/calls")"
  [ -n "$title" ]
  jq -n --arg t "$title" '[{number: 42, title: $t}]' > "$STUB_DIR/issues.json"
  run_script report-failure --run-url https://example.invalid/run/2
  [ "$status" -eq 0 ]
  [ "$(calls 'gh issue create')" -eq 1 ]
  grep -qE "^gh issue comment 42 .*https://example.invalid/run/2" "$STUB_DIR/calls"
}

@test "unknown subcommands and flags are usage errors" {
  run_script frobnicate
  [ "$status" -eq 2 ]
  run_script
  [ "$status" -eq 2 ]
  run_script clean-up --force yes
  [ "$status" -eq 2 ]
}
