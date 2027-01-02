#!/usr/bin/env bash
# Release tags of our own country database copies (scripts/ci/geolite2-release.sh), for
# scripts/ci/*.sh to source. Such a tag names a data file, not a version of Charon, so every
# script that reads all tags or all releases must leave it out.

# shellcheck disable=SC2034 # read by the sourcing script
readonly GEOLITE2_TAG_RE='^geolite2-country-[0-9]{8}$'
