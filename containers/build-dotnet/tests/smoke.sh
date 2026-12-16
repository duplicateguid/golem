#!/usr/bin/env bash
#
# build-dotnet smoke test: builds, tests, publishes and packs the fixture
# solution the way `gol build dotnet` does, as container root over a
# root-owned mount and through the privilege-dropping path (mount owned by a
# non-root UID), and checks the config file handling, argument quoting and that
# a failing test fails the build. The fixture targets net8.0, so it also covers
# running an older target framework on the image's newer runtime.
#
# Usage: containers/build-dotnet/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/build-dotnet:<MAJOR>-latest,
#   MAJOR read from version.yaml. Needs docker (or podman as docker) and
#   network access to nuget.org.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR
readonly FIXTURE="${SCRIPT_DIR}/fixture"
readonly MOUNT="/app"
readonly VERSION="1.2.3"
readonly COMMANDS="build,test,publish,pack"
readonly PUBLISHED="artifacts/app/App.dll"
readonly PACKAGE="artifacts/nupkg/Lib/Lib.${VERSION}.nupkg"
readonly VERSION_NOTE="artifacts/version.txt"

# shellcheck source-path=SCRIPTDIR source=../../_shared/tests/build-image-smoke-lib.sh
. "${SCRIPT_DIR}/../../_shared/tests/build-image-smoke-lib.sh"

# build_project <args...> runs the image on the project, logging to
# WORK/build.log. Docker options go in DOCKER_OPTS.
DOCKER_OPTS=()
build_project() {
  run_image "${DOCKER_OPTS[@]}" -v "${WORK}/project:${MOUNT}" "${IMAGE}" "$@" > "${WORK}/build.log" 2>&1
}

check_all_commands() {
  local label="$1" file
  build_project --commands "${COMMANDS}" --version "${VERSION}" \
    || { cat "${WORK}/build.log"; fail "${label}: ${COMMANDS}"; }
  for file in "${PUBLISHED}" "${PACKAGE}" "${VERSION_NOTE}"; do
    [ -f "${WORK}/project/${file}" ] || fail "${label}: no ${file}"
  done
  # Both configured categories ran, so the filter reached 'dotnet test' whole.
  grep -q 'passed="2"' "${WORK}"/project/artifacts/tests/*.trx || fail "${label}: expected 2 passed tests"
  [ -n "$(find "${WORK}/project/artifacts/tests" -name coverage.opencover.xml)" ] \
    || fail "${label}: no opencover coverage"
  [ "$(cat "${WORK}/project/${VERSION_NOTE}")" = "${VERSION}" ] || fail "${label}: extraCommands version"
  pass "${label}: ${COMMANDS}, 2 test categories, extraArgs and extraCommands"
}

check_root_owned_mount() {
  local label="root-owned mount"
  prepare_project "${FIXTURE}"
  own_mount 0:0 "${MOUNT}"
  check_all_commands "${label}"
  check_owner "${label}" 0 "${MOUNT}" "${PUBLISHED}"
}

check_failing_test() {
  local label="failing test"
  prepare_project "${FIXTURE}"
  DOCKER_OPTS=(-e SMOKE_FAIL=1)
  if build_project --commands "${COMMANDS}" --version "${VERSION}"; then
    fail "${label}: the build succeeded"
  fi
  DOCKER_OPTS=()
  grep -q 'Failed!' "${WORK}/build.log" || { cat "${WORK}/build.log"; fail "${label}: unexpected error"; }
  [ ! -e "${WORK}/project/${PUBLISHED}" ] || fail "${label}: publish ran after the failure"
  pass "${label}: build fails before publish"
}

check_privilege_drop() {
  local label="privilege drop"
  prepare_project "${FIXTURE}"
  own_mount "${NON_ROOT_UID}:${NON_ROOT_UID}" "${MOUNT}"
  check_all_commands "${label}"
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${PUBLISHED}"

  # The build user owns the project, so an evaluated argument would create the
  # file. MSBuild itself rejects these values, so the exit status is not checked.
  build_project --commands build --version "1.0.0;touch ${MOUNT}/${PWNED_FILE}" \
    "-p:Smoke=\$(touch ${MOUNT}/${PWNED_FILE})" || true
  grep -q '^commands: build' "${WORK}/build.log" || fail "${label}: the wrapper did not run"
  [ ! -e "${WORK}/project/${PWNED_FILE}" ] || fail "${label}: argument was evaluated"
  pass "${label}: arguments are not evaluated"
}

main() {
  smoke_init build-dotnet "${1:-}"
  check_image_labels build-dotnet
  check_root_owned_mount
  check_failing_test
  check_privilege_drop
  printf 'SMOKE TEST PASSED\n'
}

main "$@"
