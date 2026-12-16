#!/bin/sh
# Prints golem's config directory. `gol` hands it to every plugin as
# GOLEM_CONFIG_DIR; the rest, for a run gol did not start, picks the per-user
# directory core itself would (projects/golem/internal/config): on Linux
# $XDG_CONFIG_HOME/golem when that is absolute, else ~/.config/golem, and
# ~/.golem elsewhere.
#
# Unlike core it only trims GOLEM_CONFIG_DIR and drops trailing slashes: it
# leaves ".", ".." and doubled inner slashes alone, and does not fall back to
# ~/.config/golem when the XDG directory cannot be created.
set -u

# Prints $1 without trailing slashes, so "/" prints as nothing.
strip_slashes() {
  path=$1
  while [ "${path%/}" != "$path" ]; do
    path=${path%/}
  done
  printf '%s' "$path"
}

picked=${GOLEM_CONFIG_DIR:-}
picked=${picked#"${picked%%[![:space:]]*}"}
picked=${picked%"${picked##*[![:space:]]}"}
if [ -n "$picked" ]; then
  dir=$(strip_slashes "$picked")
  printf '%s\n' "${dir:-/}"
  exit 0
fi

os=$(uname -s)
if [ "$os" = "Linux" ]; then
  case "${XDG_CONFIG_HOME:-}" in
    /*)
      printf '%s/golem\n' "$(strip_slashes "$XDG_CONFIG_HOME")"
      exit 0
      ;;
  esac
fi

if [ -z "${HOME:-}" ]; then
  echo "cannot locate the golem config directory: HOME is not set" >&2
  exit 1
fi

if [ "$os" = "Linux" ]; then
  printf '%s/.config/golem\n' "$(strip_slashes "$HOME")"
else
  printf '%s/.golem\n' "$(strip_slashes "$HOME")"
fi
