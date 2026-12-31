#!/bin/bash
#
# build-blood wrapper: picks the Blood compiler to use (the mounted host
# install, or one it installs under $HOME) and runs the requested steps on the
# project. Arguments are only ever passed to blood as argv elements; none is
# evaluated by a shell. Steps run in a fixed order (check, test, lint, build),
# after 'blood pkg fetch' when the project has a package.lock.
# See usage() and images/build-blood/README.md.
set -euo pipefail

readonly DEFAULT_WORKDIR="/app"
# The paths golem mounts or reads. Overridable so the argument tests can run on
# a host.
readonly ARTIFACTS_DIR="${BUILD_ARTIFACTS_DIR:-/app/artifacts}"
readonly TEST_RESULTS_DIR="${ARTIFACTS_DIR}/test-results"
readonly JUNIT_REPORT="${TEST_RESULTS_DIR}/TEST-results.xml"
readonly INSTALLER="${BUILD_BLOOD_INSTALLER:-/usr/share/blood/install.sh}"
readonly HOST_DIR="${BUILD_BLOOD_HOST_DIR:-/opt/blood-host}"
readonly CHECK_DIR="${BUILD_BLOOD_CHECK_DIR:-/tmp/blood-check}"
readonly LAST_CHECK="${CHECK_DIR}/last-check"
# Blood's own dispatcher reads $HOME/.blood, so the install lives there.
readonly INSTALL_ROOT="${HOME:-/tmp}/.blood"
readonly TOOLCHAINS_DIR="${INSTALL_ROOT}/toolchains"

readonly CHECK_INTERVAL_SECONDS=86400
readonly MAX_QUIET_VERSIONS=5
readonly SYSROOT="std-store/sysroot.k2"
readonly LOCK_FILE="package.lock"
readonly DEFAULT_REPO="anomalyco/blood"
readonly NO_TESTS_STATUS=2
readonly NO_TESTS_WHY="no matching tests"
readonly SEMVER='^[0-9]+\.[0-9]+\.[0-9]+$'

COMMANDS=""
NAME=""
ENTRY=""
WORKDIR="${DEFAULT_WORKDIR}"
WANT_CHECK=0
WANT_TEST=0
WANT_LINT=0
WANT_BUILD=0
# Pass-through channels, each forwarded to exactly one step.
TEST_ARGS=()
LINT_ARGS=()
BUILD_ARGS=()
# The compiler the steps run, and the lock backup to put back on exit.
BLOOD=""
LOCK_BACKUP=""

usage() {
  cat <<'USAGE'
Usage: build.sh --commands <csv> [--name <name>] [--entry <entry>]
                [--test-arg <v>] [--lint-arg <v>] [--build-arg <v>]
                [--workdir <dir>]

  --commands   Comma-separated steps, run in fixed order
               (check -> test -> lint -> build).
  --name       Output file name: <artifacts>/<name>. Required for build.
  --entry      Entry point passed to 'blood build'.
  --workdir    Project directory to build in (default: /app).

Pass-through arguments (repeatable, one value per occurrence, forwarded
verbatim and in order). An unrecognised argument is an error.

  --test-arg <v>   -> blood test
  --lint-arg <v>   -> blood lint
  --build-arg <v>  -> blood build

Environment: BLOOD_VERSION=X.Y.Z builds with that version only;
BLOOD_UPDATE=1 installs the latest release even when a check is not due.

Examples:
  build.sh --commands check,test,lint,build --name app
  build.sh --commands check,test --test-arg -k --test-arg parser
USAGE
  exit "${1:-1}"
}

log() { printf '==> %s\n' "$*"; }

warn() { printf 'WARNING: %s\n' "$*" >&2; }

die() {
  printf 'ERROR: %s\n' "$*" >&2
  exit 1
}

# ── arguments ────────────────────────────────────────────────────────────────

