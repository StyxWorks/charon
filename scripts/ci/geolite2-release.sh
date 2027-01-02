#!/usr/bin/env bash
# Keeps Charon's own copy of MaxMind's GeoLite2-Country database (#2640). The provider replaces its
# file at any time and keeps only the last two, so the Dockerfile downloads a copy from a release of
# this repository, pinned by release tag and SHA-256. Used by .github/workflows/update-geolite2.yml.
#
# Each database version gets one pre-release named geolite2-country-YYYYMMDD after the build date in
# the database. Releases here are immutable once published: the file cannot be replaced, and the tag
# name of a deleted release cannot be used again. So everything is checked while it is still a draft.
#
# Subcommands:
#   publish [--dockerfile <file>]     validates the provider's file and publishes it if it has no
#                                     release yet. Prints tag, sha256, old_tag, old_sha256 and moved
#                                     (true when the Dockerfile pins something else) as key=value
#                                     lines for $GITHUB_OUTPUT. Safe to run again after any failure.
#   pin [--dockerfile <file>] --tag <tag> --sha256 <hex>
#                                     points the Dockerfile at a published copy
#   clean-up                          deletes copies that MaxMind's license no longer lets us keep
#   report-failure --run-url <url>    opens an issue, or comments on the one that is still open
#
# Needs curl, jq and a gh login that can write to the repository (GH_TOKEN in CI).
# Exit status: 0 success, 1 failure, 2 usage error.
# Seam for tests: GEOLITE2_RELEASE_RETRY_DELAY (5).
set -euo pipefail
# Without this, a failed call inside $(...) would go on, and an unreadable list look like an empty one.
shopt -s inherit_errexit

# CLI_NAME prefixes the messages that lib/cli-common.sh prints.
# shellcheck disable=SC2034
readonly CLI_NAME="geolite2-release"
SCRIPT_DIR="$(dirname "${BASH_SOURCE[0]}")"
readonly SCRIPT_DIR
# shellcheck source=lib/cli-common.sh
source "$SCRIPT_DIR/lib/cli-common.sh"
# shellcheck source=lib/geolite2-tag.sh
source "$SCRIPT_DIR/lib/geolite2-tag.sh"

readonly REPO="StyxWorks/charon"
readonly PROVIDER_REPO="P3TERX/GeoLite.mmdb"
readonly DATABASE_TYPE="GeoLite2-Country"
readonly ASSET="${DATABASE_TYPE}.mmdb"
readonly SHA_RE='^[0-9a-f]{64}$'
# Real files are 3 to 10 MB. Charon itself accepts a database of up to 32 MiB.
readonly MIN_SIZE=$(( 1024 * 1024 ))
readonly MAX_SIZE=$(( 32 * 1024 * 1024 ))
# MaxMind's license: destroy a version within 30 days after a newer one is released.
readonly LICENSE_DAYS=30
readonly KEEP_DAYS=21
readonly FAILURE_TITLE="The weekly country database update failed"

RETRY_DELAY="${GEOLITE2_RELEASE_RETRY_DELAY:-5}"
WORK_DIR="$(mktemp -d)"
readonly RETRY_DELAY WORK_DIR
trap 'rm -rf "$WORK_DIR"' EXIT

note() { echo "${CLI_NAME}: $*" >&2; }

# ---- files and pins --------------------------------------------------------

sha_of() { sha256sum "$1" | cut -d' ' -f1; }

to_hex() { od -An -v -tx1 | tr -d ' \n'; }

# download <url> <file>: a release can take a moment to appear, so a 404 is retried too.
download() {
  curl -fsSL --retry 5 --retry-all-errors --max-time 120 -o "$2" "$1" || fail "could not download $1"
}

# tag_epoch <tag>: midnight UTC of the build date in the tag.
tag_epoch() { date -u -d "${1##*-}" +%s; }

