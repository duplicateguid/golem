#!/bin/bash
#
# build-dotnet wrapper: runs the commands named by --commands against the
# project mounted at /app, as described by its build-config.yaml.
# Arguments and config values are only ever passed to 'dotnet' as argv
# elements; only the config file's extraCommands are run by a shell.
set -euo pipefail
shopt -s inherit_errexit

readonly APP_DIR="/app"
readonly BUILD_CONFIG="./build-config.yaml"
# The name golem before 1.8.0 used; only checked to report the rename.
readonly RENAMED_BUILD_CONFIG="./project-build-config.yaml"
readonly VERSION_FILE="./version.yaml"
readonly DEFAULT_TEST_CATEGORY="UnitTest"
readonly RUN_SETTINGS="DataCollectionRunSettings.DataCollectors.DataCollector.Configuration.Format=opencover"

commands=()
version=""
# Arguments this script does not recognise are forwarded verbatim to every
# 'dotnet' command.
passthrough_args=()
solution=()
words=()

usage() {
  cat <<USAGE
Usage: $0 --commands <build,test,publish,pack> [--version <version>] [extra args...]

Any other argument is forwarded verbatim to every 'dotnet' command selected by
--commands. On the test path it is inserted before the '--' RunSettings
separator, so it reaches 'dotnet test' rather than the test platform.

Example:
  $0 --commands build,test --no-restore
USAGE
  exit 1
}

die() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

# Fail with a consistent message when an option is missing its value. Without
# this the 'shift 2' cannot succeed.
require_arg_value() {
  if [ "$2" -lt 2 ]; then
    echo "Error: $1 requires a value" >&2
    usage
  fi
}

parse_args() {
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --commands)
        require_arg_value "$1" "$#"
        # Split on commas and whitespace, without evaluation or globbing.
        read -r -a commands <<< "${2//,/ }"
        shift 2
        ;;
      --version) require_arg_value "$1" "$#"; version="$2"; shift 2 ;;
      *) passthrough_args+=("$1"); shift ;;
    esac
  done
}

# A project that still has the old file name would otherwise build with the
# default test category and no extraCommands.
check_renamed_config() {
  if [ -f "${RENAMED_BUILD_CONFIG}" ] && [ ! -f "${BUILD_CONFIG}" ]; then
    die "${RENAMED_BUILD_CONFIG} was renamed to ${BUILD_CONFIG} in golem 1.8.0. Rename the file and use gol 1.8.0 or newer."
  fi
}

version_field() {
  awk -v key="$1:" '$1 == key { print $2 }' "${VERSION_FILE}"
}

# resolve_version keeps --version, else composes one from version.yaml:
# [prefix-]major.minor.patch[-name].
resolve_version() {
  [ -z "${version}" ] || return 0
  [ -f "${VERSION_FILE}" ] || die "no --version given and ${VERSION_FILE} not found"
  local prefix major minor patch name
  prefix="$(version_field prefix)"
  major="$(version_field major)"
  minor="$(version_field minor)"
  patch="$(version_field patch)"
  name="$(version_field name)"
  version="${prefix:+${prefix}-}${major}.${minor}.${patch}${name:+-${name}}"
  echo "No version specified, parsed version from version.yaml: ${version}"
}

# find_solution prefers a solution in the project root over nested ones. With
# none, 'dotnet' picks up whatever the directory holds.
find_solution() {
  mapfile -t solution < <(find . -maxdepth 1 -name '*.sln')
  if [ "${#solution[@]}" -eq 0 ]; then
    mapfile -t solution < <(find . -name '*.sln')
  fi
  [ "${#solution[@]}" -le 1 ] || die "more than one .sln found: ${solution[*]}"
}

config_value() {
  yq e "$1" "${BUILD_CONFIG}"
}

# test_filter prints the VSTest filter selecting the configured categories.
test_filter() {
  local listed="" category filter=""
  if [ -f "${BUILD_CONFIG}" ]; then
    listed="$(config_value '.testCategories[]')"
  fi
  while IFS= read -r category; do
    filter+="${filter:+|}TestCategory=${category}"
  done <<< "${listed:-${DEFAULT_TEST_CATEGORY}}"
  printf '%s\n' "${filter}"
}

# split_words fills 'words' from a string, honouring quotes and backslashes but
# evaluating nothing: no variables, globs or command substitutions.
split_words() {
  words=()
  [[ "$1" =~ [^[:space:]] ]] || return 0
  mapfile -d '' words < <(printf '%s' "$1" | xargs printf '%s\0')
  wait "$!" || die "cannot split extraArgs (unmatched quote?): $1"
}

build() {
  dotnet build "${solution[@]}" -v m -c Release "/p:VersionPrefix=${version}" "${passthrough_args[@]}"
}

run_tests() {
  local filter
  filter="$(test_filter)"
  # Pass-through arguments go BEFORE '--': anything after it is handed to the
  # test platform as RunSettings, not to 'dotnet test'.
  dotnet test "${solution[@]}" --logger trx -c Release --results-directory ./artifacts/tests \
    --filter "${filter}" '--collect:XPlat Code Coverage' "${passthrough_args[@]}" -- "${RUN_SETTINGS}"
}

publish_project() {
  local index="$1" project="$2" output_name="$3" extra
  extra="$(config_value ".publish[${index}].extraArgs // \"\"")"
  split_words "${extra}"
  dotnet publish "${project}" -v m -c Release -o "./artifacts/${output_name,,}" \
    "/p:VersionPrefix=${version}" "${words[@]}" "${passthrough_args[@]}"
}

pack_project() {
  local project="$2" output_name="$3"
  dotnet pack "${project}" -v m -c Release -o "./artifacts/nupkg/${output_name}" \
    "/p:VersionPrefix=${version}" "${passthrough_args[@]}"
}

# for_each_project <list key> <handler> calls the handler with the index,
# project path and output name of every entry of a config list.
for_each_project() {
  local list="$1" handler="$2" count index project output_name
  [ -f "${BUILD_CONFIG}" ] || die "${BUILD_CONFIG} not found; '${list}' needs it"
  count="$(config_value ".${list} | length")"
  for ((index = 0; index < count; index++)); do
    project="$(config_value ".${list}[${index}].project")"
    output_name="$(basename -- "${project}" .csproj)"
    "${handler}" "${index}" "${project}" "${output_name//./_}"
  done
}

run_command() {
  case "$1" in
    build) build ;;
    test) run_tests ;;
    publish) for_each_project publish publish_project ;;
    pack) for_each_project pack pack_project ;;
    *) die "Invalid command $1" ;;
  esac
}

# The config file's extraCommands are shell command lines by design; they see
# the build version as $VERSION.
run_extra_commands() {
  [ -f "${BUILD_CONFIG}" ] || return 0
  local count index extra_command
  count="$(config_value '.extraCommands | length')"
  for ((index = 0; index < count; index++)); do
    extra_command="$(config_value ".extraCommands[${index}]")"
    echo "Running extra command: ${extra_command}"
    VERSION="${version}" bash -c "${extra_command}"
  done
}

main() {
  parse_args "$@"
  cd "${APP_DIR}" || die "${APP_DIR} does not exist. Mount or copy your code to ${APP_DIR}."
  check_renamed_config
  echo "commands: ${commands[*]}"
  find_solution
  resolve_version
  local command
  for command in "${commands[@]}"; do
    run_command "${command}"
  done
  run_extra_commands
}

main "$@"
