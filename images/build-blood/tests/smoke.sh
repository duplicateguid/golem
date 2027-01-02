#!/usr/bin/env bash
#
# build-blood smoke test: builds copies of the fixtures the way `gol build
# blood` runs the image (host UID, HOME=/tmp, Blood's cache under /tmp, and,
# outside CI, the install, check and package folders as bind mounts), with each
# way build.sh chooses the compiler, then covers the standalone paths: the
# privilege-dropping path, argument quoting and failing builds. The mounted
# folders are scratch copies; no Blood install or cache of the host is touched.
#
# An outdated image is imitated by mounting an older Blood over the image's.
#
# The cases that gate publishing run on the Dockerfile's BLOOD_RELEASE, which a
# wrapper of curl names as the newest release. The ones on GitHub's real newest
# release run last and only warn.
#
# Usage: images/build-blood/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/build-blood:<MAJOR>-latest, MAJOR read from
#   version.yaml. Needs docker (or podman as docker), python3, curl and network
#   access to github.com.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR
readonly FIXTURES="${SCRIPT_DIR}/fixture"
readonly MOUNT="/app"
readonly INSTALL_MOUNT="/tmp/.blood"
readonly HOST_MOUNT="/opt/blood-host"
readonly BAKED_MOUNT="/opt/blood"
readonly CHECK_MOUNT="/tmp/blood-check"
readonly PKGS_MOUNT="/tmp/blood-pkgs"
readonly NAME="demo"
readonly BINARY="artifacts/${NAME}"
readonly REPORT="artifacts/test-results/TEST-results.xml"
readonly ALL_STEPS="check,test,lint,build"
# Older than the oldest toolchain pin a current Blood accepts.
readonly OLDER="0.0.27"
readonly REFUSED_PIN="older than the minimum allowed checkout pin"
readonly INSTALLING="Downloading blood"
readonly HOST_USER="4321:4321"
readonly HELLO="hello from app"
# The release the Dockerfile puts in the image.
BAKED="$(sed -n 's/^ARG BLOOD_RELEASE=//p' "${SCRIPT_DIR}/../Dockerfile")"
readonly BAKED
# What the golem blood builder sets on every run.
readonly GOLEM_ENV=(-e HOME=/tmp -e BLOOD_CACHE_DIR=/tmp/blood-cache -e BLOOD_TOOLCHAIN_AUTO=1)

# shellcheck source-path=SCRIPTDIR source=../../_shared/tests/build-image-smoke-lib.sh
. "${SCRIPT_DIR}/../../_shared/tests/build-image-smoke-lib.sh"

# Docker options of the next build: mounts, network and environment.
DOCKER_OPTS=()
# The mount that makes the Dockerfile's release the newest one.
PINNED=()

# This test also writes the install, check and package folders, and overrides the
# library's cleanup to remove them.
smoke_cleanup() {
  remove_from_work project install check pkgs host old || true
  rm -rf -- "${WORK}"
}

# in_image <bash command> runs a shell in the image as root on the work
# directory, for set-up the host user may not be able to do.
in_image() {
  run_image --user "${ROOT_USER}" --entrypoint bash -v "${WORK}:/w" "${IMAGE}" -ec "$1"
}

mount_of() { printf 'type=bind,src=%s,dst=%s' "${WORK}/$1" "$2"; }

# A release made after this commit must not change what the test runs on. The
# wrapper rewrites the one address that names the newest release and keeps the
# real network, so an offline build still fails its lookup.
pin_newest_release() {
  cat > "${WORK}/curl-pinned" <<EOF
#!/bin/sh
for arg; do
  shift
  case "\$arg" in
    https://github.com/*/releases/latest) arg="\${arg%/latest}/tag/v${BAKED}" ;;
  esac
  set -- "\$@" "\$arg"
done
exec /usr/bin/curl "\$@"
EOF
  chmod 755 "${WORK}/curl-pinned"
  PINNED=(--mount "$(mount_of curl-pinned /usr/local/bin/curl),readonly")
}

