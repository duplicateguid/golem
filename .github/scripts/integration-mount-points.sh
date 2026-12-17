#!/usr/bin/env bash
# Usage: integration-mount-points.sh create <project dir>
#        integration-mount-points.sh remove [<path>...]
#
# integration:run bind-mounts files over <project dir>/.bin/gol and
# <project dir>/.repo, so those mount points must exist on the host first.
# They are untracked, and an untracked file under the project makes the next
# `task bootstrap` refuse to build from source. So:
#
#   create  makes whichever of them is missing and prints each path it made,
#           one per line, deepest last;
#   remove  removes the paths it is given (one per line on standard input
#           when given none, so create's output can be piped back), deepest
#           first, and only while they are still what create made: an empty
#           regular file or an empty directory. Anything that existed before, or that something else
#           filled in since, is left alone.
set -u

usage() {
  echo "usage: integration-mount-points.sh create <project dir> | remove [<path>...]" >&2
  exit 2
}

create() {
  local project="$1" path
  for path in "$project/.bin" "$project/.repo"; do
    [ -e "$path" ] || [ -L "$path" ] || { mkdir "$path" && printf '%s\n' "$path"; } || return 1
  done
  path="$project/.bin/gol"
  [ -e "$path" ] || [ -L "$path" ] || { : > "$path" && printf '%s\n' "$path"; } || return 1
}

remove() {
  local i path
  for ((i = $#; i >= 1; i--)); do
    path="${!i}"
    if [ -f "$path" ] && [ ! -L "$path" ] && [ ! -s "$path" ]; then
      rm -f -- "$path"
    elif [ -d "$path" ] && [ ! -L "$path" ]; then
      rmdir -- "$path" 2>/dev/null || true
    fi
  done
}

case "${1:-}" in
  create) [ $# -eq 2 ] || usage; create "$2" ;;
  remove)
    shift
    if [ $# -eq 0 ]; then
      paths=()
      while IFS= read -r line; do [ -z "$line" ] || paths+=("$line"); done
      set -- ${paths[@]+"${paths[@]}"}
    fi
    remove "$@"
    ;;
  *) usage ;;
esac