require_arg_value() {
  if [ "$2" -lt 2 ]; then
    printf 'ERROR: %s requires a value\n' "$1" >&2
    usage 1
  fi
}

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --commands) require_arg_value "$1" "$#"; COMMANDS="$2"; shift 2 ;;
      --name) require_arg_value "$1" "$#"; NAME="$2"; shift 2 ;;
      --entry) require_arg_value "$1" "$#"; ENTRY="$2"; shift 2 ;;
      --workdir) require_arg_value "$1" "$#"; WORKDIR="$2"; shift 2 ;;
      --test-arg) require_arg_value "$1" "$#"; TEST_ARGS+=("$2"); shift 2 ;;
      --lint-arg) require_arg_value "$1" "$#"; LINT_ARGS+=("$2"); shift 2 ;;
      --build-arg) require_arg_value "$1" "$#"; BUILD_ARGS+=("$2"); shift 2 ;;
      --help | -h) usage 0 ;;
      *)
        printf 'ERROR: Unknown parameter: %s\n' "$1" >&2
        usage 1
        ;;
    esac
  done
}

parse_commands() {
  local tokens=() token
  IFS=',' read -r -a tokens <<< "${COMMANDS}"
  for token in ${tokens[@]+"${tokens[@]}"}; do
    token="${token//[[:space:]]/}"
    case "${token}" in
      "") ;;
      check) WANT_CHECK=1 ;;
      test) WANT_TEST=1 ;;
      lint) WANT_LINT=1 ;;
      build) WANT_BUILD=1 ;;
      *) die "Unknown command token '${token}' (expected check, test, lint or build)." ;;
    esac
  done
  [ $((WANT_CHECK + WANT_TEST + WANT_LINT + WANT_BUILD)) -gt 0 ] ||
    die "--commands needs at least one of check, test, lint or build."
}

validate_name() {
  if [ -z "${NAME}" ]; then
    [ "${WANT_BUILD}" -eq 0 ] || die "--name is required to build (the output file name)."
    return 0
  fi
  case "${NAME}" in
    . | .. | *[!A-Za-z0-9._-]*)
      die "--name '${NAME}' is invalid. Use only letters, digits, '.', '_' or '-' (no whitespace or path separators)." ;;
  esac
}

validate_version() {
  [ -n "${BLOOD_VERSION:-}" ] || return 0
  BLOOD_VERSION="${BLOOD_VERSION#v}"
  [[ "${BLOOD_VERSION}" =~ ${SEMVER} ]] || die "BLOOD_VERSION '${BLOOD_VERSION}' is not an X.Y.Z version."
}

enter_workdir() {
  [ -d "${WORKDIR}" ] || die "Working directory '${WORKDIR}' does not exist. Mount your project at /app."
  cd "${WORKDIR}" || die "Cannot cd into '${WORKDIR}'."
}

# ── the compiler ─────────────────────────────────────────────────────────────

# is_complete <dir> holds when the folder has both blood and its std store.
is_complete() { [ -x "$1/blood" ] && [ -s "$1/${SYSROOT}" ]; }

# run_installer <args...> installs under INSTALL_ROOT. Its bin folder is put on
# PATH so the installer does not suggest adding it.
run_installer() {
  PATH="${INSTALL_ROOT}/bin:${PATH}" sh "${INSTALLER}" --root "${INSTALL_ROOT}" "$@"
}

# The modification time of the last successful check, empty when none.
last_check_time() {
  [ -f "${LAST_CHECK}" ] || return 0
  stat -c '%Y' "${LAST_CHECK}"
}

check_is_due() {
  local checked age
  checked="$(last_check_time)"
  [ -n "${checked}" ] || return 0
  age=$(($(date +%s) - checked))
  # A time in the future is as useless as an old one.
  [ "${age}" -ge "${CHECK_INTERVAL_SECONDS}" ] || [ "${age}" -lt 0 ]
}