# local_opts sets the mounts of a build outside CI: the install, check and
# package folders.
local_opts() {
  DOCKER_OPTS=(-u "${HOST_USER}" "${GOLEM_ENV[@]}" ${PINNED[@]+"${PINNED[@]}"}
    --mount "$(mount_of install "${INSTALL_MOUNT}")"
    --mount "$(mount_of check "${CHECK_MOUNT}")"
    --mount "$(mount_of pkgs "${PKGS_MOUNT}")" -e "BLOOD_PKG_CACHE=${PKGS_MOUNT}")
}

# ci_opts sets a build with nothing mounted, as in CI.
ci_opts() { DOCKER_OPTS=(-u "${HOST_USER}" "${GOLEM_ENV[@]}"); }

# host_opts <folder> sets a build with that folder of WORK as the host install.
host_opts() {
  DOCKER_OPTS=(-u "${HOST_USER}" "${GOLEM_ENV[@]}"
    --mount "$(mount_of "$1" "${HOST_MOUNT}"),readonly"
    --mount "$(mount_of check "${CHECK_MOUNT}")")
}

# outdate_image makes the image's Blood the older one.
outdate_image() { DOCKER_OPTS+=(--mount "$(mount_of old "${BAKED_MOUNT}"),readonly"); }

# pin_project <version> pins the project's toolchain.
pin_project() {
  in_image "sed -i 's/^    entry: .*/&\n    toolchain: \"$1\"/' /w/project/package.blood"
}

new_dir() {
  remove_from_work "$1" || fail "could not remove $1"
  mkdir -p "${WORK}/$1"
  in_image "chown -R ${HOST_USER} /w/$1"
}

# prepare <fixture name> makes a fresh project owned by the build user.
prepare() {
  prepare_project "${FIXTURES}/$1"
  own_mount "${HOST_USER}" "${MOUNT}"
}

build_project() {
  run_image ${DOCKER_OPTS[@]+"${DOCKER_OPTS[@]}"} \
    --mount "$(mount_of project "${MOUNT}")" "${IMAGE}" "$@" > "${WORK}/build.log" 2>&1
}

dump_log() { cat "${WORK}/build.log"; }

# must_build <label> <steps> <extra args...>
must_build() {
  local label="$1" steps="$2"
  shift 2
  build_project --commands "${steps}" --name "${NAME}" "$@" || { dump_log; fail "${label}: ${steps}"; }
  logged_no_cache_warning "${label}"
}

# must_fail <label> <expected log text> <args...>
must_fail() {
  local label="$1" want="$2"
  shift 2
  if build_project --name "${NAME}" "$@"; then
    dump_log
    fail "${label}: the build succeeded"
  fi
  logged "${label}" "${want}"
  pass "${label}: fails with '${want}'"
}

logged() { grep -qF -- "$2" "${WORK}/build.log" || { dump_log; fail "$1: no '$2' in the log"; }; }

not_logged() {
  ! grep -qF -- "$2" "${WORK}/build.log" || { dump_log; fail "$1: '$2' in the log"; }
}

# Wolfi's Clang config would turn Blood's cache off, with a warning.
logged_no_cache_warning() { not_logged "$1" "caching disabled"; }

require_file() { [ -f "${WORK}/project/$2" ] || { dump_log; fail "$1: no $2"; }; }

# check_report <label> <tests> <failures> parses the JUnit file.
check_report() {
  require_file "$1" "${REPORT}"
  python3 -I -c '
import sys, xml.etree.ElementTree as ET
suite = ET.parse(sys.argv[1]).getroot().find("testsuite")
got = (suite.get("tests"), suite.get("failures"))
sys.exit(0 if got == tuple(sys.argv[2:4]) and len(suite) == int(sys.argv[2]) else f"report: {got}")
' "${WORK}/project/${REPORT}" "$2" "$3" || fail "$1: invalid report"
  pass "$1: JUnit report with $2 tests, $3 failed"
}

run_binary() {
  run_image --entrypoint "${MOUNT}/${BINARY}" -v "${WORK}/project:${MOUNT}" "${IMAGE}"
}

default_version() { in_image 'readlink /w/install/default'; }

installed_release() {
  local dir
  dir="$(default_version)"
  printf '%s\n' "${dir##*/v}"
}

check_time() { in_image "stat -c '%Y' /w/check/last-check"; }

