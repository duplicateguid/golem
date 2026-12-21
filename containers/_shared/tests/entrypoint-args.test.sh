#!/usr/bin/env bash
#
# Argument tests for the build-image wrappers, run on the host with stub tools:
#
#   - containers/_shared/entrypoint.sh: workdir resolution, failure messages,
#     and that argv reaches the build command verbatim on the non-root path.
#   - containers/build-go/build-and-test: an argument reaches 'go' as the exact
#     bytes the caller wrote ($(...), $VAR, globs, pipes and spaces are never
#     evaluated), -ldflags stays one element, and a single-string CMD splits.
#
# The root (privilege-dropping) path needs a container; the build-go smoke test
# (containers/build-go/tests/smoke.sh) covers it.
#
# The Maven and .NET wrappers are covered by maven-dotnet-args.test.sh, the
# Python wrapper by python-args.test.sh.
#
# Usage: containers/_shared/tests/entrypoint-args.test.sh
set -uo pipefail

readonly TEST_TIMEOUT_SECONDS="${TEST_TIMEOUT_SECONDS:-10}"
readonly HANG_STATUS=124
readonly ARGV_PREFIX="ARG:"
readonly GO_APP_DIR="/app"
readonly DEFAULT_RESULTS_DIR="${GO_APP_DIR}/artifacts/test-results"
readonly GLOB_PATTERN_ARG="-run=Test*"
readonly GLOB_BAIT_FILE="-run=TestGlobExpanded"

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd -- "${SCRIPT_DIR}/../../.." && pwd)"
readonly SCRIPT_DIR REPO_ROOT
readonly ENTRYPOINT="${REPO_ROOT}/containers/_shared/entrypoint.sh"
readonly GO_SCRIPT="${REPO_ROOT}/containers/build-go/build-and-test"
readonly SCRATCH_ROOT="${SCRATCH_ROOT:-${TMPDIR:-/tmp}}"

pass_count=0
fail_count=0
TMP_ROOT=""
STUB_DIR=""
ARGV_LOG=""
GO_WORKDIR=""
EXEC_MARKER=""
CD_SHIM=""
LAST_STATUS=0
LAST_STDOUT=""
LAST_STDERR=""

cleanup() {
  if [ -n "${TMP_ROOT}" ] && [ -d "${TMP_ROOT}" ]; then
    chmod -R u+w -- "${TMP_ROOT}" 2>/dev/null
    rm -rf -- "${TMP_ROOT}"
  fi
}

record_pass() { printf 'PASS %s\n' "$1"; pass_count=$((pass_count + 1)); }

record_fail() {
  printf 'FAIL %s - %s\n' "$1" "$2"
  printf '      status: %s\n' "${LAST_STATUS}"
  sed 's/^/      stdout: /' "${LAST_STDOUT}" 2>/dev/null
  sed 's/^/      stderr: /' "${LAST_STDERR}" 2>/dev/null
  sed 's/^/      argv: /' "${ARGV_LOG}" 2>/dev/null
  fail_count=$((fail_count + 1))
}