record_check() {
  { mkdir -p "${CHECK_DIR}" && touch "${LAST_CHECK}"; } 2>/dev/null ||
    warn "could not record the update check in ${CHECK_DIR}; the next build checks again."
}

report_last_check() {
  local checked
  checked="$(last_check_time)"
  if [ -z "${checked}" ]; then
    log "No successful check for a newer Blood release is recorded."
    return 0
  fi
  log "Last checked for a newer Blood release: $(date -u -d "@${checked}" '+%Y-%m-%d %H:%M UTC')"
}

# install_version <version> installs it, only if missing, without changing the
# default, and makes this build use it whatever the project pins.
install_version() {
  local version="$1" dir="${TOOLCHAINS_DIR}/v$1"
  if ! is_complete "${dir}"; then
    run_installer --version "${version}" --no-default || die "could not install Blood ${version}."
  fi
  export BLOOD_TOOLCHAIN="${version}"
  BLOOD="${dir}/blood"
}

# latest_release prints the newest release's version, without the 'v'.
latest_release() {
  local repo url
  repo="${BLOOD_TOOLCHAIN_REPO:-${BLOOD_RELEASE_REPO:-${DEFAULT_REPO}}}"
  url="$(curl -fsSLI --proto '=https' --connect-timeout 30 --max-time 60 -o /dev/null \
    -w '%{url_effective}' -- "https://github.com/${repo}/releases/latest")" || return 1
  case "${url}" in
    */releases/tag/v*) printf '%s\n' "${url##*/releases/tag/v}" ;;
    *) return 1 ;;
  esac
}

version_of() { "$1" --version | awk 'NR == 1 { print $2 }'; }

is_newer() {
  [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n 1)" = "$1" ]
}

# A host install golem did not make through Blood's installer is only compared
# with the latest release, never changed.
check_host_release() {
  local installed latest
  if ! installed="$(BLOOD_TOOLCHAIN=local version_of "${HOST_DIR}/blood")" ||
    ! latest="$(latest_release)"; then
    warn "could not check for a newer Blood release."
    report_last_check
    return 0
  fi
  record_check
  if is_newer "${latest}" "${installed}"; then
    log "Blood ${latest} is available; the mounted install is ${installed}. Update it the way it was installed."
  fi
}

use_host_install() {
  [ "${BLOOD_UPDATE:-}" != 1 ] ||
    die "the Blood install at ${HOST_DIR} is managed outside golem (not by Blood's installer); update it there."
  is_complete "${HOST_DIR}" || die "${HOST_DIR} holds no complete Blood install (blood with ${SYSROOT})."
  BLOOD="${HOST_DIR}/blood"
  if check_is_due; then
    check_host_release
  else
    report_last_check
  fi
}

# install_latest runs the installer for the latest release; a failure is the
# caller's to judge.
install_latest() {
  run_installer --version latest && record_check
}

use_own_install() {
  local default_dir="${INSTALL_ROOT}/default"
  if [ "${BLOOD_UPDATE:-}" = 1 ] || ! is_complete "${default_dir}"; then
    install_latest || die "could not install the latest Blood release. The build needs network access to GitHub."
  elif ! check_is_due; then
    report_last_check
  elif ! install_latest; then
    warn "could not update Blood; using the installed version."
    report_last_check
  fi
  # Resolved once: another build or 'blood update' may move the default while
  # this one runs.
  BLOOD="$(readlink -f -- "${default_dir}")/blood"
}

# BLOOD_VERSION wins, then the mounted host install, then the one under HOME.
select_compiler() {
  if [ -n "${BLOOD_VERSION:-}" ]; then
    install_version "${BLOOD_VERSION}"
  elif [ -d "${HOST_DIR}" ]; then
    use_host_install
  else
    use_own_install
  fi
}

