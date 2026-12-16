#!/bin/bash
# deps.sh: Prepare the helm dependencies of a chart and of its embedded subcharts.
#
# Shared by `validate` and `build` so that neither depends on the other having run first.
# For the chart and each embedded subchart it:
#   1. removes leftover charts/tmpcharts* working directories of an earlier (possibly interrupted) helm
#      run, which make every later `helm dependency update`, `helm lint` and `helm template` fail with
#      "Chart.yaml file is missing"
#   2. sets aside the archives (charts/<name>-<semver>.tgz) of the dependencies declared in Chart.yaml,
#      moving them into a temporary backup outside any charts/ tree, so a stale archive can never shadow
#      a fresh download. Undeclared (vendored) archives are never touched.
#   3. runs `helm dependency update` (subcharts first, then the parent)
#
# The source checkout is mounted read-write, so a failure must not lose valid archives: on any failure
# (or interrupt) every touched charts/ directory gets its newly downloaded matching archives removed and
# its set-aside archives moved back, and the original exit status is preserved. The backup is deleted
# only after the parent's update succeeds.

set -e

CHART_DIR="$1"

# shellcheck source=common.sh
. "$(dirname "$0")/common.sh"

if [ -z "$CHART_DIR" ]; then
  error "Usage: $0 <chart-directory>"
fi

# Escape the regex metacharacters that are legal in a chart name.
regex_escape() { printf '%s' "$1" | sed 's/[.]/\\./g'; }

BACKUP_ROOT=""
TOUCHED_DIRS=()
DEPS_SUCCEEDED=false

# Print the archives in <dir>/charts that belong to a dependency declared in <dir>/Chart.yaml.
declared_dependency_archives() {
  local dir="$1" name archive base pattern
  [ -f "$dir/Chart.yaml" ] && [ -d "$dir/charts" ] || return 0

  while IFS= read -r name; do
    [ -n "$name" ] || continue
    pattern="^$(regex_escape "$name")-[0-9]+\.[0-9]+\.[0-9]+([-+].*)?\.tgz$"
    for archive in "$dir"/charts/*.tgz; do
      [ -e "$archive" ] || continue
      base="$(basename "$archive")"
      if [[ "$base" =~ $pattern ]]; then
        echo "$archive"
      fi
    done
  done < <(yq '.dependencies[].name' "$dir/Chart.yaml" 2>/dev/null)
}

backup_dir_for() {
  local dir="$1" i
  for i in "${!TOUCHED_DIRS[@]}"; do
    if [ "${TOUCHED_DIRS[$i]}" = "$dir" ]; then
      echo "$BACKUP_ROOT/$i"
      return 0
    fi
  done
  return 1
}

restore_dir() {
  local dir="$1" backup="$2" archive
  rm -rf "$dir"/charts/tmpcharts*
  while IFS= read -r archive; do
    rm -f "$archive"
  done < <(declared_dependency_archives "$dir")
  for archive in "$backup"/*.tgz; do
    [ -e "$archive" ] || continue
    mv -f "$archive" "$dir/charts/"
  done
}

finish() {
  local status=$? i
  trap - EXIT
  if [ -n "$BACKUP_ROOT" ]; then
    if [ "$DEPS_SUCCEEDED" != true ]; then
      [ "$status" -ne 0 ] || status=1
      warn "Restoring the dependency archives set aside before the failed update"
      for i in "${!TOUCHED_DIRS[@]}"; do
        restore_dir "${TOUCHED_DIRS[$i]}" "$BACKUP_ROOT/$i" || status=1
      done
    fi
    rm -rf "$BACKUP_ROOT"
  fi
  exit "$status"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

BACKUP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/golem-helm-deps.XXXXXX")"

# Remove tmpcharts leftovers and set aside the declared dependency archives of <dir>. A directory is
# backed up once; archives that appear after that are downloads of this run and are simply removed.
clean_dependency_leftovers() {
  local dir="$1" backup archive
  rm -rf "$dir"/charts/tmpcharts*
  if ! backup="$(backup_dir_for "$dir")"; then
    backup="$BACKUP_ROOT/${#TOUCHED_DIRS[@]}"
    mkdir -p "$backup"
    TOUCHED_DIRS+=("$dir")
    while IFS= read -r archive; do
      mv -f "$archive" "$backup/"
    done < <(declared_dependency_archives "$dir")
    return 0
  fi
  while IFS= read -r archive; do
    rm -f "$archive"
  done < <(declared_dependency_archives "$dir")
}

update_dependencies() {
  local dir="$1"
  clean_dependency_leftovers "$dir"
  info "Updating dependencies: $dir"
  helm dependency update "$dir" || error "Dependency update failed for $dir"
}

# The parent's leftovers go first so that list_embedded_subcharts only sees real subcharts.
clean_dependency_leftovers "$CHART_DIR"
while IFS= read -r sub; do
  [ -n "$sub" ] || continue
  update_dependencies "$sub"
done < <(list_embedded_subcharts "$CHART_DIR")

# Always download the parent chart's own declared dependencies.
update_dependencies "$CHART_DIR"
DEPS_SUCCEEDED=true
