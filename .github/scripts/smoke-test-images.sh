#!/usr/bin/env bash
#
# smoke-test-images.sh — run the smoke test of every image this job built,
# before anything is published.
#
# Usage: smoke-test-images.sh
#
# Every directory of images/ with a Dockerfile, found as `gol build images`
# finds it, needs an executable tests/smoke.sh: an image without one fails the
# job, so a new image is not published untested. golem-runner is the exception.
# Its smoke test is baked into the image, and the "Verify golem-runner image"
# step of build_docker.yml runs it.
#
# Each test gets the image by ID, because the tags of a pull request's build and
# of a publishing build differ. The job's Docker daemon holds only what the job
# built; elsewhere the newest image of the name is tested.
#
# All tests are looked up before the first one runs. They run one after another,
# and the first failure stops the script.
set -euo pipefail
shopt -s globstar nullglob

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
readonly REPO_ROOT
readonly IMAGES_DIR="$REPO_ROOT/images"
readonly SMOKE_TEST="tests/smoke.sh"
readonly RUNNER_IMAGE_NAME="golem-runner"

fail() {
  echo "::error::$*" >&2
  exit 1
}

# image_names prints the name of every image under images/ that needs a test
# from here: the directory of its Dockerfile, relative to images/.
image_names() {
  local dockerfile name
  for dockerfile in "$IMAGES_DIR"/**/Dockerfile; do
    name="${dockerfile#"$IMAGES_DIR/"}"
    name="${name%/Dockerfile}"
    [ "$name" = "$RUNNER_IMAGE_NAME" ] || printf '%s\n' "$name"
  done
}

require_smoke_test() {
  [ -x "$IMAGES_DIR/$1/$SMOKE_TEST" ] ||
    fail "images/$1 has no executable $SMOKE_TEST; no image is published without one"
}

smoke_test() {
  local name="$1" ids image status=0
  ids="$(docker images --quiet "$name")"
  image="${ids%%$'\n'*}"
  [ -n "$image" ] || fail "no $name image was built; nothing to test"
  echo "::group::Smoke test of $name"
  "$IMAGES_DIR/$name/$SMOKE_TEST" "$image" || status=$?
  echo "::endgroup::"
  [ "$status" -eq 0 ] || fail "the smoke test of $name failed with exit status $status"
}

main() {
  local listing name
  local names=()
  listing="$(image_names)"
  [ -n "$listing" ] || fail "no image to test under images/"
  mapfile -t names <<<"$listing"
  for name in "${names[@]}"; do
    require_smoke_test "$name"
  done
  for name in "${names[@]}"; do
    smoke_test "$name"
  done
}

main "$@"
