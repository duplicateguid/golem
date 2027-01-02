#!/bin/bash
#
# Argument tests for images/build-blood/build.sh, run on the host with stub
# blood, installer and curl (jq is the host's): the steps run in order, every
# value reaches exactly its own step as the bytes the caller wrote, the compiler
# is chosen as the contract says, "no tests" is told apart from a broken
# project, and the mounted package.lock is left as it was found. The image
# itself is covered by images/build-blood/tests/smoke.sh.
#
# Usage: images/_shared/tests/blood-args.test.sh
set -uo pipefail

# The harness (run_script, pass/fail counters).
# shellcheck source-path=SCRIPTDIR source=entrypoint-args.test.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/entrypoint-args.test.sh"

readonly BLOOD_SCRIPT="${REPO_ROOT}/images/build-blood/build.sh"
readonly APP_NAME="my-app"
readonly LATEST="0.0.28"
readonly OLDER="0.0.27"
readonly NEWER="0.0.29"
readonly OFFICIAL_URL="https://github.com/anomalyco/blood.git"
readonly OTHER_REPO="someone/blood"
readonly ALL_STEPS="check,test,lint,build"
readonly PASSING='{"choices":[{"name":"app.ok","path":"main.blood","observation":{"stop":"Complete"}}],"refusals":[],"failed":0,"exit_code":0}'
readonly FAILING='{"choices":[{"name":"app.a <&>\" b","path":"main.blood","observation":{"stop":"Failed","detail":"1 != 2 <x>\u001b","rerun":"blood test app.a"}}],"refusals":[],"failed":1,"exit_code":1}'
readonly NO_TESTS='{"choices":[],"refusals":[{"name":"","why":"no matching tests"}],"failed":0,"exit_code":2}'
readonly BROKEN='{"choices":[],"refusals":[{"name":"request","why":"syntax_error"}],"failed":0,"exit_code":2}'
readonly ILL_TYPED='{"choices":[{"name":"app.ok","path":"main.blood","observation":{"stop":"Complete"}},{"name":"app.bad","path":"main.blood","observation":null}],"refusals":[{"name":"app.bad","why":"type_mismatch"}],"failed":0,"exit_code":2}'
readonly UNUSABLE='{"ok":false,"error":"unusable_cache"}'

CASE_DIR=""
PROJECT=""
BLOOD_HOME_DIR=""
HOST_INSTALL=""
BAKED_INSTALL=""
CHECK_DIR=""
ARTIFACTS=""
REPORT=""
case_count=0

# One logged line per call: tool [arg] [arg]. STUB_FAIL_ON=<arguments> fails the
# invocations holding one of those space-separated arguments. blood prints STUB_TEST_JSON for a test run.
write_blood_stub() {
  cat > "$1" <<'STUB'
#!/usr/bin/env bash
line="blood"
for arg in "$@"; do line+=" [${arg}]"; done
printf '%s\n' "${line}" >> "${ARGV_LOG:?}"
if [ "$1" = "--version" ]; then
  version="$(basename "$(dirname "$(readlink -f "$0")")")"
  # Like Blood, report the project's pin unless BLOOD_TOOLCHAIN overrides it.
  printf 'blood %s (#stub)\n' "${BLOOD_TOOLCHAIN:-${STUB_PIN:-${version#v}}}" | sed 's/blood local/blood '"${version#v}"'/'
  exit 0
fi
for arg in "$@"; do
  case " ${STUB_FAIL_ON:-} " in *" ${arg} "*) exit 1 ;; esac
done
case "$1 ${2:-}" in
  "--json test") printf '%s\n' "${STUB_TEST_JSON:?}"; exit "${STUB_TEST_STATUS:-0}" ;;
  "pkg update") printf 'updated\n' >> package.lock ;;
  "build "*)
    while [ "$#" -gt 1 ]; do
      [ "$1" = "-o" ] && : > "$2"
      shift
    done
    ;;
