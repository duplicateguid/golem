#!/usr/bin/env bash
#
# build-python smoke test: builds copies of the golem end-to-end fixtures the
# way `gol build python` does (host UID, caches under /tmp), then covers the
# standalone paths: a root-owned mount, the privilege-dropping path, argument
# quoting and failing builds. The uv, poetry and requirements projects each get
# a locked dependency at an older version than the image's own tools carry, so
# the test also proves the project's version wins.
#
# Usage: containers/build-python/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/build-python:<MAJOR>-latest,
#   MAJOR read from version.yaml. Needs docker (or podman as docker) and
#   network access to pypi.org.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR
readonly FIXTURES="${SCRIPT_DIR}/../../../projects/golem/tests/e2e/testdata/python"
readonly MOUNT="/app"
readonly VERSION="1.2.3"
readonly NAME="demo"
readonly ALL_STEPS="test,lint,wheel"
readonly DEP="packaging==24.0"
readonly WHEEL="artifacts/${NAME}-${VERSION}-py3-none-any.whl"
readonly BINARY="artifacts/${NAME}"
readonly HOST_USER="4321:4321"
# What the golem python builder sets on every run.
readonly GOLEM_ENV=(-e HOME=/tmp -e UV_CACHE_DIR=/tmp/uvcache -e PIP_CACHE_DIR=/tmp/pipcache
  -e POETRY_CACHE_DIR=/tmp/pypoetrycache -e RUFF_CACHE_DIR=/tmp/ruff_cache)

# shellcheck source-path=SCRIPTDIR source=../../_shared/tests/build-image-smoke-lib.sh
. "${SCRIPT_DIR}/../../_shared/tests/build-image-smoke-lib.sh"

# build_project <args...> runs the image on the project, logging to
# WORK/build.log. Docker options go in DOCKER_OPTS.
DOCKER_OPTS=()
build_project() {
  run_image ${DOCKER_OPTS[@]+"${DOCKER_OPTS[@]}"} \
    --mount "type=bind,src=${WORK}/project,dst=${MOUNT}" "${IMAGE}" "$@" > "${WORK}/build.log" 2>&1
}

# must_build <label> <steps> <extra args...>
must_build() {
  local label="$1" steps="$2"
  shift 2
  build_project --commands "${steps}" --version "${VERSION}" --name "${NAME}" --build-system auto "$@" \
    || { cat "${WORK}/build.log"; fail "${label}: ${steps}"; }
}

# must_fail <label> <expected log text> <args...>
must_fail() {
  local label="$1" want="$2"
  shift 2
  if build_project --name "${NAME}" "$@"; then
    fail "${label}: the build succeeded"
  fi
  grep -qF -- "${want}" "${WORK}/build.log" || { cat "${WORK}/build.log"; fail "${label}: no '${want}'"; }
  pass "${label}: fails with '${want}'"
}

require_file() {
  [ -f "${WORK}/project/$2" ] || { cat "${WORK}/build.log"; fail "$1: no $2"; }
}

# add_dependency_test asserts, inside the built project, that the locked version
# of DEP is the one imported, not the newer one the image's tools use.
add_dependency_test() {
  mkdir -p "${WORK}/project/tests"
  printf 'import packaging\n\n\ndef test_locked_version() -> None:\n    assert packaging.__version__ == "%s"\n' \
    "${DEP#*==}" > "${WORK}/project/tests/test_dep.py"
}

# as_host <command...> runs a tool in the image as the host user.
as_host() {
  run_image -u "${HOST_USER}" -e HOME=/tmp -w "${MOUNT}" --entrypoint "$1" \
    -v "${WORK}/project:${MOUNT}" "${IMAGE}" "${@:2}" > "${WORK}/build.log" 2>&1 \
    || { cat "${WORK}/build.log"; fail "$*"; }
}

