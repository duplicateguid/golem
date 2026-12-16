#!/usr/bin/env bash
#
# version-yaml-fetch-base.sh — read version.yaml from a PR's base ref.
#
# Usage: version-yaml-fetch-base.sh <output-file>
#
# Environment:
#   REPO      owner/name of the repository (required).
#   BASE_REF  base branch name; empty reads the default branch. It is passed as
#             a query parameter, so gh URL-encodes it.
#   GH_TOKEN  token for gh (read by gh itself).
#
# Outcome:
#   exit 0, output file holds the file text -> version.yaml exists on the base.
#   exit 0, output file empty               -> it is absent on the base.
#   exit 1                                  -> any other failure (::error::).
#
# A 404 on version.yaml alone does not prove the file is absent: GitHub also
# answers 404 when the token cannot read the repository contents or the ref does
# not exist. The file is reported absent only when the root of the same ref can
# be listed.
set -euo pipefail

readonly VERSION_FILE="version.yaml"
readonly ACCEPT_RAW='Accept: application/vnd.github.raw+json'
readonly ACCEPT_JSON='Accept: application/vnd.github+json'

die() {
  echo "::error::Cannot read base ref ${VERSION_FILE}: $*"
  exit 1
}

out="${1:-}"
REPO="${REPO:-}"
BASE_REF="${BASE_REF:-}"
ref_label="${BASE_REF:-<default branch>}"

[ -n "$out" ] || die "usage: version-yaml-fetch-base.sh <output-file>."
[ -n "$REPO" ] || die "REPO is not set."
command -v gh >/dev/null 2>&1 || die "the gh CLI is not on PATH."

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
body="${work}/body"
err="${work}/err"

# api_get <path> <accept-header>: GET into $body, stderr into $err.
api_get() {
  local args=(api -X GET "$1" -H "$2")
  if [ -n "$BASE_REF" ]; then
    args+=(-f "ref=${BASE_REF}")
  fi
  gh "${args[@]}" >"$body" 2>"$err"
}

# describe_failure prints the HTTP status and message gh reported, on one line.
describe_failure() {
  local status message
  status="$(sed -n 's/.*(HTTP \([0-9][0-9]*\)).*/\1/p' "$err" | head -n1)"
  message="$(tr '\r\n' '  ' <"$err" | cut -c1-300)"
  if [ -n "$status" ]; then
    echo "HTTP ${status}: ${message}"
  else
    echo "${message:-gh exited non-zero with no message}"
  fi
}

if api_get "repos/${REPO}/contents/${VERSION_FILE}" "$ACCEPT_RAW"; then
  [ -s "$body" ] || die "${VERSION_FILE} on '${ref_label}' is empty."
  cp "$body" "$out"
  exit 0
fi

failure="$(describe_failure)"
grep -q '(HTTP 404)' "$err" ||
  die "gh api failed for repos/${REPO}/contents/${VERSION_FILE} (ref '${ref_label}'): ${failure}"

api_get "repos/${REPO}/contents/" "$ACCEPT_JSON" ||
  die "${VERSION_FILE} returned 404 and the repository root of ref '${ref_label}' is unreadable too ($(describe_failure)); the token needs 'contents: read' and the ref must exist."

: >"$out"
echo "::notice::${VERSION_FILE} does not exist on base ref '${ref_label}'."