esac
exit 0
STUB
  chmod +x "$1"
}

setup_blood_stubs() {
  setup
  write_blood_stub "${TMP_ROOT}/blood"
  cat > "${TMP_ROOT}/install.sh" <<'STUB'
line="install"
for arg in "$@"; do line="${line} [${arg}]"; done
printf '%s\n' "${line}" >> "${ARGV_LOG:?}"
[ -z "${STUB_INSTALL_FAILS:-}" ] || exit 1
root="" version="" set_default=1
while [ "$#" -gt 0 ]; do
  case "$1" in
    --root) root="$2"; shift ;;
    --version) version="$2"; shift ;;
    --no-default) set_default=0 ;;
  esac
  shift
done
[ "${version}" != latest ] || version="${STUB_LATEST:?}"
dir="${root}/toolchains/v${version}"
mkdir -p "${dir}/std-store"
echo store > "${dir}/std-store/sysroot.k2"
cp "${STUB_BLOOD:?}" "${dir}/blood"
[ "${set_default}" -eq 0 ] || ln -sfn "toolchains/v${version}" "${root}/default"
STUB
  cat > "${STUB_DIR}/curl" <<'STUB'
#!/usr/bin/env bash
printf 'curl\n' >> "${ARGV_LOG:?}"
[ -z "${STUB_CURL_FAILS:-}" ] || exit 6
printf 'https://github.com/anomalyco/blood/releases/tag/v%s' "${STUB_LATEST:?}"
STUB
  chmod +x "${STUB_DIR}/curl"
}

new_case() {
  case_count=$((case_count + 1))
  CASE_DIR="${TMP_ROOT}/case-${case_count}"
  PROJECT="${CASE_DIR}/project"
  ARTIFACTS="${PROJECT}/artifacts"
  REPORT="${ARTIFACTS}/test-results/TEST-results.xml"
  BLOOD_HOME_DIR="${CASE_DIR}/home"
  HOST_INSTALL="${CASE_DIR}/blood-host"
  BAKED_INSTALL="${CASE_DIR}/blood-baked"
  CHECK_DIR="${CASE_DIR}/blood-check"
  mkdir -p -- "${PROJECT}" "${BLOOD_HOME_DIR}" "${CHECK_DIR}"
  add_baked "${LATEST}"
}

# put_toolchain <dir> makes a complete install of the stub blood, which reports
# the version its folder is named after.
put_toolchain() {
  mkdir -p -- "$1/std-store"
  echo store > "$1/std-store/sysroot.k2"
  cp -- "${TMP_ROOT}/blood" "$1/blood"
}

# add_baked <version> makes it the Blood the image holds.
add_baked() {
  put_toolchain "${CASE_DIR}/baked/v$1"
  ln -sfn "${CASE_DIR}/baked/v$1" "${BAKED_INSTALL}"
}

# add_version <version> puts an installed toolchain under HOME, as the default.
add_version() {
  put_toolchain "${BLOOD_HOME_DIR}/.blood/toolchains/v$1"
  ln -sfn "toolchains/v$1" "${BLOOD_HOME_DIR}/.blood/default"
}

# add_host_install <version> mounts an install golem did not make.
add_host_install() {
  local dir="${CASE_DIR}/host/v$1"
  put_toolchain "${dir}"
  ln -sfn "${dir}" "${HOST_INSTALL}"
}

checked_at() { touch -d "$1" "${CHECK_DIR}/last-check"; }