setup() {
  mkdir -p -- "${SCRATCH_ROOT}"
  TMP_ROOT="$(mktemp -d "${SCRATCH_ROOT}/entrypoint-args.XXXXXX")"
  trap cleanup EXIT
  STUB_DIR="${TMP_ROOT}/bin"
  ARGV_LOG="${TMP_ROOT}/argv.log"
  GO_WORKDIR="${TMP_ROOT}/go-work"
  EXEC_MARKER="${TMP_ROOT}/command-substitution-executed"
  CD_SHIM="${TMP_ROOT}/cd-shim.sh"
  mkdir -p -- "${STUB_DIR}" "${GO_WORKDIR}"

  # go, gotestsum and the entrypoint's build command log raw argv, one per line.
  local tool
  for tool in go gotestsum build-cmd; do
    cat > "${STUB_DIR}/${tool}" <<'STUB'
#!/usr/bin/env bash
printf 'ARG:%s\n' "$@" >> "${ARGV_LOG:?}"
printf 'PWD:%s\n' "${PWD}" >> "${ARGV_LOG}"
exit 0
STUB
    chmod +x "${STUB_DIR}/${tool}"
  done

  printf '%s\n' 'module demo' > "${GO_WORKDIR}/go.mod"
  # A file the glob pattern matches, so an unquoted expansion really expands.
  : > "${GO_WORKDIR}/${GLOB_BAIT_FILE}"

  # build-and-test does 'cd /app' under set -e; redirect that one path into
  # the fixture via BASH_ENV so the real script runs unmodified.
  # 'mkdir' under /app is only logged, so the default results directory can be
  # checked without touching the host.
  cat > "${CD_SHIM}" <<SHIM
mkdir() {
  case "\${*: -1}" in
    ${GO_APP_DIR}/*) printf '${ARGV_PREFIX}%s\n' "\$@" >> "${ARGV_LOG}" ;;
    *) command mkdir "\$@" ;;
  esac
}
cd() {
  if [ "\${1:-}" = "${GO_APP_DIR}" ]; then builtin cd "${GO_WORKDIR}"; else builtin cd "\$@"; fi
}
SHIM
}

# run_script <case> <script> [env assignments...] -- [args...]
# Env arguments go to 'env' first, so '-u NAME' may lead them.
run_script() {
  local case_name="$1" script="$2"
  shift 2
  local envs=()
  while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  local base
  base="${TMP_ROOT}/$(printf '%s' "${case_name}" | tr -c 'A-Za-z0-9_.-' '_')"
  LAST_STDOUT="${base}.stdout"
  LAST_STDERR="${base}.stderr"
  : > "${ARGV_LOG}"
  rm -f -- "${EXEC_MARKER}"
  ( cd -- "${GO_WORKDIR}" && env ${envs[@]+"${envs[@]}"} \
      PATH="${STUB_DIR}:${PATH}" ARGV_LOG="${ARGV_LOG}" timeout "${TEST_TIMEOUT_SECONDS}s" bash "${script}" "$@" ) \
    > "${LAST_STDOUT}" 2> "${LAST_STDERR}"
  LAST_STATUS=$?
}

argv_has() { grep -Fxq -- "${ARGV_PREFIX}$1" "${ARGV_LOG}"; }

argv_count() { grep -c "^${ARGV_PREFIX}" "${ARGV_LOG}"; }

not_hung() {
  [ "${LAST_STATUS}" -ne "${HANG_STATUS}" ] && return 0
  record_fail "$1" "script hung (timeout)"
  return 1
}

# ── build-and-test ───────────────────────────────────────────────────────────

run_go() {
  local case_name="$1"
  shift
  run_script "${case_name}" "${GO_SCRIPT}" -u ENTRYPOINT_WORKDIR BASH_ENV="${CD_SHIM}" \
    TEST_RESULTS_DIR="${GO_WORKDIR}/test-results" -- "$@"
}

# build-and-test runs from ENTRYPOINT_WORKDIR (set by gol build go --mount-repo)
# and from /app (redirected to the fixture by the cd shim) when it is unset.
go_workdir_case() {
  local case_name="$1" want_dir="$2"
  shift 2
  run_script "${case_name}" "${GO_SCRIPT}" "$@" BASH_ENV="${CD_SHIM}" \
    TEST_RESULTS_DIR="${GO_WORKDIR}/test-results" -- build -o artifacts/app .
  not_hung "${case_name}" || return
  if [ "${LAST_STATUS}" -ne 0 ] || ! grep -Fxq -- "PWD:${want_dir}" "${ARGV_LOG}"; then
    record_fail "${case_name}" "expected go to run in ${want_dir}"
    return
  fi
  record_pass "${case_name}"
}

run_go_workdir_cases() {
  local nested="${TMP_ROOT}/repo/projects/app"
  mkdir -p -- "${nested}"
  go_workdir_case "go runs from ENTRYPOINT_WORKDIR when set" "${nested}" ENTRYPOINT_WORKDIR="${nested}"
  go_workdir_case "go defaults to /app without ENTRYPOINT_WORKDIR" "${GO_WORKDIR}" -u ENTRYPOINT_WORKDIR
}

go_default_results_dir_case() {
  local case_name="go defaults an unset TEST_RESULTS_DIR"
  run_script "${case_name}" "${GO_SCRIPT}" -u TEST_RESULTS_DIR BASH_ENV="${CD_SHIM}" \
    -- test-only --skip-coverage
  not_hung "${case_name}" || return
  if [ "${LAST_STATUS}" -ne 0 ] || ! argv_has "${DEFAULT_RESULTS_DIR}" \
    || ! argv_has "${DEFAULT_RESULTS_DIR}/TEST-results.xml"; then
    record_fail "${case_name}" "expected results under ${DEFAULT_RESULTS_DIR}"
    return
  fi
  record_pass "${case_name}"
}

go_verbatim_case() {
  local case_name="$1" argument="$2"
  run_go "${case_name}" build --skip-coverage "${argument}"
  not_hung "${case_name}" || return
  if ! argv_has "${argument}"; then
    record_fail "${case_name}" "argument altered before reaching go: ${argument}"
    return
  fi
  record_pass "${case_name}"
}

go_no_execution_case() {
  local case_name="go does not execute command substitution"
  local argument="\$(touch ${EXEC_MARKER})"
  run_go "${case_name}" build --skip-coverage "${argument}"
  not_hung "${case_name}" || return
  if [ -e "${EXEC_MARKER}" ] || ! argv_has "${argument}"; then
    record_fail "${case_name}" "argument was evaluated instead of passed literally"
    return
  fi
  record_pass "${case_name}"
}

# The -ldflags value golem builds holds several space-separated -X flags and
# must reach 'go build' as one element, not be split into packages.
go_ldflags_case() {
  local case_name="go keeps a multi -X -ldflags value as one element"
  # shellcheck disable=SC2016 # the literal $BUILD_ID is the point
  local value='-X main.version=1.2.3 -X main.commit=$BUILD_ID'
  run_go "${case_name}" build -ldflags "${value}" -o artifacts/app .
  not_hung "${case_name}" || return
  if ! argv_has "${value}" || argv_has "-X"; then
    record_fail "${case_name}" "-ldflags value was split"
    return
  fi
  record_pass "${case_name}"
}

go_single_string_case() {
  local case_name="go splits a single-string CMD into words"
  run_go "${case_name}" "build --skip-coverage -tags=integration"
  not_hung "${case_name}" || return
  if ! argv_has "-tags=integration"; then
    record_fail "${case_name}" "single-string CMD was not split"
    return
  fi
  record_pass "${case_name}"
}

go_test_arg_case() {
  local case_name="go routes --test-arg to go test only"
  run_go "${case_name}" test --skip-coverage -o artifacts/app --test-arg -race .
  not_hung "${case_name}" || return
  # go build gets '.', gotestsum gets -race and the default ./... target.
  if [ "${LAST_STATUS}" -ne 0 ] || ! argv_has "-race" || ! argv_has "./..."; then
    record_fail "${case_name}" "--test-arg did not reach go test"
    return
  fi
  record_pass "${case_name}"
}

go_missing_value_case() {
  local flag="$1" case_name="go rejects ${1} without a value"
  run_go "${case_name}" build "${flag}"
  not_hung "${case_name}" || return
  if [ "${LAST_STATUS}" -ne 1 ] || ! grep -Fq "Error: ${flag} requires" "${LAST_STDERR}" || [ -s "${ARGV_LOG}" ]; then
    record_fail "${case_name}" "expected exit 1 with an error and no tool run"
    return
  fi
  record_pass "${case_name}"
}

run_go_group() {
  go_no_execution_case
  go_ldflags_case
  go_verbatim_case "go preserves a pipe character" "-run=TestA|TestB"
  go_verbatim_case "go preserves a glob character" "${GLOB_PATTERN_ARG}"
  go_verbatim_case "go preserves an argument containing spaces" "-run=Test Foo"
  go_single_string_case
  go_test_arg_case
  go_default_results_dir_case
  run_go_workdir_cases
  local flag
  for flag in -ldflags -o --test-arg; do
    go_missing_value_case "${flag}"
  done
}

# ── entrypoint.sh (non-root path) ────────────────────────────────────────────

run_entrypoint() {
  local case_name="$1" workdir="$2"
  shift 2
  run_script "${case_name}" "${ENTRYPOINT}" \
    ENTRYPOINT_BUILD_CMD="${STUB_DIR}/build-cmd" ENTRYPOINT_WORKDIR="${workdir}" -- "$@"
}

entrypoint_forwards_argv_case() {
  local case_name="entrypoint forwards argv verbatim"
  # shellcheck disable=SC2016 # a literal $(...) is the point
  local tricky='$(touch '"${EXEC_MARKER}"') -X a=b'
  run_entrypoint "${case_name}" "${GO_WORKDIR}" build -ldflags "${tricky}" "two words"
  if [ "${LAST_STATUS}" -ne 0 ] || [ "$(argv_count)" -ne 4 ] || ! argv_has "${tricky}" \
    || ! argv_has "two words" || [ -e "${EXEC_MARKER}" ]; then
    record_fail "${case_name}" "expected 4 untouched arguments"
    return
  fi
  record_pass "${case_name}"
}

entrypoint_missing_workdir_case() {
  local case_name="entrypoint fails on a missing workdir"
  run_entrypoint "${case_name}" "${TMP_ROOT}/absent" build
  if [ "${LAST_STATUS}" -ne 1 ] || ! grep -Fq "does not exist" "${LAST_STDERR}" || [ -s "${ARGV_LOG}" ]; then
    record_fail "${case_name}" "expected exit 1 and no build"
    return
  fi
  record_pass "${case_name}"
}

entrypoint_workdir_flag_case() {
  local case_name="entrypoint honours --workdir and keeps it in argv"
  run_entrypoint "${case_name}" "${TMP_ROOT}/absent" build --workdir "${GO_WORKDIR}"
  if [ "${LAST_STATUS}" -ne 0 ] || ! argv_has "--workdir" || ! argv_has "${GO_WORKDIR}"; then
    record_fail "${case_name}" "--workdir was not honoured or not forwarded"
    return
  fi
  record_pass "${case_name}"
}

entrypoint_readonly_workdir_case() {
  local case_name="entrypoint refuses a workdir it cannot write"
  if [ "$(id -u)" = "0" ]; then
    printf 'SKIP %s - running as root\n' "${case_name}"
    return
  fi
  local ro="${TMP_ROOT}/read-only"
  mkdir -p -- "${ro}" && chmod 555 -- "${ro}"
  run_entrypoint "${case_name}" "${ro}" build
  if [ "${LAST_STATUS}" -ne 1 ] || ! grep -Fq "is not writable" "${LAST_STDERR}" || [ -s "${ARGV_LOG}" ]; then
    record_fail "${case_name}" "expected exit 1 and no build"
    return
  fi
  record_pass "${case_name}"
}

run_entrypoint_group() {
  if [ "$(id -u)" = "0" ]; then
    printf 'SKIP entrypoint non-root cases - running as root\n'
    return
  fi
  entrypoint_forwards_argv_case
  entrypoint_missing_workdir_case
  entrypoint_workdir_flag_case
  entrypoint_readonly_workdir_case
}

main() {
  setup
  run_entrypoint_group
  run_go_group
  printf 'Summary: %d passed, %d failed\n' "${pass_count}" "${fail_count}"
  [ "${fail_count}" -eq 0 ]
}

# Sourced (not run) by the other *-args.test.sh files, which reuse the harness.
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main "$@"
fi
