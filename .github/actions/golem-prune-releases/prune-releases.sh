#!/usr/bin/env bash
#
# prune-releases.sh — delete old GitHub releases. The script of this action.
#
# Environment: GH_TOKEN for gh, REPO as owner/name, KEEP (how many of the newest
# releases stay, 1 or more), DELETE ("true" deletes; "false" only lists).
#
# The highest release of every major version stays too, however old it is. Only
# full releases tagged X.Y.Z or vX.Y.Z are counted or deleted, in version order.
# Git tags always stay, so the source of a deleted release can still be found.
set -euo pipefail
# Without this, set -e is off inside $(...).
shopt -s inherit_errexit
export LC_ALL=C

# Input: every page of the release list. Output: the tags to delete, oldest first.
# shellcheck disable=SC2016 # jq variables
readonly OLD_RELEASES_JQ='
  (add // [])
  | map(select(.draft == false and .prerelease == false) | .tag_name
      | select(test("\\Av?(0|[1-9][0-9]{0,8})(\\.(0|[1-9][0-9]{0,8})){2}\\z")))
  | unique
  | map({tag: ., version: (ltrimstr("v") | split(".") | map(tonumber))})
  | sort_by(.version)
  | (.[-$keep:] + (group_by(.version[0]) | map(last)) | map(.tag)) as $kept
  | .[].tag | select(. as $tag | $kept | index($tag) | not)'

fail() {
  echo "::error::prune-releases: $*" >&2
  exit 1
}

[[ "${REPO:-}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || fail "REPO is not owner/name."
[[ "${KEEP:-}" =~ ^[1-9][0-9]{0,3}$ ]] || fail "KEEP is '${KEEP:-}', want a number from 1 to 9999."
case "${DELETE:-}" in
  true | false) ;;
  *) fail "DELETE is '${DELETE:-}', want true or false." ;;
esac

pages="$(gh api --paginate "repos/${REPO}/releases?per_page=100")" || fail "could not list the releases."
old="$(jq -rs --argjson keep "$KEEP" "$OLD_RELEASES_JQ" <<<"$pages")" || fail "could not read the releases."

if [ -z "$old" ]; then
  echo "No release is older than the newest ${KEEP}."
  exit 0
fi

mapfile -t tags <<<"$old"
if [ "$DELETE" = false ]; then
  echo "::notice::Would delete ${#tags[@]} releases (nothing was deleted): ${tags[*]}"
  exit 0
fi

for tag in "${tags[@]}"; do
  gh release delete "$tag" --repo "$REPO" --yes || fail "could not delete the release ${tag}."
  echo "Deleted the release ${tag}."
done
echo "::notice::Deleted ${#tags[@]} releases: ${tags[*]}"