report_many_versions() {
  [ -d "${TOOLCHAINS_DIR}" ] || return 0
  local count
  count="$(find "${TOOLCHAINS_DIR}" -mindepth 1 -maxdepth 1 -type d -name 'v*' | wc -l)"
  [ "$((count))" -gt "${MAX_QUIET_VERSIONS}" ] || return 0
  log "$((count)) Blood versions are installed in ${TOOLCHAINS_DIR}. None is deleted automatically."
}

# ── packages ─────────────────────────────────────────────────────────────────

# shellcheck disable=SC2329 # invoked by the EXIT trap in backup_lock
restore_lock() {
  [ -n "${LOCK_BACKUP}" ] && [ -f "${LOCK_BACKUP}" ] || return 0
  log "Restoring original ${LOCK_FILE}"
  cp -- "${LOCK_BACKUP}" "${LOCK_FILE}" && rm -f -- "${LOCK_BACKUP}"
}

backup_lock() {
  LOCK_BACKUP="$(mktemp "${TMPDIR:-/tmp}/package.lock.XXXXXX")"
  cp -- "${LOCK_FILE}" "${LOCK_BACKUP}"
  trap restore_lock EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
}

# Prints the release tags Blood's own packages are locked to.
locked_releases() {
  awk -v official="${BLOOD_PKG_OFFICIAL_REPO:-https://github.com/${DEFAULT_REPO}.git}" '
    $1 == "url:" { own = ($2 == "\"" official "\"") }
    $1 == "ref:" && own && sub(/^"refs\/tags\/v/, "", $2) { sub(/"$/, "", $2); print $2 }
  ' "${LOCK_FILE}"
}

# lock_is_stale <version> holds when the lock names a different Blood release.
lock_is_stale() {
  local release
  while IFS= read -r release; do
    [ "${release}" = "$1" ] || return 0
  done < <(locked_releases)
  return 1
}

fetch_packages() {
  [ -f "${LOCK_FILE}" ] || return 0
  log "Fetching packages"
  "${BLOOD}" pkg fetch && return 0
  local version
  version="$(version_of "${BLOOD}")"
  lock_is_stale "${version}" || die "blood pkg fetch failed."
  warn "${LOCK_FILE} was made for Blood $(locked_releases | sort -u | tr '\n' ' ')and this build uses ${version}; running 'blood pkg update'. The original ${LOCK_FILE} is put back afterwards."
  backup_lock
  "${BLOOD}" pkg update || die "blood pkg update failed."
}

# ── steps ────────────────────────────────────────────────────────────────────

run_check() {
  log "Running blood check"
  "${BLOOD}" check || die "blood check failed."
}

# The JSON has no stability promise; only these fields are read. A test that
# does not compile has no observation and is listed in refusals.
report_is_usable() {
  jq -e '(.choices | type == "array") and (.refusals | type == "array")
    and has("failed") and has("exit_code")
    and (. as $report | all(.choices[]; .observation.stop? != null
      or (.name as $name | any($report.refusals[]; .name == $name))))' "$1" > /dev/null 2>&1
}

# shellcheck disable=SC2016 # a jq program, not a shell expansion
write_junit() {
  jq -r --arg no_tests "${NO_TESTS_WHY}" '
    def xml: tostring | gsub("[\u0000-\u0008\u000b\u000c\u000e-\u001f]"; "") | @html;
    ([.refusals[] | select(.why != $no_tests)]) as $errors
    | ([.choices[] | select(.observation != null)]) as $ran
    | ([$ran[] | select(.observation.stop != "Complete")] | length) as $failures
    | "<?xml version=\"1.0\" encoding=\"UTF-8\"?>",
      "<testsuites>",
      "  <testsuite name=\"blood\" tests=\"\(($ran | length) + ($errors | length))\" failures=\"\($failures)\" errors=\"\($errors | length)\">",
      ($ran[]
        | "    <testcase name=\"\(.name | xml)\" classname=\"\(.path // "" | xml)\""
          + if .observation.stop == "Complete" then "/>"
            else "><failure message=\"\(.observation.stop | xml)\">\(.observation.detail // "" | xml)</failure></testcase>"
            end),
      ($errors[]
        | "    <testcase name=\"\(.name // "request" | xml)\"><error message=\"refused\">\(.why | xml)</error></testcase>"),
      "  </testsuite>",
      "</testsuites>"
  ' "$1" > "${JUNIT_REPORT}"
}

