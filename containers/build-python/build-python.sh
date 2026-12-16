#!/bin/bash
#
# build-python wrapper: installs the mounted project's locked dependencies into
# a throwaway venv and runs the requested steps. Arguments are only ever passed
# to the tools as argv elements; none is evaluated by a shell.
#
# Steps run in a fixed order (test, lint, wheel, onefile) after the dependency
# install. A pyproject.toml project must commit uv.lock or poetry.lock;
# requirements.txt is honoured only without a pyproject.toml, for test and lint.
# See usage() and containers/build-python/README.md.
set -euo pipefail

readonly DEFAULT_WORKDIR="/app"
# Outputs stay under one tree whatever --workdir says. Both directories are
# overridable so the argument tests can run on a host.
readonly ARTIFACTS_DIR="${BUILD_ARTIFACTS_DIR:-/app/artifacts}"
readonly TEST_RESULTS_DIR="${ARTIFACTS_DIR}/test-results"
readonly VENV="${BUILD_VENV_DIR:-/tmp/venv}"
readonly PY="${VENV}/bin/python"
readonly PYTEST_CACHE_DIR="/tmp/pytest_cache"
readonly PYI_WORK="/tmp/pyi-work"
readonly PYI_SPEC="/tmp"
readonly PYPROJECT="pyproject.toml"
readonly REQUIREMENTS="requirements.txt"
readonly UV_LOCK="uv.lock"
readonly POETRY_LOCK="poetry.lock"
readonly LINT_SKIP_DIRS=(artifacts cache dist build .venv .git)
readonly BLACK_SKIP_PATTERN='/(artifacts|cache|dist|build|\.venv|\.git)/'

COMMANDS=""
VERSION=""
NAME=""
BUILD_SYSTEM="auto"
BUILD_SYS=""
LINTER="ruff"
PYTEST_MARKER=""
WORKDIR="${DEFAULT_WORKDIR}"
WANT_TEST=0
WANT_LINT=0
WANT_WHEEL=0
WANT_ONEFILE=0
PYPROJECT_BACKUP=""
# Pass-through channels, each forwarded to exactly one tool.
INSTALL_ARGS=()
TEST_ARGS=()
LINT_ARGS=()
WHEEL_ARGS=()
ONEFILE_ARGS=()

usage() {
  cat <<'USAGE'
Usage: build-python.sh --commands <csv> --version <ver> --name <name> \
                       --build-system <uv|poetry|requirements|auto> \
                       [--linter <ruff|pylint>] [--pytest-marker <expr>] [--workdir <dir>] \
                       [--install-arg <v>] [--test-arg <v>] [--lint-arg <v>] \
                       [--wheel-arg <v>] [--onefile-arg <v>]

  --commands       Comma-separated build steps, run in fixed order
                   (test -> lint -> wheel -> onefile). A dependency install
                   always runs first.
  --version        Package version applied before building distributables.
  --name           Distribution / binary name (lint target + PyInstaller name).
  --build-system   uv | poetry | requirements | auto (auto detects from the repo).
                   A pyproject.toml without a committed uv.lock/poetry.lock is
                   rejected; requirements.txt is honoured only when no
                   pyproject.toml is present and supports test and lint only.
  --linter         ruff (default) | pylint. ruff runs ruff check + ruff format
                   --check; pylint runs pylint + black --check.
  --pytest-marker  Optional pytest marker expression (pytest -m <expr>).
  --workdir        Project directory to build in (default: /app).

Pass-through arguments (repeatable, one value per occurrence, forwarded
verbatim and in order). An unrecognised argument is an error.

  --install-arg <v>  -> uv sync / poetry install / uv pip install
  --test-arg <v>     -> pytest
  --lint-arg <v>     -> ruff check OR pylint (not the ruff format / black step)
  --wheel-arg <v>    -> uv build / poetry build
  --onefile-arg <v>  -> PyInstaller

Values for a step that --commands did not request are ignored.

Examples:
  build-python.sh --commands test,lint --version 1.2.3 --name myproj --build-system uv
  build-python.sh --commands test,lint,wheel --version 1.2.3 --name myproj --build-system poetry
  build-python.sh --commands test,onefile --version 1.2.3 --name mytool --build-system uv \
                  --test-arg -x --onefile-arg --collect-all=mytool
USAGE
  exit "${1:-1}"
}

log() { printf '==> %s\n' "$*"; }

die() {
  printf 'ERROR: %s\n' "$*" >&2
  exit 1
}

