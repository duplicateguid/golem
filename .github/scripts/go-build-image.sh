#!/usr/bin/env bash
#
# go-build-image.sh — print the pinned Go build image for this repository.
#
# Usage: go-build-image.sh [--prefer-local] [PIN_FILE]
#
# --prefer-local prints localhost/<image>:<tag> instead of an OWN_REGISTRY pin
# when that local copy exists in the docker image store: the name a local
# `gol build images build-go` produces. It lets the root taskfile use an
# unpublished or locally rebuilt image (pulled with `missing`, see
# GO_BUILD_PULL) and is never used by CI, which has no local copy anyway.
#
# Reads the FROM line of .github/go-build-image/Dockerfile (or PIN_FILE) and
# prints the image reference. Fails, printing nothing to stdout, when the file
# is missing, has no single FROM line, or names a rolling tag: a pin that can
# move under a validation run must not happen. The one exception
# is this repository's own image registry (OWN_REGISTRY): its images are
# published as <MAJOR>-latest, tagged from version.yaml, so a major-rolling
# tag is accepted there and nowhere else.
#
# Callers must assign the output before using it (IMAGE="$(...)"), never
# interpolate it inside another command's arguments, so a failure here stops
# the caller under `set -e` instead of yielding an empty image name.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
PREFER_LOCAL=false
if [ "${1:-}" = "--prefer-local" ]; then
  PREFER_LOCAL=true
  shift
fi
PIN_FILE="${1:-$REPO_ROOT/.github/go-build-image/Dockerfile}"
# shellcheck source=.github/scripts/own-registry.sh
. "$REPO_ROOT/.github/scripts/own-registry.sh"

fail() {
  echo "go-build-image.sh: $*" >&2
  exit 1
}

[ -f "$PIN_FILE" ] || fail "pin file $PIN_FILE not found"

refs="$(awk 'toupper($1) == "FROM" { print $2 }' "$PIN_FILE")"
[ -n "$refs" ] || fail "no FROM line in $PIN_FILE"
[ "$(printf '%s\n' "$refs" | wc -l)" -eq 1 ] || fail "more than one FROM line in $PIN_FILE; pin exactly one image"

ref="$refs"
case "$ref" in
  *@sha256:*) ;;
  *)
    tag="${ref##*:}"
    [ "$tag" != "$ref" ] && [[ "$tag" != */* ]] || fail "$ref has no tag; pin an immutable version tag or a digest"
    if [[ "$ref" == "$OWN_REGISTRY"* && "$tag" =~ ^[0-9]+-latest$ ]]; then
      :
    else
      [[ "$tag" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
        fail "$ref uses tag '$tag', which is not an immutable MAJOR.MINOR.PATCH version; rolling tags such as latest or 2-latest are refused"
    fi
    ;;
esac

if [ "$PREFER_LOCAL" = true ] && [[ "$ref" == "$OWN_REGISTRY"* ]]; then
  local_ref="localhost/${ref#"$OWN_REGISTRY"}"
  if docker image inspect --format '{{.Id}}' "$local_ref" >/dev/null 2>&1; then
    ref="$local_ref"
  fi
fi

printf '%s\n' "$ref"