# shellcheck disable=SC2016 # expanded in the container
age_check() { in_image 'touch -d "@$(($(date +%s) - 172800))" /w/check/last-check'; }

# ── the compiler ─────────────────────────────────────────────────────────────

latest_release() {
  local url
  url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/anomalyco/blood/releases/latest)"
  printf '%s\n' "${url##*/v}"
}

# With nothing mounted and no network, as in CI.
check_executable() {
  local label="image's Blood, offline"
  prepare app
  ci_opts
  DOCKER_OPTS+=(--network none)
  must_build "${label}" "${ALL_STEPS}"
  logged "${label}" "Using blood ${BAKED}"
  not_logged "${label}" "${INSTALLING}"
  [ "$(run_binary)" = "${HELLO}" ] || fail "${label}: the binary printed something else"
  pass "${label}: ${ALL_STEPS} with Blood ${BAKED}, ${BINARY} runs"
  check_report "${label}" 1 0
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${BINARY}"
}

# Outside CI with an empty install folder, which stays empty.
check_empty_install() {
  local label="empty install folder, offline"
  prepare app
  new_dir install && new_dir check && new_dir pkgs
  local_opts
  DOCKER_OPTS+=(--network none)
  must_build "${label}" check
  logged "${label}" "Using blood ${BAKED}"
  # shellcheck disable=SC2016 # expanded in the container
  in_image 'test -z "$(find /w/install /w/check -mindepth 1)"' || fail "${label}: something was written"
  pass "${label}: builds with the image's Blood and writes nothing"
}

check_image_pins() {
  local label="project pinned to the image's Blood"
  prepare app
  pin_project "${BAKED}"
  ci_opts
  DOCKER_OPTS+=(--network none)
  must_build "${label}" check
  logged "${label}" "Using blood ${BAKED}"
  pass "${label}: builds with no network"

  label="project pinned to ${OLDER}"
  prepare app
  pin_project "${OLDER}"
  must_fail "${label}" "${REFUSED_PIN}" --commands check

  DOCKER_OPTS+=(-e "BLOOD_VERSION=${BAKED}")
  must_build "${label}, BLOOD_VERSION" check
  logged "${label}, BLOOD_VERSION" "Using blood ${BAKED}"
  not_logged "${label}, BLOOD_VERSION" "${INSTALLING}"
  pass "${label}, BLOOD_VERSION=${BAKED}: overrides the pin with no network"
}

# BLOOD_UPDATE=1 with no install, as older gol versions send from CI. A stub curl
# names the image's release as the newest, whatever GitHub holds today.
check_update_current() {
  local label="BLOOD_UPDATE, image current"
  printf '#!/bin/sh\nprintf %%s https://github.com/anomalyco/blood/releases/tag/v%s\n' "${BAKED}" \
    > "${WORK}/curl"
  chmod 755 "${WORK}/curl"
  prepare app
  ci_opts
  DOCKER_OPTS+=(-e BLOOD_UPDATE=1 --network none
    --mount "$(mount_of curl /usr/local/bin/curl),readonly")
  must_build "${label}" check
  logged "${label}" "No Blood release is newer than the image's ${BAKED}"
  logged "${label}" "Using blood ${BAKED}"
  not_logged "${label}" "${INSTALLING}"
  pass "${label}: uses it and downloads nothing"
}

# BLOOD_VERSION installs a version the image does not hold. Its copy also serves
# as the older Blood of the outdated image.
check_other_version() {
  local label="BLOOD_VERSION=${OLDER}"
  prepare app
  local_opts
  DOCKER_OPTS+=(-e "BLOOD_VERSION=${OLDER}")
  must_build "${label}" check,test,build
  logged "${label}" "Using blood ${OLDER}"
  in_image 'test ! -e /w/install/default && test ! -e /w/check/last-check' ||
    fail "${label}: the default or the check time changed"
  pass "${label}: installs and uses it, no default and no check"
  new_dir old
  in_image "cp -a /w/install/toolchains/v${OLDER}/. /w/old/"
}

