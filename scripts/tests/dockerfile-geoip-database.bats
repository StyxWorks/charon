#!/usr/bin/env bats
#
# The Dockerfile's geoip-database stage (GitHub #2640): it downloads our own copy of
# the country database, pinned by release tag and SHA-256. The stage's RUN script is
# taken from the Dockerfile and run with a stub wget, so no image is built.

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  DF="$REPO_ROOT/Dockerfile"
  # shellcheck source=scripts/lib/dockerfile-stage.sh
  source "$REPO_ROOT/scripts/lib/dockerfile-stage.sh"
  STAGE="$(extract_stage geoip-database "$DF")"

  WORK="$BATS_TEST_TMPDIR/work"
  mkdir -p "$WORK" "$BATS_TEST_TMPDIR/bin"
  export SERVED="$BATS_TEST_TMPDIR/served"
  export WGET_LOG="$BATS_TEST_TMPDIR/wget.log"
  : > "$WGET_LOG"
  echo "the database" > "$SERVED"
  # Serves $SERVED, or fails while it does not exist.
  cat > "$BATS_TEST_TMPDIR/bin/wget" <<'STUB'
#!/usr/bin/env bash
echo "$*" >> "$WGET_LOG"
while (( $# > 1 )); do
  [[ "$1" == -O ]] && out="$2"
  shift
done
cp "$SERVED" "$out"
STUB
  printf '#!/usr/bin/env bash\n' > "$BATS_TEST_TMPDIR/bin/sleep"
  chmod +x "$BATS_TEST_TMPDIR/bin/wget" "$BATS_TEST_TMPDIR/bin/sleep"
  PATH="$BATS_TEST_TMPDIR/bin:$PATH"

  export GEOLITE2_RELEASE_TAG=geolite2-country-20260102
  GEOLITE2_COUNTRY_SHA256="$(sha256sum "$SERVED" | cut -d' ' -f1)"
  export GEOLITE2_COUNTRY_SHA256 REQUIRE_GEOIP_DB=false
}

# run_stage: runs the stage's only RUN instruction in $WORK, as its WORKDIR.
run_stage() {
  local script
  script="$(sed -n '/^RUN /,$p' <<< "$STAGE")"
  run sh -c "cd '$WORK' && ${script#RUN }"
}

@test "the database comes from our own release, pinned by tag and checksum" {
  grep -qE '^ARG GEOLITE2_RELEASE_TAG=geolite2-country-[0-9]{8}$' <<< "$STAGE"
  grep -qE '^ARG GEOLITE2_COUNTRY_SHA256=[0-9a-f]{64}$' <<< "$STAGE"
  grep -qxF 'ARG REQUIRE_GEOIP_DB=false' <<< "$STAGE"
  ! grep -qi 'P3TERX' "$DF"
  run_stage
  [ "$status" -eq 0 ]
  grep -qF "https://github.com/StyxWorks/charon/releases/download/geolite2-country-20260102/GeoLite2-Country.mmdb" "$WGET_LOG"
}

@test "a verified database is kept after one download, and nothing else" {
  REQUIRE_GEOIP_DB=true run_stage
  [ "$status" -eq 0 ]
  cmp "$SERVED" "$WORK/GeoLite2-Country.mmdb"
  [ "$(ls -A "$WORK")" = "GeoLite2-Country.mmdb" ]
  [ "$(wc -l < "$WGET_LOG")" -eq 1 ]
}

@test "a CI build fails with a clear message when the download fails, after retries" {
  rm "$SERVED"
  REQUIRE_GEOIP_DB=true run_stage
  [ "$status" -ne 0 ]
  [[ "$output" == *"ERROR"*"geolite2-country-20260102"* ]]
  [ "$(wc -l < "$WGET_LOG")" -eq 3 ]
}

@test "a CI build fails when the checksum is wrong, and keeps no unverified bytes" {
  echo "other bytes" > "$SERVED"
  REQUIRE_GEOIP_DB=true run_stage
  [ "$status" -ne 0 ]
  [[ "$output" == *"GEOLITE2_COUNTRY_SHA256"* ]]
  [ ! -e "$WORK/GeoLite2-Country.mmdb" ]
}

@test "a local build without the database warns and leaves the missing markers" {
  echo "other bytes" > "$SERVED"
  run_stage
  [ "$status" -eq 0 ]
  [[ "$output" == *"WARNING"*"not enforced"* ]]
  [ ! -e "$WORK/GeoLite2-Country.mmdb" ]
  [ -e "$WORK/GeoLite2-Country.mmdb.placeholder" ]
  [ -e "$WORK/.missing" ]
}

@test "the final image takes the database from the stage, owned by charon" {
  grep -qF 'COPY --from=geoip-database --chown=charon:charon /app/geoip /app/geoip' "$DF"
}

# Every CI build of the image selects its Caddy source with CADDY_BUILDER_SRC, so that
# build argument finds the builds, including ones that are added later.
@test "every CI build of the image requires the database" {
  local file found=0
  while IFS= read -r file; do
    found=$(( found + 1 ))
    grep -qF 'REQUIRE_GEOIP_DB=true' "$file" || { echo "missing in $file" >&2; return 1; }
  done < <(grep -rlE '^[[:space:]]+(--build-arg ")?CADDY_BUILDER_SRC=' \
    "$REPO_ROOT/.github/workflows" "$REPO_ROOT/.github/actions" "$REPO_ROOT/scripts/ci")
  [ "$found" -ge 4 ]
  grep -qF 'REQUIRE_GEOIP_DB=true' "$REPO_ROOT/.github/workflows/build-offline.yml"
}