# run_blood <case> [env assignments...] -- [args...] runs the wrapper.
run_blood() {
  local case_name="$1" envs=()
  shift
  while [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  run_script "${case_name}" "${BLOOD_SCRIPT}" \
    -u BLOOD_VERSION -u BLOOD_UPDATE -u BLOOD_TOOLCHAIN -u BLOOD_PKG_OFFICIAL_REPO \
    -u BLOOD_TOOLCHAIN_REPO -u BLOOD_RELEASE_REPO \
    HOME="${BLOOD_HOME_DIR}" TMPDIR="${TMP_ROOT}" \
    BUILD_ARTIFACTS_DIR="${ARTIFACTS}" BUILD_BLOOD_INSTALLER="${TMP_ROOT}/install.sh" \
    BUILD_BLOOD_HOST_DIR="${HOST_INSTALL}" BUILD_BLOOD_CHECK_DIR="${CHECK_DIR}" \
    BUILD_BLOOD_BAKED_DIR="${BAKED_INSTALL}" \
    STUB_BLOOD="${TMP_ROOT}/blood" STUB_LATEST="${LATEST}" STUB_TEST_JSON="${PASSING}" \
    ${envs[@]+"${envs[@]}"} -- --workdir "${PROJECT}" "$@"
}

# build <case> <steps> [env...] -- [args...] is the usual invocation.
build() {
  local case_name="$1" steps="$2" envs=()
  shift 2
  while [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  run_blood "${case_name}" ${envs[@]+"${envs[@]}"} -- --commands "${steps}" --name "${APP_NAME}" "$@"
}

called() { grep -Fxq -- "$1" "${ARGV_LOG}"; }
ran() { grep -Fq -- "$1" "${ARGV_LOG}"; }
never_ran() { ! ran "$1"; }
call_line() { grep -nF -- "$1" "${ARGV_LOG}" | head -n 1 | cut -d: -f1; }
printed() { grep -Fq -- "$1" "${LAST_STDOUT}" "${LAST_STDERR}"; }

# in_order <substring...> holds when the calls happened in this order.
in_order() {
  local previous=0 line substring
  for substring in "$@"; do
    line="$(call_line "${substring}")"
    [ -n "${line}" ] && [ "${line}" -gt "${previous}" ] || return 1
    previous="${line}"
  done
}

# check <case> <expected status> <command...> passes when the run exited with
# that status and the command holds.
check() {
  local case_name="$1" want="$2"
  shift 2
  not_hung "${case_name}" || return
  if [ "${LAST_STATUS}" -ne "${want}" ] || ! "$@" > /dev/null; then
    record_fail "${case_name}" "expected exit ${want} and: $*"
    return
  fi
  record_pass "${case_name}"
}

# ── steps and arguments ──────────────────────────────────────────────────────

order_cases() {
  new_case
  : > "${PROJECT}/package.lock"
  build "all steps" "build, lint,test,check" --
  check "fetch, check, test, lint, build in that order" 0 in_order \
    "[pkg] [fetch]" "blood [check]" "blood [--json] [test]" "blood [lint]" "blood [build]"
  check "build writes artifacts/<name>" 0 test -f "${ARTIFACTS}/${APP_NAME}"
  check "the version used is printed" 0 printed "Using blood ${LATEST}"
  build "check only" check --
  check "an unrequested step does not run" 0 never_ran "[test]"
  new_case
  build "no lock" check --
  check "no fetch without package.lock" 0 never_ran "[pkg]"
  build "entry" build -- --entry app.main
  check "--entry goes to blood build" 0 called "blood [build] [app.main] [-o] [${ARTIFACTS}/${APP_NAME}]"
}

routed_to() {
  [ "$(grep -cF -- "[$1]" "${ARGV_LOG}")" -eq 1 ] \
    && grep -Fq -- "$2" <<< "$(grep -F -- "[$1]" "${ARGV_LOG}")" \
    && [ ! -e "${EXEC_MARKER}" ]
}

passthrough_cases() {
  new_case
  local value="\$(touch ${EXEC_MARKER}) -k *.blood; two words"
  local row flag target
  for row in "--test-arg|[--json] [test]" "--lint-arg|blood [lint]" "--build-arg|blood [build]" \
    "--entry|blood [build]"; do
    flag="${row%%|*}"
    target="${row#*|}"
    build "passthrough ${flag}" "${ALL_STEPS}" -- "${flag}" "${value}"
    check "${flag} goes verbatim to ${target} only" 0 routed_to "${value}" "${target}"
  done
  build "repeated" test -- --test-arg -k --test-arg one
  check "repeated values keep their order" 0 called "blood [--json] [test] [-k] [one]"
}

# reject_case <label> <expected error> <args...>
reject_case() {
  local label="$1" message="$2"
  shift 2
  new_case
  run_blood "${label}" -- "$@"
  check "${label}" 1 eval "grep -Fq -- '${message}' '${LAST_STDERR}' && never_ran blood"
}

rejection_cases() {
  local name=(--name "${APP_NAME}")
  reject_case "unknown parameter" "Unknown parameter: --nope" --nope
  reject_case "missing value" "--test-arg requires a value" --test-arg
  reject_case "unknown step" "Unknown command token" --commands check,deploy "${name[@]}"
  reject_case "no step" "at least one of" "${name[@]}"
  reject_case "build without a name" "--name is required" --commands build
  reject_case "path in name" "is invalid" --commands check --name ../escape
  reject_case "dot name" "is invalid" --commands check --name ..
  new_case
  run_blood "bad version" BLOOD_VERSION="1.0;id" -- --commands check
  check "a BLOOD_VERSION that is no version is rejected" 1 never_ran install
  new_case
  run_blood "help" -- --help
  check "--help prints usage and succeeds" 0 printed "Usage: build.sh"
}

# ── test results ─────────────────────────────────────────────────────────────

report_has() { grep -Fq -- "$1" "${REPORT}"; }

# test_case <label> <json> <blood status>
test_case() {
  new_case
  build "$1" test,lint STUB_TEST_JSON="$2" STUB_TEST_STATUS="$3" --
}

result_cases() {
  test_case "passing" "${PASSING}" 0
  check "a passing run writes JUnit" 0 report_has '<testcase name="app.ok" classname="main.blood"/>'

  test_case "failing" "${FAILING}" 1
  check "a failing test stops the build before lint" 1 never_ran "[lint]"
  check "the detail and rerun command are printed" 1 eval \
    "printed '1 != 2 <x>' && printed 'rerun: blood test app.a'"
  check "the report escapes XML and drops control characters" 1 eval \
    "report_has 'app.a &lt;&amp;&gt;&quot; b' && report_has '1 != 2 &lt;x&gt;</failure>'"
  check "the report counts the failure" 1 report_has 'tests="1" failures="1" errors="0"'

  test_case "no tests" "${NO_TESTS}" 2
  check "no tests passes with a warning" 0 eval "printed 'no tests were found' && ran '[lint]'"
  check "no tests still writes a report" 0 report_has 'tests="0"'

  test_case "syntax error" "${BROKEN}" 2
  check "a syntax error with the same exit code fails" 1 eval "printed 'REFUSED request: syntax_error' && never_ran '[lint]'"
  check "the report records the error" 1 report_has 'errors="1"'

  test_case "test that does not compile" "${ILL_TYPED}" 2
  check "a test that does not compile fails with its reason" 1 printed "REFUSED app.bad: type_mismatch"
  check "the other tests stay in the report" 1 eval \
    "report_has 'testcase name=\"app.ok\"' && report_has 'tests=\"2\" failures=\"0\" errors=\"1\"'"

  test_case "unreadable, passing" "${UNUSABLE}" 0
  check "an unreadable report warns and passes on exit 0" 0 printed "no test report"
  check "no report is written from it" 0 test ! -e "${REPORT}"
  test_case "unreadable, failing" "${UNUSABLE}" 2
  check "an unreadable report fails the build" 1 printed "blood test failed"

  new_case
  mkdir -p -- "${ARTIFACTS}/test-results"
  echo stale > "${REPORT}"
  build "stale report" test STUB_TEST_JSON="${UNUSABLE}" --
  check "a report from an earlier build is removed" 0 test ! -e "${REPORT}"

  new_case
  build "failing check" check,test STUB_FAIL_ON=check --
  check "a failing check stops the build" 1 never_ran "[test]"
}

# ── choosing the compiler ────────────────────────────────────────────────────

latest_install() { called "install [--root] [${BLOOD_HOME_DIR}/.blood] [--version] [latest]"; }
no_install() { never_ran "install ["; }
checked_recently() { [ $(($(date +%s) - $(stat -c '%Y' "${CHECK_DIR}/last-check"))) -lt 60 ]; }
check_time_is() { [ "$(stat -c '%Y' "${CHECK_DIR}/last-check")" -eq "$(date -d "$1" +%s)" ]; }

# uses <version> holds when the build reports that compiler.
uses() { printed "Using blood $1"; }

# baked_case <case> [env...] -- builds in a project with no install of its own.
baked_case() {
  new_case
  build "$1" check "${@:2}"
}

# BLOOD_UPDATE=1 without an install, which older gol versions send from CI.
baked_update_cases() {
  baked_case "update, baked current" BLOOD_UPDATE=1 --
  check "BLOOD_UPDATE=1 with nothing newer uses the image's Blood" 0 eval \
    "no_install && uses ${LATEST} && printed 'No Blood release is newer'"
  check "the lookup is recorded as a check" 0 checked_recently

  baked_case "update, baked ahead" BLOOD_UPDATE=1 STUB_LATEST="${OLDER}" --
  check "BLOOD_UPDATE=1 never goes back to an older release" 0 eval "no_install && uses ${LATEST}"

  baked_case "update, baked outdated" BLOOD_UPDATE=1 STUB_LATEST="${NEWER}" --
  check "BLOOD_UPDATE=1 installs a newer release than the image's" 0 eval \
    "latest_install && uses ${NEWER} && checked_recently"

  baked_case "update, install fails" BLOOD_UPDATE=1 STUB_LATEST="${NEWER}" STUB_INSTALL_FAILS=1 --
  check "a failed install of a newer release fails the build" 1 eval \
    "printed 'network access' && never_ran '[check]'"

  baked_case "update, lookup fails" BLOOD_UPDATE=1 STUB_CURL_FAILS=1 --
  check "a failed lookup leaves the latest release to the installer" 0 eval \
    "latest_install && uses ${LATEST} && checked_recently"

  baked_case "update, offline" BLOOD_UPDATE=1 STUB_CURL_FAILS=1 STUB_INSTALL_FAILS=1 --
  check "BLOOD_UPDATE=1 fails when neither finds the latest release" 1 eval \
    "latest_install && printed 'network access' && never_ran '[check]'"
}

# The image's Blood comes from the default repository.
other_repo_cases() {
  local variable
  for variable in BLOOD_TOOLCHAIN_REPO BLOOD_RELEASE_REPO; do
    baked_case "update, ${variable}" BLOOD_UPDATE=1 "${variable}=${OTHER_REPO}" --
    check "BLOOD_UPDATE=1 with ${variable} installs from that repository" 0 eval \
      "latest_install && never_ran curl"

    baked_case "version, ${variable}" BLOOD_VERSION="${LATEST}" "${variable}=${OTHER_REPO}" --
    check "BLOOD_VERSION of the image's number with ${variable} is installed" 0 called \
      "install [--root] [${BLOOD_HOME_DIR}/.blood] [--version] [${LATEST}] [--no-default]"
  done

  baked_case "default repository named" BLOOD_VERSION="${LATEST}" BLOOD_TOOLCHAIN_REPO=anomalyco/blood --
  check "naming the default repository keeps the image's Blood" 0 no_install

  baked_case "other repository, nothing asked" BLOOD_TOOLCHAIN_REPO="${OTHER_REPO}" --
  check "without BLOOD_VERSION or BLOOD_UPDATE the image's Blood is used" 0 eval "no_install && never_ran curl"
}

# The image's version is read whatever the project pins.
baked_pin_cases() {
  baked_case "pinned, update" BLOOD_UPDATE=1 STUB_PIN="${OLDER}" --
  check "a pin does not change the image's version for BLOOD_UPDATE=1" 0 no_install

  baked_case "pinned, version" BLOOD_VERSION="${LATEST}" STUB_PIN="${OLDER}" --
  check "a pin does not change the image's version for BLOOD_VERSION" 0 no_install
}

baked_cases() {
  baked_case "nothing installed" --
  check "with nothing installed the image's Blood is used" 0 eval \
    "uses ${LATEST} && no_install && never_ran curl"
  check "nothing is recorded or installed under HOME" 0 eval \
    "test ! -e '${CHECK_DIR}/last-check' && test ! -e '${BLOOD_HOME_DIR}/.blood'"

  baked_case "nothing installed, offline" STUB_INSTALL_FAILS=1 STUB_CURL_FAILS=1 --
  check "with nothing installed no network is needed" 0 eval "uses ${LATEST} && never_ran curl"

  new_case
  add_version "${OLDER}"
  rm -- "${BLOOD_HOME_DIR}/.blood/default/std-store/sysroot.k2"
  build "incomplete default" check --
  check "an incomplete default falls back to the image's Blood" 0 eval "uses ${LATEST} && no_install"

  new_case
  rm -- "${BAKED_INSTALL}/std-store/sysroot.k2"
  build "incomplete image" check --
  check "an image without a complete Blood fails" 1 printed "no complete Blood install"

  baked_update_cases
  other_repo_cases
  baked_pin_cases
}

own_install_cases() {
  new_case
  add_version "${OLDER}"
  checked_at "now"
  build "own before image" check --
  check "a complete default wins over the image's Blood" 0 eval "uses ${OLDER} && no_install && never_ran curl"
  check "a reused copy says when it was checked" 0 printed "Last checked for a newer Blood release:"

  build "forced update" check BLOOD_UPDATE=1 --
  check "BLOOD_UPDATE=1 installs although no check is due" 0 eval "latest_install && uses ${LATEST}"

  checked_at "2 days ago"
  build "stale check" check --
  check "a check over 24 hours old installs the latest" 0 eval "latest_install && checked_recently"

  checked_at "2000-01-01 00:00 UTC"
  build "offline daily check" check STUB_INSTALL_FAILS=1 --
  check "a failed daily check warns and builds" 0 eval \
    "printed 'using the installed version' && ran 'blood [check]'"
  check "a failed check does not count" 0 check_time_is "2000-01-01 00:00 UTC"

  build "offline update" check BLOOD_UPDATE=1 STUB_INSTALL_FAILS=1 --
  check "a failed BLOOD_UPDATE fails the build" 1 printed "network access"

  new_case
  add_version "${LATEST}"
  build "not recorded" check --
  check "a check that is not recorded is due" 0 latest_install

  local version
  for version in 1 2 3 4; do add_version "0.0.${version}"; done
  build "five versions" check --
  check "five versions are not mentioned" 0 eval '! printed "versions are installed"'
  add_version 0.0.5
  build "six versions" check --
  check "more than five versions are mentioned" 0 printed "6 Blood versions are installed"
}

pinned_version_cases() {
  new_case
  add_version "${LATEST}"
  checked_at "2000-01-01 00:00 UTC"
  build "BLOOD_VERSION" check BLOOD_VERSION="v${OLDER}" BLOOD_UPDATE=1 --
  check "BLOOD_VERSION installs without changing the default" 0 called \
    "install [--root] [${BLOOD_HOME_DIR}/.blood] [--version] [${OLDER}] [--no-default]"
  check "BLOOD_VERSION is the version used" 0 uses "${OLDER}"
  check "BLOOD_VERSION leaves the check time alone" 0 check_time_is "2000-01-01 00:00 UTC"
  build "BLOOD_VERSION present" check BLOOD_VERSION="${OLDER}" --
  check "an installed BLOOD_VERSION is not installed again" 0 no_install

  new_case
  add_version "${OLDER}"
  add_host_install "${OLDER}"
  build "BLOOD_VERSION of the image" check BLOOD_VERSION="v${LATEST}" BLOOD_UPDATE=1 --
  check "BLOOD_VERSION of the image's Blood installs nothing" 0 eval \
    "uses ${LATEST} && no_install && never_ran curl"
}

host_install_cases() {
  new_case
  add_version "${NEWER}"
  add_host_install "${OLDER}"
  build "host, first check" check --
  check "a host install is used, not installed over" 0 eval "no_install && printed 'Using blood ${OLDER}'"
  check "the daily check says a newer release exists" 0 printed "Blood ${LATEST} is available"
  build "host, reused" check --
  check "a host install is not checked again within a day" 0 never_ran curl

  checked_at "2000-01-01 00:00 UTC"
  build "host, offline" check STUB_CURL_FAILS=1 --
  check "a failed host check warns and builds" 0 eval \
    "printed 'could not check' && check_time_is '2000-01-01 00:00 UTC'"

  build "host, current" check STUB_LATEST="${OLDER}" --
  check "a current host install has no note" 0 eval '! printed "is available"'

  build "host, update" check BLOOD_UPDATE=1 --
  check "BLOOD_UPDATE is refused for a host install" 1 printed "managed outside golem"

  build "host, BLOOD_VERSION" check BLOOD_VERSION="0.0.26" --
  check "BLOOD_VERSION installs inside the container" 0 ran "[--version] [0.0.26] [--no-default]"

  rm -- "${CASE_DIR}/host/v${OLDER}/std-store/sysroot.k2"
  build "host, incomplete" check --
  check "an incomplete host install fails" 1 printed "no complete Blood install"
}

# ── lock files ───────────────────────────────────────────────────────────────

# write_lock <url> <release>
write_lock() {
  printf 'Lock {\n  deps: [\n    LockedDep {\n      url: "%s"\n      ref: "refs/tags/v%s"\n    }\n  ]\n}\n' \
    "$1" "$2" > "${PROJECT}/package.lock"
  cp -- "${PROJECT}/package.lock" "${CASE_DIR}/package.lock.expected"
}

lock_unchanged() { cmp -s "${PROJECT}/package.lock" "${CASE_DIR}/package.lock.expected"; }

lock_cases() {
  new_case
  write_lock "${OFFICIAL_URL}" "${OLDER}"
  build "stale lock" "${ALL_STEPS}" STUB_FAIL_ON=fetch --
  check "a lock from another release is updated" 0 in_order "[pkg] [fetch]" "[pkg] [update]" "blood [check]"
  check "the update is reported with both versions" 0 eval "printed '${OLDER}' && printed 'this build uses ${LATEST}'"
  check "the original lock is put back" 0 lock_unchanged

  new_case
  write_lock "${OFFICIAL_URL}" "${OLDER}"
  build "stale lock, failing step" check STUB_FAIL_ON="fetch check" --
  check "the lock is put back after a failing step" 1 eval "ran '[update]' && lock_unchanged"

  new_case
  write_lock "${OFFICIAL_URL}" "${LATEST}"
  build "current lock" check STUB_FAIL_ON=fetch --
  check "any other fetch failure fails the build" 1 eval "never_ran '[update]' && lock_unchanged"

  new_case
  write_lock "https://github.com/someone/lib.git" "${OLDER}"
  build "third-party tag" check STUB_FAIL_ON=fetch --
  check "a third-party tag is not a Blood release" 1 never_ran "[update]"
}

main() {
  setup_blood_stubs
  order_cases
  passthrough_cases
  rejection_cases
  result_cases
  baked_cases
  own_install_cases
  pinned_version_cases
  host_install_cases
  lock_cases
  printf 'Summary: %d passed, %d failed\n' "${pass_count}" "${fail_count}"
  [ "${fail_count}" -eq 0 ]
}

main "$@"
