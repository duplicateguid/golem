#!/usr/bin/env bash
#
# build-maven smoke test: packages the fixture project the way
# `gol build java` does, as container root over a root-owned mount and
# through the privilege-dropping path (mount owned by a non-root UID), and
# checks the version handling, the Maven Central settings, argument quoting and
# that a failing test fails the build.
#
# Usage: containers/build-maven/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/build-maven:<MAJOR>-latest,
#   MAJOR read from version.yaml. Needs docker (or podman as docker) and
#   network access to Maven Central.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR
readonly FIXTURE="${SCRIPT_DIR}/fixture"
readonly MOUNT="/home/build"
readonly M2_MOUNT="/app/.m2"
readonly VERSION="1.2.3"
readonly NAME="svc"
readonly JAR="target/${NAME}-${VERSION}.jar"
readonly NAMED_POM="target/${NAME}-${VERSION}.pom"
readonly CENTRAL="repo.maven.apache.org"

# shellcheck source-path=SCRIPTDIR source=../../_shared/tests/build-image-smoke-lib.sh
. "${SCRIPT_DIR}/../../_shared/tests/build-image-smoke-lib.sh"

# build_project <goals> [docker run options...] runs the image with the
# arguments golem passes, logging to WORK/build.log.
build_project() {
  local goals="$1"
  shift
  run_image "$@" -v "${WORK}/project:${MOUNT}" "${IMAGE}" "${goals}" \
    --version "${VERSION}" --name "${NAME}" > "${WORK}/build.log" 2>&1
}

check_pom_restored() {
  cmp -s "${FIXTURE}/pom.xml" "${WORK}/project/pom.xml" || fail "$1: pom.xml was not restored"
  [ ! -e "${WORK}/project/pom.xml.bak" ] || fail "$1: pom.xml.bak left behind"
  [ ! -e "${WORK}/project/pom.xml.versionsBackup" ] || fail "$1: versions backup left behind"
}

# check_package <label> <goals> [docker run options...]
check_package() {
  local label="$1" goals="$2"
  shift 2
  build_project "${goals}" "$@" || { cat "${WORK}/build.log"; fail "${label}: ${goals}"; }
  [ -f "${WORK}/project/${JAR}" ] || fail "${label}: no ${JAR}"
  grep -q "<version>${VERSION}</version>" "${WORK}/project/${NAMED_POM}" \
    || fail "${label}: ${NAMED_POM} does not carry version ${VERSION}"
  check_pom_restored "${label}"
  pass "${label}: ${goals} --version ${VERSION} --name ${NAME}"
}

check_root_owned_mount() {
  local label="root-owned mount"
  prepare_project "${FIXTURE}"
  own_mount 0:0 "${MOUNT}"
  check_package "${label}" package -v "${WORK}/m2:${M2_MOUNT}"
  grep -q "${CENTRAL}" "${WORK}/build.log" || fail "${label}: nothing was downloaded from ${CENTRAL}"
  [ -d "${WORK}/m2/repository/org/junit" ] || fail "${label}: the mounted ${M2_MOUNT} cache is empty"
  [ -d "${WORK}/project/target/surefire-reports" ] || fail "${label}: tests did not run"
  pass "${label}: tests ran, dependencies from Maven Central into the mounted cache"

  run_image --entrypoint rm -v "${WORK}/project:${MOUNT}" "${IMAGE}" -rf "${MOUNT}/target"
  check_package "${label}" -DskipTests,package -v "${WORK}/m2:${M2_MOUNT}"
  [ ! -d "${WORK}/project/target/surefire-reports" ] || fail "${label}: -DskipTests ran the tests"
  pass "${label}: -DskipTests skips the tests"
}

check_failing_test() {
  local label="failing test"
  if build_project package -e SMOKE_FAIL=1 -v "${WORK}/m2:${M2_MOUNT}"; then
    fail "${label}: the build succeeded"
  fi
  grep -q "Maven command failed" "${WORK}/build.log" || { cat "${WORK}/build.log"; fail "${label}: unexpected error"; }
  check_pom_restored "${label}"
  pass "${label}: build fails and pom.xml is restored"
}

# Without a mounted cache, so the image's own /app/.m2 is used by the dropped
# user.
check_privilege_drop() {
  local label="privilege drop"
  prepare_project "${FIXTURE}"
  own_mount "${NON_ROOT_UID}:${NON_ROOT_UID}" "${MOUNT}"
  check_package "${label}" package
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${JAR}"

  # The build user owns the project, so an evaluated argument would create the file.
  run_image -v "${WORK}/project:${MOUNT}" "${IMAGE}" validate \
    "-Dsmoke=\$(touch ${MOUNT}/${PWNED_FILE})" "-Dother=a b; touch ${MOUNT}/${PWNED_FILE}" \
    > "${WORK}/build.log" 2>&1 || { cat "${WORK}/build.log"; fail "${label}: validate with shell syntax"; }
  [ ! -e "${WORK}/project/${PWNED_FILE}" ] || fail "${label}: argument was evaluated"
  pass "${label}: arguments are not evaluated"
}

main() {
  smoke_init build-maven "${1:-}"
  mkdir -p -- "${WORK}/m2"
  check_image_labels build-maven
  check_root_owned_mount
  check_failing_test
  check_privilege_drop
  printf 'SMOKE TEST PASSED\n'
}

main "$@"