# build_outdated <label> builds outside CI with BLOOD_UPDATE=1 on an image older
# than the newest release, which installs that release.
build_outdated() {
  prepare app
  local_opts
  outdate_image
  DOCKER_OPTS+=(-e BLOOD_UPDATE=1)
  must_build "$1" "${ALL_STEPS}"
  logged "$1" "Using blood $(installed_release)"
  [ -n "$(check_time)" ] || fail "$1: the check was not recorded"
}

# The later cases run on the install this one makes.
check_update_outdated() {
  local label="BLOOD_UPDATE, image outdated"
  build_outdated "${label}"
  [ "$(installed_release)" = "${BAKED}" ] ||
    fail "${label}: installed $(installed_release), not ${BAKED}"
  pass "${label}: installs and uses the newest Blood (${BAKED})"
}

# The image's Blood must still see a project's pin.
check_newer_pin() {
  local label="pin newer than the image's Blood"
  prepare app
  pin_project "${BAKED}"
  ci_opts
  outdate_image
  must_build "${label}" check
  logged "${label}" "Using blood ${BAKED}"
  logged "${label}" "downloading toolchain ${BAKED}"
  pass "${label}: downloads and uses it"
}

set_default() { in_image "ln -sfn toolchains/v$1 /w/install/default"; }

check_reuse_and_update() {
  local label="reused copy" before
  prepare app
  local_opts
  DOCKER_OPTS+=(--network none)
  before="$(check_time)"
  must_build "${label}" "${ALL_STEPS}"
  logged "${label}" "Last checked for a newer Blood release:"
  not_logged "${label}" "${INSTALLING}"
  [ "$(check_time)" = "${before}" ] || fail "${label}: the check time changed"
  pass "${label}: builds with no network"

  set_default "${OLDER}"
  must_build "older default" check
  logged "older default" "Using blood ${OLDER}"
  set_default "${BAKED}"
  pass "older default: wins over the image's Blood"

  age_check
  before="$(check_time)"
  must_build "stale check, offline" check
  logged "stale check, offline" "using the installed version"
  [ "$(check_time)" = "${before}" ] || fail "stale check, offline: a failed check counted"
  pass "stale check, offline: warns and builds"

  local_opts
  must_build "stale check, online" check
  [ "$(check_time)" -gt "${before}" ] || fail "stale check, online: not recorded"
  logged "stale check, online" "is already installed"
  pass "stale check, online: checks, downloads nothing"

  local_opts
  DOCKER_OPTS+=(-e BLOOD_UPDATE=1)
  must_build "BLOOD_UPDATE" check
  logged "BLOOD_UPDATE" "is already installed"
  pass "BLOOD_UPDATE: runs the installer although no check is due"
  DOCKER_OPTS+=(--network none)
  must_fail "BLOOD_UPDATE, offline" "needs network access" --commands check
}

# BLOOD_VERSION beside an install of its own leaves that one as it is.
check_version_beside_default() {
  local label="BLOOD_VERSION beside a default" before
  prepare app
  local_opts
  DOCKER_OPTS+=(-e "BLOOD_VERSION=${OLDER}" --network none)
  age_check
  before="$(check_time)"
  must_build "${label}" check
  logged "${label}" "Using blood ${OLDER}"
  [ "$(default_version)" = "toolchains/v${BAKED}" ] || fail "${label}: the default changed"
  [ "$(check_time)" = "${before}" ] || fail "${label}: the check time changed"
  pass "${label}: default and check time unchanged"
}

check_many_versions() {
  local label="many versions" version
  for version in 1 2 3 4 5; do
    in_image "mkdir -p /w/install/toolchains/v0.0.${version}"
  done
  prepare app
  local_opts
  must_build "${label}" check
  logged "${label}" "Blood versions are installed"
  in_image 'test -d /w/install/toolchains/v0.0.1' || fail "${label}: a version was deleted"
  in_image 'rm -rf /w/install/toolchains/v0.0.[1-5]'
  pass "${label}: a note, and nothing deleted"
}

