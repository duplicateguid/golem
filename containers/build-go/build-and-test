#!/bin/bash

set -e # Fail on any error

readonly DEFAULT_TEST_TARGET='./...'
readonly TEST_ARG_FLAG='--test-arg'
readonly DEFAULT_TEST_RESULTS_DIR='/app/artifacts/test-results'
TEST_RESULTS_DIR="${TEST_RESULTS_DIR:-${DEFAULT_TEST_RESULTS_DIR}}"

usage() {
  echo "Usage: $0 [build|test|test-only] [options] [extra args...]"
  echo ""
  echo "Commands:"
  echo "  build               Builds the Go application (but does NOT run tests)."
  echo "  test                Builds the Go application and runs tests with coverage."
  echo "  test-only           Runs tests WITHOUT building (for pre-built binaries)."
  echo ""
  echo "Options:"
  echo "  --skip-coverage    Skip coverage calculation when running tests."
  echo "  -ldflags           Linker flags to pass to 'go build'."
  echo "  -o                 Output path for the built binary (default: artifacts/)."
  echo "  ${TEST_ARG_FLAG} <value> Argument to pass to 'go test'. Repeatable, one value each."
  echo ""
  echo "Argument routing:"
  echo "  build       unrecognised args -> 'go build'."
  echo "  test        unrecognised args -> 'go build' ONLY (they are the build"
  echo "              package/flags); use ${TEST_ARG_FLAG} to reach 'go test'."
  echo "  test-only   unrecognised args -> 'go test' (they are the test target),"
  echo "              plus any ${TEST_ARG_FLAG} values."
  echo ""
  echo "If no package pattern is supplied to 'go test', ${DEFAULT_TEST_TARGET} is used."
  echo "Prefer the '-flag=value' form for ${TEST_ARG_FLAG} values."
  echo ""
  echo "Examples:"
  echo "  $0 build -ldflags \"-X main.Version=1.0\""
  echo "  $0 test"
  echo "  $0 test -o artifacts/app . ${TEST_ARG_FLAG} -tags=integration"
  echo "  $0 test -o artifacts/app . ${TEST_ARG_FLAG} -race ${TEST_ARG_FLAG} -tags=integration"
  echo "  $0 test-only -tags=integration -race ./tests/integration/..."
  exit 1
}

# Fail with a consistent message when an option is missing its value.
require_arg_value() {
  local flag="$1" value="$2" description="${3:-a value}"
  if [[ -z "${value}" ]]; then
    echo "Error: ${flag} requires ${description}" >&2
    exit 1
  fi
}

# True when at least one argument is a package pattern rather than a flag.
has_package_target() {
  local arg
  for arg in "$@"; do
    case "${arg}" in
      -*) ;;
      *) return 0 ;;
    esac
  done
  return 1
}

run_tests() {
  TEST_RESULTS_PATH="${TEST_RESULTS_DIR}/TEST-results.xml"
  COVERAGE_PATH="${TEST_RESULTS_DIR}/coverage.out"
  # The project mount hides the directory baked into the image.
  mkdir -p "${TEST_RESULTS_DIR}"

  # Arguments are passed straight to 'go test'. If none of them name a package,
  # fall back to the default target so the whole module is tested.
  local test_args=("$@")
  if ! has_package_target ${test_args[@]+"${test_args[@]}"}; then
    test_args+=("${DEFAULT_TEST_TARGET}")
  fi

  # If "--skip-coverage" is specified, don't calculate coverage and only run tests (used in helm tests for e.g.)
  if [ "${skip_coverage}" == "true" ]; then
      echo "Skipping coverage"
      gotestsum --junitfile "${TEST_RESULTS_PATH}" -- "${test_args[@]}"
  else
    # Extract -tags from test args so go list sees the same build constraints
    local list_flags=()
    local arg
    for arg in "${test_args[@]}"; do
      case "${arg}" in
        -tags=*) list_flags+=("${arg}") ;;
      esac
    done
    # Generate a comma-separated list of all packages for coverage to run tests with full coverage across all of them
    coverpkg=$(go list ${list_flags[@]+"${list_flags[@]}"} ./... | tr '\n' ',' | sed 's/,$//')
    gotestsum --format testdox --junitfile "${TEST_RESULTS_PATH}" -- -coverpkg="${coverpkg}" -coverprofile="${COVERAGE_PATH}" "${test_args[@]}"
    echo "Coverage: ${COVERAGE_PATH}"
  fi

  echo "Test results: ${TEST_RESULTS_PATH}"
}

run_build() {
  echo "Building Go application into ${output}..."
  go build -ldflags "${ld_flags}" -o "${output}" ${extra_args[@]+"${extra_args[@]}"}
}

# Default: don't skip coverage
skip_coverage=false
output='artifacts/'
# Default command to build and test
command='test'
ld_flags=''
extra_args=()
test_extra_args=()

# A container CMD may arrive as a single whitespace-joined string, so split
# that one case into words. Multi-argument argv is already correct and is left
# untouched, which is what lets caller arguments be forwarded verbatim: the
# split uses 'read' rather than 'eval', so a value containing $(...), $VAR, a
# glob or a pipe reaches 'go' literally instead of being evaluated here.
if [ "$#" -eq 1 ]; then
  read -r -a split_args <<< "$1"
  set -- ${split_args[@]+"${split_args[@]}"}
fi

while [[ "$#" -gt 0 ]]; do
  case $1 in
    --skip-coverage)
      skip_coverage=true
      shift 1
      ;;
    -ldflags)
      require_arg_value -ldflags "${2:-}"
      ld_flags="$2"
      shift 2
      ;;
    -o)
      require_arg_value -o "${2:-}" "a path"
      output="$2"
      shift 2
      ;;
    "${TEST_ARG_FLAG}")
      require_arg_value "${TEST_ARG_FLAG}" "${2:-}"
      test_extra_args+=("$2")
      shift 2
      ;;
    build)
      command='build'
      shift 1
      ;;
    test)
      command='test'
      shift 1
      ;;
    test-only)
      command='test-only'
      shift 1
      ;;
    --help)
      usage
      ;;
    *)
      extra_args+=("$1")
      shift 1
      ;;
  esac
done

# ENTRYPOINT_WORKDIR is /app from the Dockerfile; `gol build go --mount-repo`
# overrides it with the project's path inside the read-only repository mount.
cd "${ENTRYPOINT_WORKDIR:-/app}"
if [ "$command" == "build" ]; then
  run_build
elif [ "$command" == "test" ]; then
  # extra_args are the build package/flags on this path, so only the explicit
  # --test-arg channel reaches 'go test'.
  run_build
  run_tests ${test_extra_args[@]+"${test_extra_args[@]}"}
elif [ "$command" == "test-only" ]; then
  run_tests ${extra_args[@]+"${extra_args[@]}"} ${test_extra_args[@]+"${test_extra_args[@]}"}
fi
