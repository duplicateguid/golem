#!/usr/bin/env bash
#
# assert-no-banned-terms — fail when a retired vendor, feature or product name
# is present in file contents, file names or commit messages.
#
# Usage:
#   assert-no-banned-terms.sh [--repo DIR]                  working tree: tracked
#                                                           and untracked files
#                                                           that are not ignored
#   assert-no-banned-terms.sh [--repo DIR] --staged         the index
#   assert-no-banned-terms.sh [--repo DIR] <commit-range>   every commit in the
#                                                           range: its whole tree,
#                                                           file names, message
#                                                           and identities
#
# The old name of the versioning tool is held against the working tree and the
# index only, not against commit ranges: earlier commits use it.
#
# Exit status: 0 clean, 1 a term was found, 2 the check could not run. It never
# reports success for something it could not read.
set -euo pipefail

# ─── The tables ─────────────────────────────────────────────────
# Case-insensitive extended regular expressions. Each is written as two adjacent
# strings so that this file does not match itself. Every term is held against
# the working tree, the index and every commit of a range, except the old name of
# the versioning tool (OLD_VERSION_TOOL), which is not checked in commit ranges.
readonly RETIRED_TERMS=(
  "j""si"
  "4si""ght"
  "four""sight"
  "ba""rc"
  "deploy""ctl"
  "j""sitelecom"
  "no""va[.]"
  "d""vm"
)
# The name this tool had before. The workspace migration has to spell it.
readonly PREVIOUS_NAME="sir""ius"
# The old name of the versioning tool, replaced by the semver plugin. Held
# against the working tree and the index, never a commit range.
readonly OLD_VERSION_TOOL="mint""aka"
# The only files whose content may hold PREVIOUS_NAME or OLD_VERSION_TOOL: the
# constants the migration reads and the fixture it is tested against. They are still held to
# RETIRED_TERMS, and no file name, commit message or identity is exempt. A false
# positive anywhere else is fixed by changing the text that matched.
readonly PREVIOUS_NAME_FILES=(
  "projects/golem/internal/generators/previous_name.go"
  "projects/golem/internal/generators/testdata/previous_name_workspace.txtar"
)

# Files whose hash columns are random text. Only their other columns (module and
# package names, versions, paths) are matched.
readonly CHECKSUM_GLOBS=("**/go.sum" "**/*.lock" "**/package-lock.json" "**/*-lock.yaml" "**/*.lock.yml")
readonly HASH_PATTERN='(h1:|sha(1|256|384|512)[:-])[A-Za-z0-9+/=]+'

readonly EXIT_FOUND=1
readonly EXIT_ERROR=2
readonly MODE_WORKTREE="worktree"
readonly MODE_STAGED="staged"

# join_terms prints its arguments as one alternation.
join_terms() {
  local IFS='|'
  printf '%s' "$*"
}

RETIRED_PATTERN="$(join_terms "${RETIRED_TERMS[@]}")"
PATTERN="$(join_terms "${RETIRED_TERMS[@]}" "$PREVIOUS_NAME")"
readonly RETIRED_PATTERN PATTERN

found=0

die() {
  echo "assert-no-banned-terms: $*" >&2
  exit "$EXIT_ERROR"
}

# report <where> <matches> records a violation when matches is non-empty.
report() {
  [ -n "$2" ] || return 0
  found=1
  printf '%s:\n%s\n' "$1" "$2" >&2
}

# is_snapshot <target> tells the working tree and the index from a commit.
is_snapshot() {
  [ "$1" = "$MODE_WORKTREE" ] || [ "$1" = "$MODE_STAGED" ]
}

# pattern_for <target> prints the names and messages pattern of a target.
pattern_for() {
  if is_snapshot "$1"; then
    join_terms "$PATTERN" "$OLD_VERSION_TOOL"
  else
    printf '%s' "$PATTERN"
  fi
}

# match <pattern> reads stdin and prints the matching lines. No match is not an
# error.
match() {
  local status=0
  grep -a -n -o -i -E -e "$1" || status=$?
  [ "$status" -le 1 ] || die "grep failed"
}

# list_files <target> prints the NUL-separated paths of a target.
list_files() {
  case "$1" in
    "$MODE_WORKTREE") git ls-files -z --cached --others --exclude-standard -- "${@:2}" ;;
    "$MODE_STAGED") git ls-files -z --cached -- "${@:2}" ;;
    *) git ls-tree -r -z --name-only "$1" ;;
  esac
}