# check_locked_project <uv|poetry> <lock command...>
check_locked_project() {
  local system="$1" label="$1 as host user"
  shift
  prepare_project "${FIXTURES}/${system}"
  add_dependency_test
  own_mount "${HOST_USER}" "${MOUNT}"
  as_host "$@"
  cp "${WORK}/project/pyproject.toml" "${WORK}/pyproject.expected"

  DOCKER_OPTS=(-u "${HOST_USER}" "${GOLEM_ENV[@]}")
  must_build "${label}" "${ALL_STEPS}"
  grep -q "Resolved build system: ${system}" "${WORK}/build.log" || fail "${label}: wrong build system"
  require_file "${label}" artifacts/test-results/junit.xml
  require_file "${label}" artifacts/test-results/coverage.xml
  require_file "${label}" "${WHEEL}"
  cmp -s "${WORK}/project/pyproject.toml" "${WORK}/pyproject.expected" \
    || fail "${label}: pyproject.toml was not restored"
  [ ! -e "${WORK}/project/pyproject.toml.version-backup" ] || fail "${label}: backup left behind"
  pass "${label}: ${ALL_STEPS} with ${DEP}, wheel ${VERSION}"
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${WHEEL}"
}

check_onefile() {
  local label="onefile" got
  prepare_project "${FIXTURES}/uv"
  own_mount "${HOST_USER}" "${MOUNT}"
  DOCKER_OPTS=(-u "${HOST_USER}" "${GOLEM_ENV[@]}")
  must_build "${label}" onefile
  require_file "${label}" "${BINARY}"
  got="$(run_image --entrypoint "${MOUNT}/${BINARY}" -v "${WORK}/project:${MOUNT}" "${IMAGE}")"
  [ "${got}" = "Hello, world!" ] || fail "${label}: the binary printed '${got}'"
  pass "${label}: ${BINARY} runs"
}

check_requirements_root_mount() {
  local label="requirements, root-owned mount"
  prepare_project "${FIXTURES}/requirements"
  printf '%s\n' "${DEP}" >> "${WORK}/project/requirements.txt"
  add_dependency_test
  own_mount 0:0 "${MOUNT}"
  DOCKER_OPTS=()
  must_build "${label}" test,lint --linter pylint
  require_file "${label}" artifacts/test-results/junit.xml
  grep -q 'Running black --check' "${WORK}/build.log" || fail "${label}: black did not run"
  pass "${label}: test and pylint/black with ${DEP}"
  must_fail "${label}: wheel" "supports validation only" --commands wheel
}

check_privilege_drop() {
  local label="privilege drop"
  prepare_project "${FIXTURES}/uv"
  own_mount "${HOST_USER}" "${MOUNT}"
  DOCKER_OPTS=()
  must_build "${label}" wheel
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${WHEEL}"

  # The build user owns the project, so an evaluated argument would create the file.
  must_fail "${label}: test argument" "pytest failed" --commands test \
    --test-arg "\$(touch ${MOUNT}/${PWNED_FILE})"
  build_project --commands wheel --name "${NAME}" --version "1.0.0;touch ${MOUNT}/${PWNED_FILE}" || true
  [ ! -e "${WORK}/project/${PWNED_FILE}" ] || fail "${label}: argument was evaluated"
  pass "${label}: arguments are not evaluated"
}

# A project that excludes the image's Python must fail at install, not later
# with the tools missing from a downloaded interpreter's venv.
check_unsupported_python() {
  prepare_project "${FIXTURES}/uv"
  sed -i 's/^requires-python = .*/requires-python = ">=3.10,<3.14"/' "${WORK}/project/pyproject.toml"
  sed -i 's/^requires-python = .*/requires-python = ">=3.10, <3.14"/' "${WORK}/project/uv.lock"
  DOCKER_OPTS=()
  must_fail "unsupported Python" "must allow the image's Python" --commands test
}

check_failures() {
  prepare_project "${FIXTURES}/lint-dirty"
  DOCKER_OPTS=()
  must_fail "lint-dirty" F401 --commands lint
  printf 'def test_broken() -> None:\n    assert False\n' > "${WORK}/project/tests/test_broken.py"
  must_fail "failing test" "pytest failed" --commands test,lint
  prepare_project "${FIXTURES}/lockless"
  must_fail "lockless" "Found pyproject.toml but no lockfile" --commands test
}

main() {
  smoke_init build-python "${1:-}"
  check_image_labels build-python
  check_locked_project uv uv add --no-sync "${DEP}"
  check_locked_project poetry poetry add --lock "${DEP}"
  check_onefile
  check_requirements_root_mount
  check_privilege_drop
  check_failures
  check_unsupported_python
  printf 'SMOKE TEST PASSED\n'
}

main "$@"
