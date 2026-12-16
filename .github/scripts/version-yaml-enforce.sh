#!/usr/bin/env bash
#
# version-yaml-enforce.sh — require version.yaml to be raised above the base.
#
# Usage: version-yaml-enforce.sh <head version.yaml> <base version.yaml>
#
# It reads the two files only: no network, git or CLI. An empty base file means
# the base has no version.yaml (see version-yaml-fetch-base.sh).
#
# The head's declared version must be STRICTLY GREATER than the base's under
# SemVer 2.0 precedence (semver.org §11). `name` is the prerelease identifier, so
# major/minor/patch plus `name: alpha` is X.Y.Z-alpha, which sorts BELOW the
# released X.Y.Z. The single exception: a prerelease identical to a prerelease
# base passes, so PRs into a branch still on that prerelease line need no bump.
#
# A file that repeats a top-level major, minor, patch or name key is refused,
# head or base: YAML readers disagree on which occurrence counts.
#
# Exit status: 0 = check passed, 1 = check failed.
set -euo pipefail
export LC_ALL=C

readonly CORE_RE='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
readonly PRERELEASE_RE='^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$'
readonly NUMBER_RE='^[0-9]+$'

fail() {
  echo "::error::Version check failed: $*"
  exit 1
}

# require_unique_keys <yaml> <file description> fails on a repeated key.
require_unique_keys() {
  local field count
  for field in major minor patch name; do
    count="$(printf '%s\n' "$1" | grep -c -E "^[\"']?${field}[\"']?[[:space:]]*:" || true)"
    ((count <= 1)) || fail "${field} appears more than once at top level in $2."
  done
}

# parse_number <yaml> <field> prints the unsigned integer value of `field:`.
parse_number() {
  printf '%s\n' "$1" |
    sed -n -E "s/^$2:[[:space:]]*([0-9]+)([[:space:]]+#.*)?[[:space:]]*\$/\1/p" |
    head -n1
}

# parse_name <yaml> prints the prerelease identifier from the top-level `name:`
# key, or nothing when it is absent, blank, null or only a comment. The last
# occurrence wins and surrounding quotes are stripped.
parse_name() {
  printf '%s\n' "$1" |
    sed -n -E 's/^name[[:space:]]*:[[:space:]]*//p' |
    tail -n1 |
    sed -E "s/^#.*\$//; s/[[:space:]]+#.*\$//; s/[[:space:]]*\$//; s/^(~|null|Null|NULL)\$//; s/^\"(.*)\"\$/\1/; s/^'(.*)'\$/\1/"
}

# core_of <yaml> prints major.minor.patch, or nothing when a field is missing.
core_of() {
  local field value core=""
  for field in major minor patch; do
    value="$(parse_number "$1" "$field")"
    [ -n "$value" ] || return 0
    core="${core:+${core}.}${value}"
  done
  echo "$core"
}

# cmp_text <a> <b> prints -1, 0 or 1 by ASCII order.
cmp_text() {
  if [[ "$1" == "$2" ]]; then
    echo 0
  elif [[ "$1" < "$2" ]]; then
    echo -1
  else
    echo 1
  fi
}