# read_file <target> <path> prints one file's content as that target holds it.
read_file() {
  case "$1" in
    "$MODE_WORKTREE") if [ -f "$2" ]; then cat -- "$2"; fi ;;
    "$MODE_STAGED") git cat-file blob ":$2" ;;
    *) git cat-file blob "$1:$2" ;;
  esac
}

is_checksum_file() {
  local glob
  for glob in "${CHECKSUM_GLOBS[@]}"; do
    # The leading "**/" also covers a file at the repository root.
    case "/$1" in
      */${glob#\*\*/}) return 0 ;;
    esac
  done
  return 1
}

# grep_tree <target> <label> <pattern> <exclude pathspec>... matches the content
# of every file of a target that no exclude covers.
grep_tree() {
  local target="$1" label="$2" status=0 matches
  local args=(grep -a -n -o -i -E -e "$3")
  shift 3
  case "$target" in
    "$MODE_WORKTREE") args+=(--untracked --exclude-standard) ;;
    "$MODE_STAGED") args+=(--cached) ;;
    *) args+=("$target") ;;
  esac
  matches="$(git "${args[@]}" -- . "$@")" || status=$?
  [ "$status" -le 1 ] || die "git grep failed for $label"
  report "$label content" "$matches"
}

# check_contents <target> <label> matches every file except checksum files.
check_contents() {
  local target="$1" label="$2" glob path
  local checksums=() allowed=()
  for glob in "${CHECKSUM_GLOBS[@]}"; do
    checksums+=(":(exclude,glob)$glob")
  done
  for path in "${PREVIOUS_NAME_FILES[@]}"; do
    allowed+=(":(exclude,literal)$path")
  done
  grep_tree "$target" "$label" "$RETIRED_PATTERN" "${checksums[@]}"
  local kept="$PREVIOUS_NAME"
  if is_snapshot "$target"; then
    kept="$(join_terms "$PREVIOUS_NAME" "$OLD_VERSION_TOOL")"
  fi
  grep_tree "$target" "$label" "$kept" "${checksums[@]}" "${allowed[@]}"
}

# check_names_and_checksums <target> <label> matches every path, and the
# non-hash columns of every checksum file.
check_names_and_checksums() {
  local target="$1" label="$2" path listing content pattern
  pattern="$(pattern_for "$target")"
  listing="$(mktemp)"
  list_files "$target" >"$listing" || die "cannot list files for $label"
  report "$label file names" "$(tr '\0' '\n' <"$listing" | match "$pattern")"
  while IFS= read -r -d '' path; do
    is_checksum_file "$path" || continue
    content="$(read_file "$target" "$path" | sed -E "s@$HASH_PATTERN@@g")" ||
      die "cannot read $path in $label"
    report "$label checksum file $path" "$(printf '%s' "$content" | match "$pattern")"
  done <"$listing"
  rm -f "$listing"
}

check_target() {
  check_contents "$1" "$2"
  check_names_and_checksums "$1" "$2"
}

check_range() {
  local commits commit header
  commits="$(git rev-list "$1" --)" || die "invalid commit range: $1"
  for commit in $commits; do
    header="$(git log -1 --format='%an <%ae>%n%cn <%ce>%n%B' "$commit")" ||
      die "cannot read commit $commit"
    report "commit $commit message" "$(printf '%s' "$header" | match "$PATTERN")"
    check_target "$commit" "commit $commit"
  done
}

main() {
  local repo=""
  if [ "${1:-}" = "--repo" ]; then
    [ "$#" -ge 2 ] || die "--repo needs a directory"
    repo="$2"
    shift 2
  fi
  [ "$#" -le 1 ] || die "usage: [--repo DIR] [--staged | <commit-range>]"
  [ -n "$repo" ] || repo="$(dirname "${BASH_SOURCE[0]}")/../.."
  cd "$repo" || die "cannot enter $repo"
  local root
  root="$(git rev-parse --show-toplevel)" || die "$repo is not a git work tree"
  cd "$root"

  case "${1:-}" in
    "") check_target "$MODE_WORKTREE" "working tree" ;;
    --staged) check_target "$MODE_STAGED" "index" ;;
    -*) die "unknown option: $1" ;;
    *) check_range "$1" ;;
  esac

  if [ "$found" -ne 0 ]; then
    echo "assert-no-banned-terms: banned term found" >&2
    exit "$EXIT_FOUND"
  fi
  echo "assert-no-banned-terms: clean"
}

main "$@"