# read_pin <dockerfile> <ARG name> <pattern>
read_pin() {
  local value
  value="$("$SCRIPT_DIR/dockerfile-arg.sh" "$1" "$2")" || fail "cannot read $2 from $1"
  [[ "$value" =~ $3 ]] || fail "$2 in $1 is malformed: ${value}"
  echo "$value"
}

# build_date <file>: prints the YYYYMMDD build date from the database's own metadata. Fails unless
# the file is a plausible GeoLite2-Country database.
build_date() {
  local file="$1" size offset metadata epoch
  size="$(stat -c %s "$file")"
  (( size >= MIN_SIZE && size <= MAX_SIZE )) || fail "the provider's file has an implausible size: ${size} bytes"

  # MaxMind DB format: the metadata map follows the last copy of this marker, up to the end.
  offset="$(LC_ALL=C grep -aboF $'\xab\xcd\xefMaxMind.com' "$file" | tail -n 1 | cut -d: -f1 || true)"
  [[ -n "$offset" ]] || fail "the provider's file has no MaxMind metadata"
  metadata="$(tail -c "+$(( offset + 1 ))" "$file" | to_hex)"

  # Strings carry their length in the first byte (0x40 + length); 0x0402 starts a 4-byte integer.
  [[ "$metadata" == *"4d$(printf database_type | to_hex)50$(printf %s "$DATABASE_TYPE" | to_hex)"* ]] \
    || fail "the provider's file is not a ${DATABASE_TYPE} database"
  [[ "$metadata" =~ 4b$(printf build_epoch | to_hex)0402([0-9a-f]{8}) ]] \
    || fail "the provider's file has no readable build date"
  epoch=$(( 16#${BASH_REMATCH[1]} ))
  (( epoch <= $(date +%s) )) || fail "the provider's file has a build date in the future: $(date -u -d "@${epoch}" +%F)"
  date -u -d "@${epoch}" +%Y%m%d
}

# ---- publish ---------------------------------------------------------------

release_notes() {
  cat <<'NOTES'
This is the country database that Charon images include, so that access lists can allow or block visitors by country. There is nothing to install: Charon already comes with it.

This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com. The database is shared under the [Creative Commons Attribution-ShareAlike 4.0 license](https://creativecommons.org/licenses/by-sa/4.0/).
NOTES
}

# release_state <tag>: prints absent, draft or published.
release_state() {
  local releases
  releases="$(gh release list --repo "$REPO" --limit 1000 --json tagName,isDraft)"
  jq -r --arg tag "$1" \
    'map(select(.tagName == $tag))[0] | if . == null then "absent" elif .isDraft then "draft" else "published" end' \
    <<< "$releases"
}

# publish_release <tag> <file> <sha256> <absent|draft>: gh's own output goes to stderr, because
# stdout belongs to $GITHUB_OUTPUT.
publish_release() {
  local tag="$1" file="$2" sha="$3" date="${1##*-}"
  if [[ "$4" == draft ]]; then
    note "finishing the draft ${tag} that an interrupted run left behind"
    gh release upload "$tag" "$file" --repo "$REPO" --clobber >&2
  else
    gh release create "$tag" "$file" --repo "$REPO" --draft --prerelease \
      --title "Country database ${date:0:4}-${date:4:2}-${date:6:2}" --notes "$(release_notes)" >&2
  fi
  retry_cmd --attempts 5 --delay "$RETRY_DELAY" -- \
    gh release download "$tag" --repo "$REPO" --pattern "$ASSET" --dir "$WORK_DIR/draft" --clobber >&2
  [[ "$(sha_of "$WORK_DIR/draft/$ASSET")" == "$sha" ]] \
    || fail "the draft ${tag} holds a different file than the one uploaded; run this again"
  # The app's update check and the release credits read the latest release: this must never be it.
  gh release edit "$tag" --repo "$REPO" --draft=false --prerelease --latest=false >&2
}

cmd_publish() {
  parse_flags --dockerfile -- "$@"
  local dockerfile="${FLAGS[--dockerfile]:-Dockerfile}"
  local file="$WORK_DIR/$ASSET" public="$WORK_DIR/public.mmdb"
  local old_tag old_sha sha digest date tag state moved=true
  old_tag="$(read_pin "$dockerfile" GEOLITE2_RELEASE_TAG "$GEOLITE2_TAG_RE")"
  old_sha="$(read_pin "$dockerfile" GEOLITE2_COUNTRY_SHA256 "$SHA_RE")"

  download "https://github.com/${PROVIDER_REPO}/raw/download/${ASSET}" "$file"
  sha="$(sha_of "$file")"
  digest="$(gh api "repos/${PROVIDER_REPO}/releases/latest" --jq ".assets[] | select(.name == \"${ASSET}\") | .digest")"
  [[ "$digest" == "sha256:${sha}" ]] \
    || fail "the provider's file (sha256:${sha}) does not match the digest of its release (${digest:-none}); it may be updating right now, so run this again"
  date="$(build_date "$file")"
  [[ ! "$date" < "${old_tag##*-}" ]] || fail "the provider's file (${date}) is older than the pinned ${old_tag}"

  tag="geolite2-country-${date}"
  state="$(release_state "$tag")"
  if [[ "$state" != published ]]; then
    publish_release "$tag" "$file" "$sha" "$state"
  fi
  download "https://github.com/${REPO}/releases/download/${tag}/${ASSET}" "$public"
  [[ "$(sha_of "$public")" == "$sha" ]] \
    || fail "the published release ${tag} holds a different file than the provider's, and it cannot be changed"
  note "https://github.com/${REPO}/releases/tag/${tag} is public and verified"

  if [[ "$tag $sha" == "$old_tag $old_sha" ]]; then
    moved=false
  else
    note "to pin it: scripts/ci/geolite2-release.sh pin --tag ${tag} --sha256 ${sha}"
  fi
  printf '%s\n' "tag=${tag}" "sha256=${sha}" "old_tag=${old_tag}" "old_sha256=${old_sha}" "moved=${moved}"
}

# ---- pin -------------------------------------------------------------------

cmd_pin() {
  parse_flags --dockerfile --tag --sha256 -- "$@"
  local dockerfile="${FLAGS[--dockerfile]:-Dockerfile}" tag="${FLAGS[--tag]:-}" sha="${FLAGS[--sha256]:-}"
  [[ "$tag" =~ $GEOLITE2_TAG_RE ]] || die_usage "--tag must be geolite2-country-YYYYMMDD: ${tag:-<empty>}"
  [[ "$sha" =~ $SHA_RE ]] || die_usage "--sha256 must be 64 hex digits: ${sha:-<empty>}"
  read_pin "$dockerfile" GEOLITE2_RELEASE_TAG "$GEOLITE2_TAG_RE" >/dev/null
  read_pin "$dockerfile" GEOLITE2_COUNTRY_SHA256 "$SHA_RE" >/dev/null
  sed -i -e "s|^ARG GEOLITE2_RELEASE_TAG=.*|ARG GEOLITE2_RELEASE_TAG=${tag}|" \
    -e "s|^ARG GEOLITE2_COUNTRY_SHA256=.*|ARG GEOLITE2_COUNTRY_SHA256=${sha}|" "$dockerfile"
}

# ---- clean-up --------------------------------------------------------------

# A branch that cannot be read might pin anything, so that stops the clean-up before it deletes.
cmd_clean_up() {
  parse_flags -- "$@"
  local branch dockerfile tag releases newest next now i
  local -A pinned_by=()
  local -a published drafts
  for branch in main development nightly; do
    dockerfile="$(gh api -H 'Accept: application/vnd.github.raw+json' "repos/${REPO}/contents/Dockerfile?ref=${branch}")"
    grep -q '^ARG GEOLITE2_COUNTRY_SHA256=' <<< "$dockerfile" || fail "cannot read the country database pin on ${branch}"
    # A Dockerfile without the tag is from before our own copies and pins none of them.
    tag="$(sed -n 's/^ARG GEOLITE2_RELEASE_TAG=//p' <<< "$dockerfile")"
    [[ -n "$tag" ]] || continue
    [[ "$tag" =~ $GEOLITE2_TAG_RE ]] || fail "the country database pin on ${branch} is malformed: ${tag}"
    pinned_by[$tag]+="${pinned_by[$tag]:+ }${branch}"
  done

  releases="$(gh release list --repo "$REPO" --limit 1000 --json tagName,isDraft)"
  releases="$(jq -r --arg re "$GEOLITE2_TAG_RE" '.[] | select(.tagName | test($re)) | "\(.isDraft) \(.tagName)"' <<< "$releases" | sort)"
  mapfile -t published < <(sed -n 's/^false //p' <<< "$releases")
  mapfile -t drafts < <(sed -n 's/^true //p' <<< "$releases")
  if (( ${#published[@]} == 0 )); then
    note "no country database release yet"
    return 0
  fi
  newest="${published[-1]}"
  now="$(date +%s)"

  # Nobody can use a draft, so one that was overtaken has no reason to wait.
  for tag in "${drafts[@]}"; do
    if [[ "$tag" < "$newest" ]]; then
      note "deleting the draft ${tag}"
      gh release delete "$tag" --repo "$REPO" --yes
    fi
  done

  # The 30 days run from MaxMind's next version, so age is counted from the build date of our next
  # copy, not from the day we published it.
  for (( i = 0; i < ${#published[@]} - 1; i++ )); do
    tag="${published[i]}"
    next="${published[i + 1]}"
    (( now - $(tag_epoch "$next") >= KEEP_DAYS * 86400 )) || continue
    if [[ -n "${pinned_by[$tag]:-}" ]]; then
      echo "::warning title=Old country database still in use::${tag} should be deleted, but it is still pinned on: ${pinned_by[$tag]}. MaxMind's license asks for that by $(date -u -d "${next##*-} +${LICENSE_DAYS} days" +%F). Bring the newer pin to those branches, then run update-geolite2.yml again."
      continue
    fi
    note "deleting ${tag}; ${next} replaced it"
    gh release delete "$tag" --repo "$REPO" --yes --cleanup-tag
  done
}

# ---- report-failure --------------------------------------------------------

cmd_report_failure() {
  parse_flags --run-url -- "$@"
  local run_url="${FLAGS[--run-url]:-}" issues number
  [[ -n "$run_url" ]] || die_usage "--run-url is required"
  issues="$(gh issue list --repo "$REPO" --state open --label automated --limit 200 --json number,title)"
  number="$(jq -r --arg title "$FAILURE_TITLE" 'map(select(.title == $title))[0].number // empty' <<< "$issues")"
  if [[ -n "$number" ]]; then
    gh issue comment "$number" --repo "$REPO" --body "It failed again: ${run_url}"
    return 0
  fi
  gh issue create --repo "$REPO" --label bug --label automated --label ci-cd --label docker --title "$FAILURE_TITLE" \
    --body "Run: ${run_url}

Image builds still work. They keep using the copy that the \`Dockerfile\` pins, but that copy gets older each week, and MaxMind's license limits how long an old copy may stay online.

The log of the run says what went wrong. After fixing it, start the workflow again with \`gh workflow run update-geolite2.yml --ref main\`; that is safe to repeat. Then close this issue. Until it is closed, later failures are added here as comments.

Guide: [Country database updates](https://github.com/${REPO}/blob/main/docs/maintenance/geolite2-checksum-update.md)"
}

main() {
  (( $# > 0 )) || die_usage "usage: geolite2-release.sh <publish|pin|clean-up|report-failure> [flags]"
  local subcommand="$1"
  shift
  case "$subcommand" in
    publish) cmd_publish "$@" ;;
    pin) cmd_pin "$@" ;;
    clean-up) cmd_clean_up "$@" ;;
    report-failure) cmd_report_failure "$@" ;;
    *) die_usage "unknown subcommand: ${subcommand}" ;;
  esac
}

main "$@"