# A copy of one toolchain, mounted read-only, as a hand-made install is.
check_host_install() {
  local label="read-only host install" before
  new_dir host
  in_image "cp -a /w/install/toolchains/v${BAKED}/. /w/host/ && rm /w/host/.source-repo"
  prepare app
  host_opts host
  in_image 'rm -f /w/check/last-check'
  must_build "${label}" "${ALL_STEPS}"
  logged "${label}" "Using blood ${BAKED}"
  not_logged "${label}" "${INSTALLING}"
  [ -n "$(check_time)" ] || fail "${label}: the daily check was not recorded"
  pass "${label}: ${ALL_STEPS} with its compiler"

  before="$(check_time)"
  DOCKER_OPTS+=(--network none)
  age_check
  must_build "${label}, offline" check
  logged "${label}, offline" "could not check for a newer Blood release"
  pass "${label}, offline: warns and builds"
  DOCKER_OPTS+=(-e BLOOD_UPDATE=1)
  must_fail "${label}, update" "managed outside golem" --commands check
}

# An older host install still wins over the image's Blood, and Blood downloads a
# newer pin into the container.
check_older_host_install() {
  local label="older host install"
  prepare app
  host_opts old
  DOCKER_OPTS+=(--network none)
  must_build "${label}" check
  logged "${label}" "Using blood ${OLDER}"
  pass "${label}: wins over the image's Blood"

  prepare app
  pin_project "${BAKED}"
  host_opts old
  must_build "${label}, pinned project" check
  logged "${label}, pinned project" "Using blood ${BAKED}"
  pass "${label}, pinned project: downloads the pin into the container"
}

# An install under HOME refuses an old pin too.
check_old_pin_with_default() {
  prepare app
  pin_project "${OLDER}"
  local_opts
  must_fail "project pinned to ${OLDER}, own install" "${REFUSED_PIN}" --commands check
}

# ── packages ─────────────────────────────────────────────────────────────────

# blood_tool <version> <args...> runs one blood command in the project as the
# build user, to make lock files.
blood_tool() {
  local version="$1"
  shift
  run_image ${DOCKER_OPTS[@]+"${DOCKER_OPTS[@]}"} -e "BLOOD_TOOLCHAIN=${version}" \
    --mount "$(mount_of project "${MOUNT}")" -w "${MOUNT}" \
    --entrypoint "${INSTALL_MOUNT}/toolchains/v${version}/blood" "${IMAGE}" "$@" \
    > "${WORK}/build.log" 2>&1 || { dump_log; fail "blood ${version} $*"; }
}

check_packages() {
  local label="packages, offline"
  prepare csv
  new_dir pkgs
  local_opts
  blood_tool "${BAKED}" pkg lock
  blood_tool "${BAKED}" pkg fetch
  DOCKER_OPTS+=(--network none)
  must_build "${label}" check,test
  logged "${label}" "Fetching packages"
  check_report "${label}" 1 0
  pass "${label}: built from the mounted package folder"
}

check_old_lock() {
  local label="lock from ${OLDER}"
  prepare csv
  local_opts
  blood_tool "${OLDER}" pkg lock
  cp "${WORK}/project/package.lock" "${WORK}/lock.expected"
  grep -qF "refs/tags/v${OLDER}" "${WORK}/lock.expected" || fail "${label}: unexpected lock"
  must_build "${label}" check,test
  logged "${label}" "running 'blood pkg update'"
  cmp -s "${WORK}/project/package.lock" "${WORK}/lock.expected" || fail "${label}: the lock changed"
  pass "${label}: builds, and the lock is put back"

  in_image "printf '\nbroken(\n' >> /w/project/rows_tests.blood"
  must_fail "${label}, failing step" "blood check failed" --commands check
  cmp -s "${WORK}/project/package.lock" "${WORK}/lock.expected" || fail "${label}: the lock changed"
  pass "${label}, failing step: the lock is put back"
}

# ── projects and failures ────────────────────────────────────────────────────

check_library() {
  prepare lib
  local_opts
  must_build "library" check,test,lint
  check_report "library" 1 0
  [ ! -e "${WORK}/project/${BINARY}" ] || fail "library: a binary was built"
  pass "library: check, test, lint"
}