print_test_results() {
  jq -r '
    (.choices[] | select(.observation != null and .observation.stop != "Complete")
      | "FAILED \(.name) (\(.observation.stop))",
        (.observation | (.detail, .stdout, .stderr) | select(. != null and . != "")),
        (.observation.rerun | select(. != null and . != "") | "rerun: \(.)")),
    (.refusals[] | "REFUSED \(.name // ""): \(.why)"),
    "Tests: \([.choices[] | select(.observation != null)] | length) run, \(.failed) failed"
  ' "$1"
}

# True when the only reason the run did not succeed is that there are no tests.
has_no_tests() {
  jq -e --arg why "${NO_TESTS_WHY}" \
    '.failed == 0 and (.refusals | length > 0) and all(.refusals[]; .why == $why)' "$1" > /dev/null
}

run_test() {
  log "Running blood test -> ${TEST_RESULTS_DIR}"
  mkdir -p "${TEST_RESULTS_DIR}"
  rm -f -- "${JUNIT_REPORT}"
  local report status=0
  report="$(mktemp "${TMPDIR:-/tmp}/blood-test.XXXXXX")"
  "${BLOOD}" --json test ${TEST_ARGS[@]+"${TEST_ARGS[@]}"} > "${report}" || status=$?

  if ! report_is_usable "${report}"; then
    cat -- "${report}"
    warn "blood test printed no report this wrapper can read; there is no test report."
    [ "${status}" -eq 0 ] || die "blood test failed (exit ${status})."
    return 0
  fi

  write_junit "${report}"
  print_test_results "${report}"
  [ "${status}" -ne 0 ] || return 0
  if [ "${status}" -eq "${NO_TESTS_STATUS}" ] && has_no_tests "${report}"; then
    warn "no tests were found; treating as success."
    return 0
  fi
  die "blood test failed (exit ${status})."
}

run_lint() {
  log "Running blood lint"
  "${BLOOD}" lint ${LINT_ARGS[@]+"${LINT_ARGS[@]}"} || die "blood lint failed."
}

run_build() {
  local output="${ARTIFACTS_DIR}/${NAME}" entry=()
  [ -z "${ENTRY}" ] || entry=("${ENTRY}")
  log "Running blood build -> ${output}"
  mkdir -p "${ARTIFACTS_DIR}"
  "${BLOOD}" build ${entry[@]+"${entry[@]}"} -o "${output}" ${BUILD_ARGS[@]+"${BUILD_ARGS[@]}"} ||
    die "blood build failed."
}

run_steps() {
  if [ "${WANT_CHECK}" -eq 1 ]; then run_check; fi
  if [ "${WANT_TEST}" -eq 1 ]; then run_test; fi
  if [ "${WANT_LINT}" -eq 1 ]; then run_lint; fi
  if [ "${WANT_BUILD}" -eq 1 ]; then run_build; fi
}

main() {
  parse_args "$@"
  parse_commands
  validate_name
  validate_version
  enter_workdir
  select_compiler
  local version_line
  # Run in the project, so a toolchain pin is honoured. '--version' alone never
  # downloads a pinned compiler and then reports the wrong one; 'guide' does,
  # without loading the project.
  "${BLOOD}" guide > /dev/null || die "cannot run ${BLOOD}."
  version_line="$("${BLOOD}" --version)" || die "cannot run ${BLOOD}."
  log "Using ${version_line%%$'\n'*}"
  report_many_versions
  fetch_packages
  run_steps
  log "Build complete."
}

main "$@"
