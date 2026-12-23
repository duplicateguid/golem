#!/usr/bin/env bash
#
# ensure-build-image.sh — make one of this repository's build images available
# in the local docker image store, and print its reference.
#
# Usage: ensure-build-image.sh [--from-source] [IMAGE]
#
# IMAGE is an image reference. Without it the script resolves the pinned Go
# build image through go-build-image.sh.
#
# The images under this repository's own registry are published only by a
# release from main. A run that comes before the first release, or one whose
# token cannot read the package, cannot pull them. Rather than fail, this script
# then builds the image from images/<name> and tags it with the requested
# reference. A later `docker run --pull missing` in the job finds it;
# `--pull always` does not, so callers must not use it.
#
# The fallback applies only to <own registry>/<name>:<major>-latest where
# images/<name> exists, golem-runner excepted: its context needs a gol
# binary and the toolchain manifests staged into it first. Any other image must
# be pullable; building something else under its name would hide a wrong
# reference, and a fixed version must be the one that was published.
#
# --from-source skips the pull and always builds, under the same rules. It is for
# a job that runs this commit's gol against the image: the published one is from
# the last release, and the two may disagree on a contract such as the name of
# the charts directory.
#
# Callers must assign the output before using it (IMAGE="$(...)"), as with
# go-build-image.sh. Progress goes to stderr; stdout carries the reference only.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
readonly REPO_ROOT
readonly CONTAINERS_DIR="$REPO_ROOT/images"
readonly ENTRYPOINT_NAME="entrypoint.sh"
readonly SHARED_ENTRYPOINT="$CONTAINERS_DIR/_shared/$ENTRYPOINT_NAME"
readonly RUNNER_IMAGE_NAME="golem-runner"
# shellcheck source=.github/scripts/own-registry.sh
. "$REPO_ROOT/.github/scripts/own-registry.sh"

fail() {
  echo "ensure-build-image.sh: $*" >&2
  exit 1
}

# source_dir IMAGE prints the images/ directory that IMAGE is built from,
# and fails when IMAGE is not one this repository may build under its name.
source_dir() {
  local image="$1" name
  [[ "$image" == "$OWN_REGISTRY"* ]] &&
    [[ "${image#"$OWN_REGISTRY"}" =~ ^([a-z0-9][a-z0-9-]*):[0-9]+-latest$ ]] ||
    fail "$reason $image, and only an image under $OWN_REGISTRY with a rolling <major>-latest tag is built from source"
  name="${BASH_REMATCH[1]}"
  [ "$name" != "$RUNNER_IMAGE_NAME" ] ||
    fail "$reason $image, and $name is not built here: its context needs a gol binary and the toolchain manifests staged first"
  [ -f "$CONTAINERS_DIR/$name/Dockerfile" ] ||
    fail "$reason $image, and images/$name has no Dockerfile to build it from"
  printf '%s\n' "$CONTAINERS_DIR/$name"
}

# build_from_source IMAGE DIR builds DIR in a staged copy, because the shared
# entrypoint is copied in at build time and the source tree must stay untouched.
# Only a Dockerfile that copies an entrypoint its directory lacks gets it.
build_from_source() {
  local image="$1" dir="$2" context
  context="$(mktemp -d)"
  # shellcheck disable=SC2064 # expand now: the path is local to this function
  trap "rm -rf '$context'" EXIT
  cp -R "$dir/." "$context/"
  if [ ! -e "$context/$ENTRYPOINT_NAME" ] &&
    grep -Eq "^COPY[[:space:]]+(--[^[:space:]]+[[:space:]]+)*${ENTRYPOINT_NAME}[[:space:]]" "$dir/Dockerfile"; then
    cp "$SHARED_ENTRYPOINT" "$context/$ENTRYPOINT_NAME"
    chmod 755 "$context/$ENTRYPOINT_NAME"
  fi
  docker build --tag "$image" "$context" >&2
}

from_source=false
reason="cannot pull"
if [ "${1:-}" = "--from-source" ]; then
  from_source=true
  reason="cannot build"
  shift
fi

image="${1:-}"
if [ -z "$image" ]; then
  image="$("$REPO_ROOT/.github/scripts/go-build-image.sh")"
fi

if [ "$from_source" = false ] && docker pull "$image" >&2; then
  printf '%s\n' "$image"
  exit 0
fi

dir="$(source_dir "$image")"
if [ "$from_source" = false ]; then
  echo "::warning title=Build image built from source::$image could not be pulled; building it from ${dir#"$REPO_ROOT/"} for this job." >&2
fi
build_from_source "$image" "$dir"
printf '%s\n' "$image"