# Fail with a consistent message when an option is missing its value.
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
      --version) require_arg_value "$1" "$#"; VERSION="$2"; shift 2 ;;
      --name) require_arg_value "$1" "$#"; NAME="$2"; shift 2 ;;
      --build-system) require_arg_value "$1" "$#"; BUILD_SYSTEM="$2"; shift 2 ;;
      --linter) require_arg_value "$1" "$#"; LINTER="$2"; shift 2 ;;
      --pytest-marker) require_arg_value "$1" "$#"; PYTEST_MARKER="$2"; shift 2 ;;
      --workdir) require_arg_value "$1" "$#"; WORKDIR="$2"; shift 2 ;;
      --install-arg) require_arg_value "$1" "$#"; INSTALL_ARGS+=("$2"); shift 2 ;;
      --test-arg) require_arg_value "$1" "$#"; TEST_ARGS+=("$2"); shift 2 ;;
      --lint-arg) require_arg_value "$1" "$#"; LINT_ARGS+=("$2"); shift 2 ;;
      --wheel-arg) require_arg_value "$1" "$#"; WHEEL_ARGS+=("$2"); shift 2 ;;
      --onefile-arg) require_arg_value "$1" "$#"; ONEFILE_ARGS+=("$2"); shift 2 ;;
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
      test) WANT_TEST=1 ;;
      lint) WANT_LINT=1 ;;
      wheel) WANT_WHEEL=1 ;;
      onefile) WANT_ONEFILE=1 ;;
      *) die "Unknown command token '${token}' (expected test, lint, wheel or onefile)." ;;
    esac
  done
}

wants_distributable() { [ "${WANT_WHEEL}" -eq 1 ] || [ "${WANT_ONEFILE}" -eq 1 ]; }

# Dev-group dependencies are needed by validation only.
wants_dev() { [ "${WANT_TEST}" -eq 1 ] || [ "${WANT_LINT}" -eq 1 ]; }

validate_linter() {
  case "${LINTER}" in
    ruff | pylint) ;;
    *) die "Invalid --linter '${LINTER}' (expected ruff or pylint)." ;;
  esac
}

enter_workdir() {
  [ -n "${NAME}" ] || die "--name is required (used as the lint/coverage target and wheel/onefile name). Pass --name <project>."
  case "${NAME}" in
    *[!A-Za-z0-9._-]*)
      die "--name '${NAME}' is invalid. Use only letters, digits, '.', '_' or '-' (no whitespace or path separators)." ;;
  esac
  [ -d "${WORKDIR}" ] || die "Working directory '${WORKDIR}' does not exist. Mount your project at /app."
  cd "${WORKDIR}" || die "Cannot cd into '${WORKDIR}'."
  # Absolute, so later ${WORKDIR} references survive a relative --workdir.
  WORKDIR="$(pwd)"
}

has_poetry_table() { [ -f "${PYPROJECT}" ] && grep -q '^\[tool\.poetry\]' "${PYPROJECT}"; }

detect_build_system() {
  if [ -f "${UV_LOCK}" ]; then
    echo uv
  elif [ -f "${POETRY_LOCK}" ] || has_poetry_table; then
    echo poetry
  elif [ -f "${PYPROJECT}" ]; then
    die "Found pyproject.toml but no lockfile (uv.lock or poetry.lock). Create and commit a lockfile before building: run 'uv lock' (recommended) or 'poetry lock', validate locally, and commit it. This guarantees reproducible, pre-validated builds."
  elif [ -f "${REQUIREMENTS}" ]; then
    echo requirements
  else
    die "Could not detect a build system (no uv.lock, poetry.lock, pyproject.toml or requirements.txt found). Pass --build-system explicitly."
  fi
}

validate_requirements_system() {
  [ ! -f "${PYPROJECT}" ] ||
    die "requirements.txt builds are legacy and cannot be combined with pyproject.toml. Migrate to uv ('uv lock') or remove pyproject.toml."
  [ -f "${REQUIREMENTS}" ] || die "--build-system requirements requires a requirements.txt file."
  if wants_distributable; then
    die "The legacy requirements build system supports validation only (test, lint). Building a wheel or onefile requires uv or poetry: migrate to uv (run 'uv init' and 'uv lock', then commit uv.lock) or poetry, and re-run with --build-system uv|poetry."
  fi
}

