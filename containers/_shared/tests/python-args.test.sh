#!/bin/bash
#
# Argument tests for containers/build-python/build-python.sh, run on the host
# with stub python, uv and poetry: every value reaches exactly its own tool as
# the bytes the caller wrote, the build-system and lockfile rules reject what
# they should, and the mounted project is left as it was found. The image itself
# is covered by containers/build-python/tests/smoke.sh.
#
# Usage: containers/_shared/tests/python-args.test.sh
set -uo pipefail

# The harness (run_script, pass/fail counters).
# shellcheck source-path=SCRIPTDIR source=entrypoint-args.test.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/entrypoint-args.test.sh"

readonly PYTHON_SCRIPT="${REPO_ROOT}/containers/build-python/build-python.sh"
readonly PYPROJECT_TEXT='[project]
name = "my-app"
version = "0.1.0"'
readonly APP_NAME="my-app"
readonly VERSION="1.2.3"
readonly NO_TESTS_STATUS=5

PROJECT=""
ARTIFACTS=""
VENV_DIR=""
project_count=0

# One logged line per call: tool [arg] [arg]. STUB_FAIL_ON=<argument> fails that
# invocation with STUB_FAIL_STATUS; the version commands rewrite pyproject.toml
# and 'python -' answers the console-script query with STUB_SCRIPT_SPEC.
setup_python_stubs() {
  setup
  VENV_DIR="${TMP_ROOT}/venv"
  local tool
  for tool in python uv poetry; do
    cat > "${STUB_DIR}/${tool}" <<'STUB'
#!/usr/bin/env bash
tool="${0##*/}"
if [ "$1" = "--version" ]; then echo "Python 3.99"; exit 0; fi
line="${tool}"
for arg in "$@"; do line+=" [${arg}]"; done
printf '%s\n' "${line}" >> "${ARGV_LOG:?}"
case "${tool} $1 ${2:-}" in
  "python -m venv") mkdir -p "${!#}/bin" && cp "$0" "${!#}/bin/python" ;;
  "python - "*) cat > /dev/null; printf '%s' "${STUB_SCRIPT_SPEC:-}" ;;
  "uv version "* | "poetry version "*) printf '# rewritten\n' >> pyproject.toml ;;
esac
for arg in "$@"; do
  [ "${arg}" = "${STUB_FAIL_ON:-}" ] && exit "${STUB_FAIL_STATUS:-42}"
done
exit 0
STUB
    chmod +x "${STUB_DIR}/${tool}"
  done
}

# new_project <file...> makes an empty project holding the named files;
# pyproject.toml gets a [project] table and pyproject.poetry a [tool.poetry] one.
new_project() {
  project_count=$((project_count + 1))
  PROJECT="${TMP_ROOT}/project-${project_count}"
  ARTIFACTS="${PROJECT}/artifacts"
  mkdir -p -- "${PROJECT}"
  local file
  for file in "$@"; do
    mkdir -p -- "$(dirname -- "${PROJECT}/${file}")"
    case "${file}" in
      pyproject.toml) printf '%s\n' "${PYPROJECT_TEXT}" > "${PROJECT}/${file}" ;;
      pyproject.poetry) printf '[tool.poetry]\n' > "${PROJECT}/pyproject.toml" ;;
      */) mkdir -p -- "${PROJECT}/${file}" ;;
      *) : > "${PROJECT}/${file}" ;;
    esac
  done
}

# run_py <case> [env assignments...] -- [args...] runs the wrapper on PROJECT.
run_py() {
  local case_name="$1" envs=()
  shift
  while [ "$1" != "--" ]; do envs+=("$1"); shift; done
  shift
  run_script "${case_name}" "${PYTHON_SCRIPT}" \
    BUILD_ARTIFACTS_DIR="${ARTIFACTS}" BUILD_VENV_DIR="${VENV_DIR}" TMPDIR="${TMP_ROOT}" \
    UV_CACHE_DIR="${TMP_ROOT}/uv-cache" PIP_CACHE_DIR="${TMP_ROOT}/pip-cache" \
    POETRY_CACHE_DIR="${TMP_ROOT}/poetry-cache" ${envs[@]+"${envs[@]}"} \
    -- --workdir "${PROJECT}" "$@"
}

# build <case> <steps> [args...] is a successful-path run with the usual flags.
build() {
  local case_name="$1" steps="$2"
  shift 2
  run_py "${case_name}" -- --commands "${steps}" --version "${VERSION}" --name "${APP_NAME}" "$@"
}

called() { grep -Fxq -- "$1" "${ARGV_LOG}"; }
call_containing() { grep -F -- "$1" "${ARGV_LOG}"; }
call_line() { grep -nF -- "$1" "${ARGV_LOG}" | head -n 1 | cut -d: -f1; }
ran_install() { grep -Eq '^(uv \[sync\]|uv \[pip\]|poetry \[install\])' "${ARGV_LOG}"; }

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

