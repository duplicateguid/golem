#!/usr/bin/env bash
#
# build-go smoke test: runs the image's build, test and test-only commands
# against the Go project of projects/golem/tests/fixtures/full-repo, both as
# container root over a root-owned mount and through the privilege-dropping path
# (mount owned by a non-root UID), including its argument quoting, a group-0
# owner and a missing build user.
#
# Usage: containers/build-go/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/build-go:<MAJOR>-latest, the name a local
#   `gol build images build-go` produces, MAJOR read from version.yaml. Needs docker (or podman as docker) and
#   network access for the first module download only.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/../../.." && pwd)"
readonly SCRIPT_DIR REPO_ROOT
readonly FIXTURE="${REPO_ROOT}/projects/golem/tests/fixtures/full-repo/projects/api"
readonly LDFLAGS_VALUE="-X main.version=9.9.9 -X main.commit=abc123"
readonly BINARY="artifacts/api"
readonly RESULTS="artifacts/test-results/TEST-results.xml"
readonly NON_ROOT_UID=4321
# The build user's GID in the image, kept when the mount's group is 0.
readonly BUILD_USER_GID=65532
readonly PWNED_FILE="pwned"

major="$(awk '$1 == "major:" { print $2 }' "${REPO_ROOT}/version.yaml")"
IMAGE="${1:-localhost/build-go:${major}-latest}"
readonly IMAGE

WORK="$(mktemp -d "${TMPDIR:-/tmp}/build-go-smoke.XXXXXX")"
readonly WORK
trap 'remove_project; rm -rf -- "${WORK}"' EXIT

fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }
pass() { printf 'PASS %s\n' "$*"; }

# Files written by root or a remapped UID may not be removable by the host
# user, so remove them from inside a container.
remove_project() {
  docker run --rm --pull never --entrypoint rm -v "${WORK}:/w" "${IMAGE}" -rf /w/project >/dev/null 2>&1
}

# The fixture holds only go.mod; add the smallest program and test so the
# commands have something to build and run.
prepare_project() {
  remove_project || fail "could not remove the previous project copy"
  cp -R -- "${FIXTURE}" "${WORK}/project"
  cat > "${WORK}/project/main.go" <<'GO'
package main

import "fmt"

var (
	version = "dev"
	commit  = "none"
)

func greeting() string { return "api " + version + " " + commit }

func main() { fmt.Println(greeting()) }
GO
  cat > "${WORK}/project/main_test.go" <<'GO'
package main

import "testing"

func TestGreeting(t *testing.T) {
	if greeting() == "" {
		t.Fatal("empty greeting")
	}
}
GO
}

run_image() {
  docker run --rm --pull never "$@"
}

# check_commands <label> [docker run options...]
check_commands() {
  local label="$1"
  shift
  local out

  run_image "$@" -v "${WORK}/project:/app" "${IMAGE}" build -ldflags "${LDFLAGS_VALUE}" -o "${BINARY}" . \
    || fail "${label}: build"
  [ -f "${WORK}/project/${BINARY}" ] || fail "${label}: build wrote no ${BINARY}"
  out="$(run_image --entrypoint "/app/${BINARY}" -v "${WORK}/project:/app" "${IMAGE}")"
  [ "${out}" = "api 9.9.9 abc123" ] || fail "${label}: -ldflags not applied, binary printed '${out}'"
  pass "${label}: build (-ldflags applied)"

  run_image "$@" -v "${WORK}/project:/app" "${IMAGE}" test -o "${BINARY}" --test-arg -count=1 . \
    || fail "${label}: test"
  [ -s "${WORK}/project/${RESULTS}" ] || fail "${label}: test wrote no ${RESULTS}"
  [ -s "${WORK}/project/artifacts/test-results/coverage.out" ] || fail "${label}: test wrote no coverage"
  pass "${label}: test"

  run_image "$@" -v "${WORK}/project:/app" "${IMAGE}" test-only -run TestGreeting ./... \
    || fail "${label}: test-only"
  pass "${label}: test-only"
}

# Owner of the files the image wrote, as seen from inside the container.
check_owner() {
  local label="$1" want="$2" got
  shift 2
  got="$(run_image "$@" --entrypoint stat -v "${WORK}/project:/app" "${IMAGE}" -c '%u' "/app/${BINARY}")"
  [ "${got}" = "${want}" ] || fail "${label}: ${BINARY} owned by ${got}, expected ${want}"
  pass "${label}: output owned by UID ${want}"
}

# own_mount <uid:gid> hands the mount over from inside, so it works on rootful
# and rootless engines alike.
own_mount() {
  run_image --entrypoint chown -v "${WORK}/project:/app" "${IMAGE}" -R "$1" /app
}

# A command substitution in a test argument must reach 'go test' as text. The
# build user owns /app here, so an evaluated argument would create the file.
check_no_injection() {
  run_image -v "${WORK}/project:/app" "${IMAGE}" test-only "-run=\$(touch /app/${PWNED_FILE})" \
    || fail "privilege drop: test-only with a command substitution argument"
  [ ! -e "${WORK}/project/${PWNED_FILE}" ] || fail "privilege drop: argument was evaluated"
  pass "privilege drop: arguments are not evaluated"
}

check_root_group_owner() {
  local got
  own_mount "${NON_ROOT_UID}:0"
  got="$(run_image -e ENTRYPOINT_BUILD_CMD=/usr/bin/id -v "${WORK}/project:/app" "${IMAGE}")"
  [[ "${got}" == "uid=${NON_ROOT_UID}("*" gid=${BUILD_USER_GID}("* && "${got}" != *"0(root)"* ]] \
    || fail "group-0 owner: build ran as '${got}'"
  pass "group-0 owner: UID ${NON_ROOT_UID} without the root group"
}

check_missing_build_user() {
  local out
  own_mount "${NON_ROOT_UID}:${NON_ROOT_UID}"
  if out="$(run_image --entrypoint bash -v "${WORK}/project:/app" "${IMAGE}" \
    -c 'sed -i "/^nonroot:/d" /etc/passwd && exec /usr/bin/entrypoint.sh build' 2>&1)"; then
    fail "missing build user: entrypoint succeeded"
  fi
  [[ "${out}" == *"user 'nonroot' is missing"* ]] || fail "missing build user: printed '${out}'"
  pass "missing build user: fails clearly"
}

main() {
  printf 'Smoke testing %s\n' "${IMAGE}"

  prepare_project
  own_mount 0:0
  check_commands "root-owned mount"
  check_owner "root-owned mount" 0

  # Hand the mount to a non-root UID (from inside, so this works rootless),
  # then run as root: the entrypoint must drop to that UID.
  prepare_project
  own_mount "${NON_ROOT_UID}:${NON_ROOT_UID}"
  check_commands "privilege drop"
  check_owner "privilege drop" "${NON_ROOT_UID}"
  check_no_injection
  check_root_group_owner
  check_missing_build_user

  printf 'SMOKE TEST PASSED\n'
}

main "$@"