resolve_build_system() {
  # Checked before detection, so 'auto' reports the migration guidance.
  if [ -f "${PYPROJECT}" ] && [ -f "${REQUIREMENTS}" ]; then
    die "Found both pyproject.toml and requirements.txt. Migrate to uv: remove requirements.txt and commit a uv.lock ('uv lock'). If you must keep a legacy requirements.txt build, remove pyproject.toml instead. Mixing the two is not supported."
  fi
  case "${BUILD_SYSTEM}" in
    uv | poetry | requirements) BUILD_SYS="${BUILD_SYSTEM}" ;;
    auto) BUILD_SYS="$(detect_build_system)" ;;
    *) die "Invalid --build-system '${BUILD_SYSTEM}' (expected uv|poetry|requirements|auto)." ;;
  esac
  log "Resolved build system: ${BUILD_SYS} (requested: ${BUILD_SYSTEM})"
}

# Enforces the lockfile policy for the resolved (or requested) build system.
validate_build_system() {
  case "${BUILD_SYS}" in
    uv)
      [ -f "${UV_LOCK}" ] || die "--build-system uv requires a committed uv.lock. Run 'uv lock' locally, validate, and commit it before building."
      ;;
    poetry)
      [ -f "${POETRY_LOCK}" ] || die "--build-system poetry requires a committed poetry.lock. Run 'poetry lock' locally, validate, and commit it before building."
      ;;
    requirements) validate_requirements_system ;;
  esac
}

# The system site-packages are read-only for the build user, so dependencies go
# into a writable venv that inherits the image's tools. Caches stay under /app
# or /tmp, which the build user can write.
setup_venv() {
  export UV_CACHE_DIR="${UV_CACHE_DIR:-/app/cache/uv}"
  export PIP_CACHE_DIR="${PIP_CACHE_DIR:-/app/cache/pip}"
  export POETRY_CACHE_DIR="${POETRY_CACHE_DIR:-/app/cache/pypoetry}"
  # Keeps ruff's cache out of the mounted project.
  export RUFF_CACHE_DIR="${RUFF_CACHE_DIR:-/tmp/ruff_cache}"
  mkdir -p "${TEST_RESULTS_DIR}" "${UV_CACHE_DIR}" "${PIP_CACHE_DIR}" "${POETRY_CACHE_DIR}"

  log "Creating build virtualenv at ${VENV} (inherits image tooling)"
  python -m venv --clear --system-site-packages "${VENV}"
  export VIRTUAL_ENV="${VENV}"
  export PATH="${VENV}/bin:${PATH}"
  export UV_PROJECT_ENVIRONMENT="${VENV}"
  export POETRY_VIRTUALENVS_CREATE=false
}

# shellcheck disable=SC2329 # invoked by the EXIT trap in backup_pyproject
restore_pyproject() {
  if [ -f "${PYPROJECT_BACKUP}" ]; then
    log "Restoring original pyproject.toml"
    mv -f "${PYPROJECT_BACKUP}" "${WORKDIR}/${PYPROJECT}"
  fi
}

# The version commands rewrite the mounted pyproject.toml, so keep a copy to
# put back however we exit.
backup_pyproject() {
  [ -f "${PYPROJECT}" ] || return 0
  local backup="${WORKDIR}/${PYPROJECT}.version-backup"
  [ ! -e "${backup}" ] || die "Refusing to overwrite existing ${backup}. Remove it and retry."
  log "Backing up original pyproject.toml"
  cp "${WORKDIR}/${PYPROJECT}" "${backup}"
  PYPROJECT_BACKUP="${backup}"
  trap restore_pyproject EXIT
}

# Only reached for uv and poetry: requirements builds have no distributable.
set_version() {
  [ -n "${VERSION}" ] || return 0
  export SETUPTOOLS_SCM_PRETEND_VERSION="${VERSION}"
  backup_pyproject
  log "Setting package version to ${VERSION}"
  local fallback="relying on SETUPTOOLS_SCM_PRETEND_VERSION=${VERSION}"
  if [ "${BUILD_SYS}" = "uv" ]; then
    # --frozen: rewrite [project].version without touching uv.lock.
    uv version --frozen "${VERSION}" 2>/dev/null || log "uv could not set the version directly; ${fallback}"
  else
    poetry version "${VERSION}" || log "poetry could not set the version directly; ${fallback}"
  fi
}

# The image carries one interpreter, the one its tools are installed for.
python_hint() {
  printf "The project's requires-python (and any .python-version) must allow the image's %s." \
    "$(python --version 2>&1)"
}

install_uv() {
  local args=(--frozen)
  wants_dev || args+=(--no-dev)
  args+=(${INSTALL_ARGS[@]+"${INSTALL_ARGS[@]}"})
  uv sync "${args[@]}" ||
    die "uv sync ${args[*]} failed. Ensure uv.lock is committed and in sync with pyproject.toml (run 'uv lock' locally and commit it). $(python_hint)"
}