check_failures() {
  local_opts
  prepare app
  in_image "sed -i 's/== \"hello from app\\\\n\"/== \"nope\"/' /w/project/main.blood"
  must_fail "failing test" "blood test failed" --commands test,lint
  logged "failing test" "rerun: blood test"
  not_logged "failing test" "Running blood lint"
  check_report "failing test" 1 1

  prepare app
  in_image "sed -i '/^test /,\$d' /w/project/main.blood"
  must_build "no tests" test,lint
  logged "no tests" "no tests were found"
  check_report "no tests" 0 0

  prepare app
  in_image "printf '\ntest \"bad type\" {\n    let s: str = 1 == 1\n    assert true\n}\n' >> /w/project/main.blood"
  must_fail "test that does not compile" "REFUSED app.bad type" --commands test
  check_report "test that does not compile" 2 0

  prepare app
  in_image "printf '\npub fn broken( {\n' >> /w/project/main.blood"
  must_fail "syntax error" "syntax_error" --commands test

  prepare app
  in_image "printf '\npriv fn unused() -> u64 {\n    let x: u64 = 1\n    1\n}\n' >> /w/project/main.blood"
  must_fail "lint finding" "unused_local" --commands lint

  prepare workspace
  must_fail "workspace, failing member" "util.wrong" --commands check,test
  check_report "workspace" 2 1
}

# The entrypoint runs as root when no --user is given, and drops to the owner of
# the project; any UID golem passes must work, with no passwd entry.
check_users() {
  local label="privilege drop"
  prepare app
  DOCKER_OPTS=("${GOLEM_ENV[@]}")
  must_build "${label}" "${ALL_STEPS}"
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${BINARY}"

  # The build user owns the project, so an evaluated argument would create the file.
  must_fail "${label}: test argument" "blood test failed" --commands test \
    --test-arg "\$(touch ${MOUNT}/${PWNED_FILE})"
  [ ! -e "${WORK}/project/${PWNED_FILE}" ] || fail "${label}: argument was evaluated"
  pass "${label}: arguments are not evaluated"

  prepare_project "${FIXTURES}/app"
  own_mount 12345:23456 "${MOUNT}"
  DOCKER_OPTS=(-u 12345:23456 "${GOLEM_ENV[@]}")
  must_build "arbitrary UID" "${ALL_STEPS}"
  check_owner "arbitrary UID" 12345 "${MOUNT}" "${BINARY}"
}

# Older gol versions send BLOOD_UPDATE=1 from CI, which needs GitHub.
check_ci_update() {
  local label="BLOOD_UPDATE in CI, offline"
  prepare app
  ci_opts
  DOCKER_OPTS+=(-e BLOOD_UPDATE=1 --network none)
  must_fail "${label}" "needs network access to GitHub" --commands check
}

# ── GitHub's newest release ──────────────────────────────────────────────────

check_on_newest_release() {
  local label="newest release, image outdated" before installed
  PINNED=()
  new_dir install && new_dir check
  before="$(latest_release)"
  build_outdated "${label}"
  installed="$(installed_release)"
  # A release may appear while the build runs.
  [ "${installed}" = "${before}" ] || [ "${installed}" = "$(latest_release)" ] ||
    fail "${label}: installed ${installed}, not the latest release"
  pass "${label}: installs and uses it (${installed})"

  label="newest release, CI"
  prepare app
  ci_opts
  DOCKER_OPTS+=(-e BLOOD_UPDATE=1)
  must_build "${label}" check
  logged "${label}" "Using blood $(latest_release)"
  pass "${label}: BLOOD_UPDATE=1 builds with it"
}

# A new release is not this commit's doing: one that behaves differently, or has
# no archive yet, must not block every publish, so these cases only warn.
warn_on_newest_release() {
  (check_on_newest_release) ||
    printf '::warning title=Newest Blood release::The image builds failed with it; see the smoke test log.\n'
}

main() {
  smoke_init build-blood "${1:-}"
  check_image_labels build-blood
  pin_newest_release
  check_executable
  check_empty_install
  check_image_pins
  check_update_current
  check_other_version
  check_update_outdated
  check_newer_pin
  check_reuse_and_update
  check_version_beside_default
  check_many_versions
  check_host_install
  check_older_host_install
  check_old_pin_with_default
  check_packages
  check_old_lock
  check_library
  check_failures
  check_users
  check_ci_update
  warn_on_newest_release
  printf 'SMOKE TEST PASSED\n'
}

main "$@"