# in_order <substring...> holds when the calls happened in this order.
in_order() {
  local previous=0 line substring
  for substring in "$@"; do
    line="$(call_line "${substring}")"
    [ -n "${line}" ] && [ "${line}" -gt "${previous}" ] || return 1
    previous="${line}"
  done
}

pyproject_untouched() {
  [ "$(cat "${PROJECT}/pyproject.toml")" = "${PYPROJECT_TEXT}" ] \
    && [ ! -e "${PROJECT}/pyproject.toml.version-backup" ]
}

# ── build systems and steps ──────────────────────────────────────────────────

uv_case() {
  new_project pyproject.toml uv.lock
  build "uv all steps" "wheel, lint,test"
  check "uv runs test, lint, wheel in that order" 0 in_order \
    "uv [version] [--frozen] [${VERSION}]" "uv [sync] [--frozen]" "[pytest]" \
    "[ruff] [check]" "[ruff] [format] [--check]" "uv [build] [--wheel] [--out-dir] [${ARTIFACTS}]"
  check "uv restores pyproject.toml" 0 pyproject_untouched
  build "uv wheel only" wheel
  check "uv skips the dev group without test or lint" 0 called "uv [sync] [--frozen] [--no-dev]"
}

poetry_case() {
  new_project pyproject.poetry poetry.lock dist/keep
  build "poetry wheel" wheel
  check "poetry sets the version, installs main only, builds the wheel" 0 in_order \
    "poetry [version] [${VERSION}]" "poetry [install] [--only] [main]" \
    "poetry [build] [--format] [wheel] [--output] [${ARTIFACTS}]"
  check "poetry leaves the project's dist/ alone" 0 test -e "${PROJECT}/dist/keep"
  build "poetry test" test
  check "poetry installs the dev group for tests" 0 called "poetry [install]"
}

requirements_case() {
  new_project requirements.txt
  build "requirements" test
  check "requirements installs into the venv" 0 called \
    "uv [pip] [install] [--python] [${VENV_DIR}/bin/python] [-r] [requirements.txt]"
  check "requirements sets no version and no editable install" 0 \
    eval '! call_containing "[version]" > /dev/null && ! call_containing "[-e]" > /dev/null'
  new_project requirements.txt setup.py
  build "requirements with setup.py" test
  check "requirements editable-installs a packaged project" 0 called \
    "uv [pip] [install] [--python] [${VENV_DIR}/bin/python] [-e] [.]"
}

pylint_case() {
  new_project requirements.txt
  build "pylint" lint --linter pylint
  check "pylint runs pylint then black --check" 0 in_order "[pylint] [.]" "[black] [--check]"
}

marker_case() {
  new_project requirements.txt
  build "marker" test --pytest-marker "smoke and not slow"
  check "--pytest-marker reaches pytest as one element" 0 \
    call_containing "[-m] [smoke and not slow]"
}

# source_target_case <label> <expected target> <dir...>
source_target_case() {
  local label="$1" want="$2"
  shift 2
  new_project requirements.txt "$@"
  build "target ${label}" test,lint
  check "coverage and lint target ${label}" 0 \
    eval "call_containing '[--cov=${want}]' > /dev/null && call_containing '[.git] [${want}]' > /dev/null"
}

# ── pass-through arguments ───────────────────────────────────────────────────

# routed_to <value> <call substring> holds when exactly that one call got the
# value, unchanged, and nothing evaluated it.
routed_to() {
  [ "$(grep -cF -- "[$1]" "${ARGV_LOG}")" -eq 1 ] \
    && grep -Fq -- "$2" <<< "$(call_containing "[$1]")" \
    && [ ! -e "${EXEC_MARKER}" ]
}

passthrough_cases() {
  new_project pyproject.toml uv.lock main.py
  local value="\$(touch ${EXEC_MARKER}) -k *.toml; two words"
  local row flag target
  for row in "--install-arg|uv [sync]" "--test-arg|[pytest]" "--lint-arg|[ruff] [check]" \
    "--wheel-arg|uv [build]" "--onefile-arg|[PyInstaller]"; do
    flag="${row%%|*}"
    target="${row#*|}"
    build "passthrough ${flag}" test,lint,wheel,onefile "${flag}" "${value}"
    check "${flag} goes verbatim to ${target} only" 0 routed_to "${value}" "${target}"
  done
}

# ── onefile ──────────────────────────────────────────────────────────────────

wrapper_has() { grep -Fq -- "$1" "${TMP_ROOT}/my_app_pyi_entry.py"; }
entry_is() { grep -Fq -- "[$1]" <<< "$(call_containing "[PyInstaller]")"; }