install_poetry() {
  local args=()
  wants_dev || args+=(--only main)
  args+=(${INSTALL_ARGS[@]+"${INSTALL_ARGS[@]}"})
  poetry install ${args[@]+"${args[@]}"} ||
    die "poetry install ${args[*]-} failed. Ensure poetry.lock is committed and in sync with pyproject.toml (run 'poetry lock' locally and commit it). $(python_hint)"
}

has_build_metadata() { [ -f "${PYPROJECT}" ] || [ -f setup.py ] || [ -f setup.cfg ]; }

install_requirements() {
  uv pip install --python "${PY}" -r "${REQUIREMENTS}" ${INSTALL_ARGS[@]+"${INSTALL_ARGS[@]}"}
  # Install the project too when it has build metadata, so imports and console
  # scripts resolve. Best effort, so --install-arg values are not forwarded.
  if has_build_metadata; then
    uv pip install --python "${PY}" -e . 2>/dev/null ||
      log "Could not editable-install the project; continuing with requirements only."
  fi
}

install_deps() {
  log "Installing dependencies (${BUILD_SYS})"
  case "${BUILD_SYS}" in
    uv) install_uv ;;
    poetry) install_poetry ;;
    requirements) install_requirements ;;
  esac
}

# PEP 503 treats '-', '_' and '.' alike; the import name uses underscores.
import_name() {
  local name="${1//-/_}"
  printf '%s\n' "${name//./_}"
}

# The source directory linted and measured for coverage.
source_target() {
  local name candidate
  name="$(import_name "${NAME}")"
  for candidate in "src/${name}" "${name}" src; do
    if [ -d "${candidate}" ]; then
      printf '%s\n' "${candidate}"
      return
    fi
  done
  echo .
}

run_test() {
  log "Running pytest -> ${TEST_RESULTS_DIR}"
  local target args
  target="$(source_target)"
  args=(
    "--junitxml=${TEST_RESULTS_DIR}/junit.xml"
    "--cov=${target}"
    "--cov-report=xml:${TEST_RESULTS_DIR}/coverage.xml"
    -o "cache_dir=${PYTEST_CACHE_DIR}"
    "--ignore=${ARTIFACTS_DIR}"
    "--ignore=${WORKDIR}/cache"
    "--ignore=/app/cache"
  )
  if [ -n "${PYTEST_MARKER}" ]; then
    log "Filtering tests by marker expression: ${PYTEST_MARKER}"
    args+=(-m "${PYTEST_MARKER}")
  fi
  args+=(${TEST_ARGS[@]+"${TEST_ARGS[@]}"})

  local status=0
  "${PY}" -m pytest "${args[@]}" || status=$?
  # Exit 5 is "no tests collected": tolerated for projects without a suite.
  if [ "${status}" -eq 5 ]; then
    log "No tests were collected${PYTEST_MARKER:+ for marker expression \"${PYTEST_MARKER}\"}; treating as success."
    return 0
  fi
  [ "${status}" -eq 0 ] || die "pytest failed (exit ${status})."
}

lint_ruff() {
  local target="$1" dir check_skips=() format_skips=()
  # 'ruff format' has no --extend-exclude, so it takes --exclude.
  for dir in "${LINT_SKIP_DIRS[@]}"; do
    check_skips+=(--extend-exclude "${dir}")
    format_skips+=(--exclude "${dir}")
  done
  log "Running ruff check on '${target}'"
  # Pass-through values go before the target, never as a second path.
  "${PY}" -m ruff check "${check_skips[@]}" ${LINT_ARGS[@]+"${LINT_ARGS[@]}"} "${target}"
  log "Running ruff format --check"
  "${PY}" -m ruff format --check "${format_skips[@]}" .
}

lint_pylint() {
  local target="$1"
  log "Running pylint on '${target}'"
  "${PY}" -m pylint ${LINT_ARGS[@]+"${LINT_ARGS[@]}"} "${target}"
  log "Running black --check"
  "${PY}" -m black --check --exclude "${BLACK_SKIP_PATTERN}" .
}

run_lint() {
  local target
  target="$(source_target)"
  case "${LINTER}" in
    ruff) lint_ruff "${target}" ;;
    pylint) lint_pylint "${target}" ;;
  esac
}

