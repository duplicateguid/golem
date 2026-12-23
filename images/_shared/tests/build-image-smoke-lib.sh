# shellcheck shell=bash
#
# Helpers shared by the build-maven, build-dotnet, build-python and build-pnpm
# smoke tests. Source it after 'set -euo pipefail', then call
# smoke_init <image name> [IMAGE].

# shellcheck disable=SC2034 # both are read by the sourcing tests
readonly NON_ROOT_UID=4321 PWNED_FILE="pwned"
# The helpers that manage file ownership must not depend on the image's own user.
readonly ROOT_USER="0:0"

IMAGE=""
WORK=""

fail() { printf 'FAIL %s\n' "$*" >&2; exit 1; }
pass() { printf 'PASS %s\n' "$*"; }

run_image() {
  docker run --rm --pull never "$@"
}

# Files written by root or a remapped UID may not be removable by the host
# user, so remove them from inside a container.
#
# remove_from_work <entry of WORK...>
remove_from_work() {
  run_image --user "${ROOT_USER}" --entrypoint rm -v "${WORK}:/w" "${IMAGE}" -rf "${@/#//w/}" >/dev/null 2>&1
}

# Every directory a container may write to: the project, and the Maven cache of
# the build-maven test (absent for build-dotnet).
smoke_cleanup() {
  remove_from_work project m2 || true
  rm -rf -- "${WORK}"
}

# smoke_init <image name> [IMAGE] resolves the image under test (default: the
# local tag of this repository's MAJOR version) and creates the work directory.
smoke_init() {
  local name="$1" repo_root major
  repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../.." && pwd)"
  major="$(awk '$1 == "major:" { print $2 }' "${repo_root}/version.yaml")"
  IMAGE="${2:-localhost/${name}:${major}-latest}"
  WORK="$(mktemp -d "${TMPDIR:-/tmp}/${name}-smoke.XXXXXX")"
  trap smoke_cleanup EXIT
  printf 'Smoke testing %s\n' "${IMAGE}"
}

# prepare_project <fixture dir> makes a fresh, writable copy at WORK/project.
prepare_project() {
  remove_from_work project || fail "could not remove the previous project copy"
  cp -R -- "$1" "${WORK}/project"
}

# own_mount <uid:gid> <mount point> hands the project over from inside, so it
# works on rootful and rootless engines alike.
own_mount() {
  run_image --user "${ROOT_USER}" --entrypoint chown -v "${WORK}/project:$2" "${IMAGE}" -R "$1" "$2"
}

# check_owner <label> <expected uid> <mount point> <file in the project>
check_owner() {
  local label="$1" want="$2" mount="$3" file="$4" got
  got="$(run_image --user "${ROOT_USER}" --entrypoint stat -v "${WORK}/project:${mount}" "${IMAGE}" -c '%u' "${mount}/${file}")"
  [ "${got}" = "${want}" ] || fail "${label}: ${file} owned by ${got}, expected ${want}"
  pass "${label}: ${file} owned by UID ${want}"
}

# check_image_labels <title> fails when the base image's identity leaks through.
check_image_labels() {
  local got
  got="$(docker image inspect "${IMAGE}" --format \
    '{{index .Config.Labels "org.opencontainers.image.title"}} {{index .Config.Labels "org.opencontainers.image.vendor"}}')"
  [ "${got}" = "$1 duplicateguid" ] || fail "labels: got '${got}'"
  pass "labels: title and vendor"
}