# cmp_num <a> <b> compares digit strings of any length.
cmp_num() {
  local a="${1#"${1%%[!0]*}"}" b="${2#"${2%%[!0]*}"}"
  a="${a:-0}"
  b="${b:-0}"
  if ((${#a} != ${#b})); then
    cmp_count "${#a}" "${#b}"
  else
    cmp_text "$a" "$b"
  fi
}

# cmp_count <a> <b> compares two small integers.
cmp_count() {
  if (($1 == $2)); then
    echo 0
  elif (($1 < $2)); then
    echo -1
  else
    echo 1
  fi
}

# cmp_ident <a> <b> compares one prerelease identifier (§11.4.1-3): numeric ones
# compare numerically and sort below the others, which compare in ASCII order.
cmp_ident() {
  local a_num=0 b_num=0
  [[ "$1" =~ $NUMBER_RE ]] && a_num=1
  [[ "$2" =~ $NUMBER_RE ]] && b_num=1
  if ((a_num && b_num)); then
    cmp_num "$1" "$2"
  elif ((a_num != b_num)); then
    cmp_count "$b_num" "$a_num"
  else
    cmp_text "$1" "$2"
  fi
}

# cmp_prerelease <a> <b>: no prerelease sorts above any (§11.3); otherwise the
# first differing identifier decides, then the number of identifiers.
cmp_prerelease() {
  if [[ -z "$1" || -z "$2" ]]; then
    cmp_presence "$1" "$2"
    return
  fi
  local -a pa pb
  local i r
  IFS=. read -r -a pa <<<"$1"
  IFS=. read -r -a pb <<<"$2"
  for ((i = 0; i < ${#pa[@]} && i < ${#pb[@]}; i++)); do
    r="$(cmp_ident "${pa[i]}" "${pb[i]}")"
    if [[ "$r" != 0 ]]; then
      echo "$r"
      return
    fi
  done
  cmp_count "${#pa[@]}" "${#pb[@]}"
}

# cmp_presence <a> <b>, one of them empty: the empty one is the release.
cmp_presence() {
  if [[ -z "$1" && -z "$2" ]]; then
    echo 0
  elif [[ -z "$1" ]]; then
    echo 1
  else
    echo -1
  fi
}

# semver_cmp <core_a> <pre_a> <core_b> <pre_b> prints -1, 0 or 1.
semver_cmp() {
  local -a ca cb
  local i r
  IFS=. read -r -a ca <<<"$1"
  IFS=. read -r -a cb <<<"$3"
  for i in 0 1 2; do
    r="$(cmp_num "${ca[i]}" "${cb[i]}")"
    if [[ "$r" != 0 ]]; then
      echo "$r"
      return
    fi
  done
  cmp_prerelease "$2" "$4"
}

# full_version <core> <prerelease> prints X.Y.Z or X.Y.Z-pre.
full_version() {
  echo "$1${2:+-$2}"
}

# suggestion <base_core> <base_pre> <head_pre> prints the smallest sensible fix.
suggestion() {
  local patch="$((10#${1##*.} + 1))"
  local next="${1%.*}.${patch}" text
  if [[ -n "$3" ]]; then
    text="set patch: ${patch} (keep name: $3) for ${next}-$3"
    [[ -z "$2" ]] || text="${text}, or match the base's $1-$2 to continue its prerelease line"
  else
    text="set patch: ${patch} for ${next}"
    [[ -z "$2" ]] || text="release $1 (remove name) or ${text}"
  fi
  echo "$text"
}

main() {
  [ "$#" -eq 2 ] || fail "usage: version-yaml-enforce.sh <head> <base>."
  [ -f "$1" ] || fail "$1 does not exist."
  [ -f "$2" ] || fail "base file $2 does not exist."
  local head_yaml base_yaml head_core head_pre base_core base_pre head base cmp
  head_yaml="$(cat "$1")"
  base_yaml="$(cat "$2")"
  require_unique_keys "$head_yaml" "$1"
  require_unique_keys "$base_yaml" "the base ref's version.yaml"

  head_core="$(core_of "$head_yaml")"
  [[ "$head_core" =~ $CORE_RE ]] || fail "unable to parse major/minor/patch from $1."
  head_pre="$(parse_name "$head_yaml")"
  if [[ -n "$head_pre" && ! "$head_pre" =~ $PRERELEASE_RE ]]; then
    echo "::warning::prerelease name in $1 is not a valid SemVer identifier ([0-9A-Za-z-] separated by dots)."
  fi
  head="$(full_version "$head_core" "$head_pre")"

  if [[ -z "$base_yaml" ]]; then
    echo "::notice::version.yaml is not present on the base ref; treating ${head} as new."
    return 0
  fi

  base_core="$(core_of "$base_yaml")"
  [ -n "$base_core" ] || fail "unable to parse major/minor/patch from the base ref's version.yaml."
  base_pre="$(parse_name "$base_yaml")"
  base="$(full_version "$base_core" "$base_pre")"

  cmp="$(semver_cmp "$head_core" "$head_pre" "$base_core" "$base_pre")"
  if [[ "$cmp" == 1 ]]; then
    echo "::notice::Version increased ${base} -> ${head}."
    return 0
  fi
  if [[ "$cmp" == 0 && -n "$head_pre" ]]; then
    echo "::notice::Prerelease ${head} matches the base ref; no bump required."
    return 0
  fi

  local next
  next="$(suggestion "$base_core" "$base_pre" "$head_pre")"
  [[ "$cmp" != 0 ]] || fail "version.yaml was not bumped (still ${base}). Next: ${next}."
  fail "version.yaml goes down from ${base} to ${head} (SemVer precedence). Next: ${next}."
}

main "$@"