run_wheel() {
  log "Building wheel -> ${ARTIFACTS_DIR}"
  if [ "${BUILD_SYS}" = "uv" ]; then
    uv build --wheel --out-dir "${ARTIFACTS_DIR}" ${WHEEL_ARGS[@]+"${WHEEL_ARGS[@]}"}
  else
    poetry build --format wheel --output "${ARTIFACTS_DIR}" ${WHEEL_ARGS[@]+"${WHEEL_ARGS[@]}"}
  fi
}

# Prints the console script declared in pyproject.toml as module[:function],
# preferring the one named after --name.
script_spec() {
  [ -f "${PYPROJECT}" ] || return 0
  "${PY}" - "${NAME}" <<'PY'
import sys
try:
    import tomllib
except ModuleNotFoundError:
    sys.exit(0)
name = sys.argv[1]
try:
    with open("pyproject.toml", "rb") as fh:
        data = tomllib.load(fh)
except Exception:
    sys.exit(0)
scripts = {}
scripts.update((data.get("project", {}) or {}).get("scripts", {}) or {})
scripts.update(((data.get("tool", {}) or {}).get("poetry", {}) or {}).get("scripts", {}) or {})
if not scripts:
    sys.exit(0)
target = scripts.get(name) or next(iter(scripts.values()))
# Poetry allows a table form {callable = "module:func"}.
if isinstance(target, dict):
    target = target.get("callable") or target.get("reference") or ""
if isinstance(target, str) and target:
    print(target.strip())
PY
}

# Writes the PyInstaller entry script for a module[:function] spec. The static
# 'import <module>' keeps the module visible to PyInstaller's analysis, and the
# function may be a dotted attribute path, so it is resolved with getattr.
write_entry_wrapper() {
  local spec="$1" wrapper="$2" module func
  module="${spec%%:*}"
  func="${spec#*:}"
  if [ "${func}" = "${spec}" ]; then
    printf 'import runpy\n\nif __name__ == "__main__":\n    runpy.run_module("%s", run_name="__main__")\n' \
      "${module}" > "${wrapper}"
  else
    printf 'import %s\n\nif __name__ == "__main__":\n    _t = %s\n    for _p in "%s".split("."):\n        _t = getattr(_t, _p)\n    _t()\n' \
      "${module}" "${module}" "${func}" > "${wrapper}"
  fi
}

# Prints the PyInstaller entry: the console script, else a conventional file.
resolve_entry() {
  local name spec wrapper candidate
  name="$(import_name "${NAME}")"
  spec="$(script_spec)"
  if [ -n "${spec}" ]; then
    wrapper="${TMPDIR:-/tmp}/${name}_pyi_entry.py"
    write_entry_wrapper "${spec}" "${wrapper}" || return 1
    printf '%s\n' "${wrapper}"
    return 0
  fi
  for candidate in "${name}/__main__.py" "src/${name}/__main__.py" \
    "${name}/main.py" "src/${name}/main.py" main.py __main__.py; do
    if [ -f "${candidate}" ]; then
      printf '%s\n' "${candidate}"
      return 0
    fi
  done
  return 1
}

run_onefile() {
  local entry
  entry="$(resolve_entry)" ||
    die "Could not determine a PyInstaller entry point for '${NAME}'. Declare a console script in [project.scripts] / [tool.poetry.scripts], or add ${NAME}/__main__.py or main.py."
  log "Building single-file binary '${NAME}' from '${entry}' -> ${ARTIFACTS_DIR}"
  mkdir -p "${ARTIFACTS_DIR}"
  # Pass-through values go before the entry, never as a second script.
  "${PY}" -m PyInstaller --onefile \
    --name "${NAME}" \
    --distpath "${ARTIFACTS_DIR}" \
    --workpath "${PYI_WORK}" \
    --specpath "${PYI_SPEC}" \
    ${ONEFILE_ARGS[@]+"${ONEFILE_ARGS[@]}"} \
    "${entry}"
}

# Tests run first, so their reports exist even when a later step fails.
run_steps() {
  if [ "${WANT_TEST}" -eq 1 ]; then run_test; fi
  if [ "${WANT_LINT}" -eq 1 ]; then run_lint; fi
  if [ "${WANT_WHEEL}" -eq 1 ]; then run_wheel; fi
  if [ "${WANT_ONEFILE}" -eq 1 ]; then run_onefile; fi
}

main() {
  parse_args "$@"
  parse_commands
  validate_linter
  enter_workdir
  resolve_build_system
  validate_build_system
  setup_venv
  # Before the install, so the project is installed at the requested version.
  if wants_distributable; then set_version; fi
  install_deps
  run_steps
  log "Build complete."
}

main "$@"
