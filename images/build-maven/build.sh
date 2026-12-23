#!/bin/bash
#
# build-maven wrapper: runs the requested Maven goals against the mounted
# project, optionally under a given version. Arguments are only ever passed to
# Maven as argv elements; none is evaluated by a shell.
set -euo pipefail

readonly DEFAULT_WORKDIR="/home/build"
readonly POM="pom.xml"
readonly POM_BACKUP="${POM}.bak"
readonly VERSIONS_BACKUP="${POM}.versionsBackup"

goals=""
version=""
name=""
mvn_exec="mvn"
workdir="${DEFAULT_WORKDIR}"
# Arguments this script does not recognise are forwarded verbatim to Maven.
extra_args=()
mvn_cmd=()
pom_saved=false

usage() {
  cat <<USAGE
Usage: $0 <comma-separated-goals> [--version <version>] [--name <target name>]
          [--exec <maven executable>] [--workdir <directory>] [extra args...]

Any other argument is forwarded verbatim to the main Maven invocation, after
the goals. It never reaches the 'versions:set' step run by --version.

Examples:
  $0 clean,install
  $0 clean,package --version 1.2.3 --name my-artifact
  $0 clean,verify --exec ./mvnw --workdir /home/build/project
  $0 package --version 1.2.3 -DskipITs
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
  goals="${1:-}"
  [ "$#" -eq 0 ] || shift
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --version) require_arg_value "$1" "$#"; version="$2"; shift 2 ;;
      --name) require_arg_value "$1" "$#"; name="$2"; shift 2 ;;
      --exec) require_arg_value "$1" "$#"; mvn_exec="$2"; shift 2 ;;
      --workdir) require_arg_value "$1" "$#"; workdir="$2"; shift 2 ;;
      *) extra_args+=("$1"); shift ;;
    esac
  done
  [ -n "${goals}" ] || usage
}

# --version rewrites pom.xml, so keep a copy to put back however we exit.
save_pom() {
  if [ -f "${POM}" ]; then
    echo "Backup the original ${POM} to restore later as needed"
    cp "${POM}" "${POM_BACKUP}"
    pom_saved=true
  fi
}

# shellcheck disable=SC2329 # invoked by the EXIT trap in main
restore_pom() {
  if [ "${pom_saved}" = true ]; then
    echo "Restore the original ${POM}"
    mv -f "${POM_BACKUP}" "${POM}"
  fi
  rm -f "${VERSIONS_BACKUP}"
}

set_version() {
  [ -n "${version}" ] || return 0
  echo "Setting the version to '${version}' in ${POM}"
  "${mvn_cmd[@]}" versions:set "-DnewVersion=${version}" clean -q
}

run_goals() {
  local goal_list=() cmd=()
  read -r -a goal_list <<< "${goals//,/ }"
  cmd=("${mvn_cmd[@]}" "${goal_list[@]}" "${extra_args[@]}")
  echo "Running: '${cmd[*]}'"
  if ! "${cmd[@]}"; then
    echo "Maven command failed: ${cmd[*]}"
    return 1
  fi
}

# --name keeps a copy of the versioned POM next to the built artifact.
copy_named_pom() {
  [ -n "${name}" ] || return 0
  local target="target/${name}-${version}.pom"
  echo "Copying ${POM} to '${target}'"
  cp "${POM}" "${target}" || echo "Warning: could not copy ${POM} to '${target}'" >&2
}

main() {
  parse_args "$@"
  cd "${workdir}" || die "failed to change directory to '${workdir}'"
  # --exec may carry options as well as the executable (e.g. "mvn -B"), so it
  # is split into words here, without evaluation.
  read -r -a mvn_cmd <<< "${mvn_exec}"
  [ "${#mvn_cmd[@]}" -gt 0 ] || die "--exec requires a value"

  save_pom
  trap restore_pom EXIT
  set_version
  local status=0
  run_goals || status=1
  copy_named_pom
  exit "${status}"
}

main "$@"