onefile_cases() {
  new_project pyproject.toml uv.lock
  run_py "script function" STUB_SCRIPT_SPEC="my_app.cli:Group.main" -- \
    --commands onefile --name "${APP_NAME}"
  check "a console script becomes the entry wrapper" 0 entry_is "${TMP_ROOT}/my_app_pyi_entry.py"
  check "the wrapper resolves a dotted function" 0 wrapper_has '"Group.main".split'

  run_py "script module" STUB_SCRIPT_SPEC="my_app.cli" -- --commands onefile --name "${APP_NAME}"
  check "a module-only script runs as a module" 0 wrapper_has 'run_module("my_app.cli"'

  local candidate
  for candidate in my_app/__main__.py src/my_app/__main__.py my_app/main.py \
    src/my_app/main.py main.py __main__.py; do
    new_project pyproject.toml uv.lock "${candidate}"
    build "entry ${candidate}" onefile
    check "onefile falls back to ${candidate}" 0 entry_is "${candidate}"
  done

  new_project pyproject.toml uv.lock
  build "no entry" onefile
  check "onefile without an entry point fails" 1 \
    grep -Fq "Could not determine a PyInstaller entry point" "${LAST_STDERR}"
}

# ── failures ─────────────────────────────────────────────────────────────────

step_failure_cases() {
  new_project requirements.txt
  run_py "no tests" STUB_FAIL_ON=pytest STUB_FAIL_STATUS="${NO_TESTS_STATUS}" -- \
    --commands test,lint --name "${APP_NAME}"
  check "pytest exit 5 (no tests) is tolerated" 0 call_containing "[ruff]"

  run_py "failing tests" STUB_FAIL_ON=pytest -- --commands test,lint --name "${APP_NAME}"
  check "a failing test stops the build before lint" 1 \
    eval '! call_containing "[ruff]" > /dev/null'

  new_project pyproject.toml uv.lock
  run_py "failing lint" STUB_FAIL_ON=ruff -- --commands lint,wheel --version "${VERSION}" \
    --name "${APP_NAME}"
  check "a failing lint stops the build before the wheel" 42 \
    eval '! call_containing "uv [build]" > /dev/null'
  check "pyproject.toml is restored after a failure" 42 pyproject_untouched

  run_py "failing install" STUB_FAIL_ON=sync -- --commands test --name "${APP_NAME}"
  check "a failing install names the image's Python" 1 \
    grep -Fq "must allow the image's Python 3.99" "${LAST_STDERR}"

  : > "${PROJECT}/pyproject.toml.version-backup"
  build "stale backup" wheel
  check "an existing backup is never overwritten" 1 \
    grep -Fq "Refusing to overwrite" "${LAST_STDERR}"
}

rejected() {
  grep -Fq -- "$1" "${LAST_STDERR}" && ! ran_install
}

# reject_case <label> <project files> <expected error> <args...>
reject_case() {
  local label="$1" files="$2" message="$3"
  shift 3
  # Word splitting is how the table lists several files.
  # shellcheck disable=SC2086
  new_project ${files}
  run_py "${label}" -- "$@"
  check "${label}" 1 rejected "${message}"
}

rejection_cases() {
  local name=(--name "${APP_NAME}")
  local lock="pyproject.toml uv.lock"
  reject_case "unknown parameter" "${lock}" "Unknown parameter: --nope" --nope
  reject_case "missing value" "${lock}" "--test-arg requires a value" --test-arg
  reject_case "unknown step" "${lock}" "Unknown command token 'deploy'" --commands test,deploy "${name[@]}"
  reject_case "unknown linter" "${lock}" "Invalid --linter" --linter flake8 "${name[@]}"
  reject_case "unknown build system" "${lock}" "Invalid --build-system" --build-system pdm "${name[@]}"
  reject_case "missing name" "${lock}" "--name is required" --commands test
  reject_case "path in name" "${lock}" "is invalid" --name ../escape
  reject_case "mixed project" "pyproject.toml requirements.txt" \
    "Found both pyproject.toml and requirements.txt" "${name[@]}"
  reject_case "lockless project" "pyproject.toml" "Found pyproject.toml but no lockfile" "${name[@]}"
  reject_case "empty project" "" "Could not detect a build system" "${name[@]}"
  reject_case "uv without a lock" "pyproject.toml" "requires a committed uv.lock" \
    --build-system uv "${name[@]}"
  reject_case "poetry without a lock" "pyproject.poetry" "requires a committed poetry.lock" \
    "${name[@]}"
  reject_case "requirements wheel" "requirements.txt" "supports validation only" \
    --commands wheel "${name[@]}"
  reject_case "requirements beside pyproject" "pyproject.toml" "cannot be combined" \
    --build-system requirements "${name[@]}"
  reject_case "requirements without the file" "" "requires a requirements.txt" \
    --build-system requirements "${name[@]}"
}

help_case() {
  new_project requirements.txt
  run_py "help" -- --help
  check "--help prints usage and succeeds" 0 grep -Fq "Usage: build-python.sh" "${LAST_STDOUT}"
}

main() {
  setup_python_stubs
  uv_case
  poetry_case
  requirements_case
  pylint_case
  marker_case
  source_target_case "src/<name>" src/my_app src/my_app/
  source_target_case "<name>" my_app my_app/
  source_target_case "src" src src/
  source_target_case "the project root" .
  passthrough_cases
  onefile_cases
  step_failure_cases
  rejection_cases
  help_case
  printf 'Summary: %d passed, %d failed\n' "${pass_count}" "${fail_count}"
  [ "${fail_count}" -eq 0 ]
}

main "$@"
