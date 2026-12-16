#!/usr/bin/env bash
#
# build-pnpm smoke test: runs the golem end-to-end fixture the way
# `gol build pnpm` does (`--entrypoint sh -c`, host UID), installs a real
# registry dependency through the image's default entrypoint and user, then
# reinstalls it from the lockfile, and checks that a failing lint fails.
#
# Usage: containers/build-pnpm/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/build-pnpm:<MAJOR>-latest,
#   MAJOR read from version.yaml. Needs docker (or podman as docker) and
#   network access to registry.npmjs.org.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR
readonly FIXTURES="${SCRIPT_DIR}/../../../projects/golem/tests/e2e/testdata/pnpm"
readonly MOUNT="/app"
readonly HOST_USER="4321:4321"
readonly IMAGE_USER="65532:65532"
readonly DEP="is-number@7.0.0"
# The script the golem pnpm builder runs.
readonly INSTALL="pnpm install --frozen-lockfile --store-dir .pnpm-store"
readonly BUILD="pnpm run lint && pnpm run build && pnpm run test:coverage"
# What the golem pnpm builder passes on every run.
readonly GOLEM_ARGS=(-u "${HOST_USER}" -e HOME=/tmp -e XDG_CACHE_HOME=/tmp -e CI=true)

# shellcheck source-path=SCRIPTDIR source=../../_shared/tests/build-image-smoke-lib.sh
. "${SCRIPT_DIR}/../../_shared/tests/build-image-smoke-lib.sh"

# golem_run <script> runs a script on the project, logging to WORK/build.log.
golem_run() {
  run_image "${GOLEM_ARGS[@]}" --mount "type=bind,src=${WORK}/project,dst=${MOUNT}" \
    -w "${MOUNT}" --entrypoint sh "${IMAGE}" -c "$1" > "${WORK}/build.log" 2>&1
}

must_run() {
  golem_run "$2" || { cat "${WORK}/build.log"; fail "$1"; }
}

require_file() {
  [ -f "${WORK}/project/$2" ] || { cat "${WORK}/build.log"; fail "$1: no $2"; }
}

check_pnpm_version() {
  local want got
  want="$(sed -n 's/^ARG PNPM_VERSION=//p' "${SCRIPT_DIR}/../Dockerfile")"
  got="$(run_image "${IMAGE}" --version)"
  [ "${got}" = "${want}" ] || fail "version: pnpm is '${got}', expected '${want}'"
  pass "version: the default entrypoint is pnpm ${want}"
}

check_golem_build() {
  local label="gol build"
  prepare_project "${FIXTURES}/basic"
  own_mount "${HOST_USER}" "${MOUNT}"
  must_run "${label}" "${INSTALL} && ${BUILD}"
  require_file "${label}" artifacts/build.txt
  require_file "${label}" coverage/lcov.info
  pass "${label}: install, lint, build and coverage"
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" artifacts/build.txt
}

check_dependency() {
  local label="registry dependency"
  prepare_project "${FIXTURES}/basic"
  own_mount "${IMAGE_USER}" "${MOUNT}"
  run_image -v "${WORK}/project:${MOUNT}" "${IMAGE}" add "${DEP}" > "${WORK}/build.log" 2>&1 \
    || { cat "${WORK}/build.log"; fail "${label}: pnpm add ${DEP}"; }
  require_file "${label}" pnpm-lock.yaml

  # A fresh host user, as golem would run it on a clean checkout.
  remove_from_work project/node_modules project/.pnpm-store || fail "${label}: could not clean"
  own_mount "${HOST_USER}" "${MOUNT}"
  must_run "${label}" "${INSTALL} && node -e \"require('is-number')(5) || process.exit(1)\""
  pass "${label}: ${DEP} installs from the frozen lockfile and loads"
}

check_failing_lint() {
  local label="failing lint"
  prepare_project "${FIXTURES}/lint-dirty"
  own_mount "${HOST_USER}" "${MOUNT}"
  if golem_run "${INSTALL} && ${BUILD}"; then
    fail "${label}: the build succeeded"
  fi
  [ ! -e "${WORK}/project/artifacts/build.txt" ] || fail "${label}: build ran after the failure"
  pass "${label}: fails before the build"
}

main() {
  smoke_init build-pnpm "${1:-}"
  check_image_labels build-pnpm
  check_pnpm_version
  check_golem_build
  check_dependency
  check_failing_lint
  printf 'SMOKE TEST PASSED\n'
}

main "$@"
