#!/usr/bin/env bash
# golem-release.sh: the shell behind the golem-release composite action.
#
# Usage:
#   golem-release.sh check-tag   validate the tag, then output exists=true|false for
#                                VERSION_TAG on origin
#   golem-release.sh prune       delete superseded prereleases of VERSION_TAG's base version
#   golem-release.sh notes       write release notes since the previous release to NOTES_FILE
#   golem-release.sh summary     output release_url (empty when the tag existed)
#
# Inputs (environment):
#   VERSION_TAG        the release tag; validated before any use.
#   IS_RELEASE         check-tag: "true" requires VERSION_TAG to be [v]X.Y.Z.
#   GITHUB_REPOSITORY  owner/repo of the release.
#   GH_TOKEN           token for `gh` (contents: write).
#   NOTES_FILE         notes: the file to write.
#   TAG_EXISTS         summary: the check-tag answer.
#   GITHUB_SERVER_URL, GITHUB_OUTPUT   the runner's values.
set -euo pipefail

readonly RELEASES_PER_PAGE=100
readonly NOTES_RELEASES_PER_PAGE=50
readonly RECENT_COMMITS=10
# git ls-remote --exit-code: the remote answered and holds no matching ref.
readonly LS_REMOTE_NO_MATCH=2

fail() {
	echo "::error::$*"
	exit 1
}

output() {
	if [ -n "${GITHUB_OUTPUT:-}" ]; then
		printf '%s\n' "$1" >>"$GITHUB_OUTPUT"
	fi
}

# require_tag refuses a tag that is not a plain ref name, so it can be used in
# git and API paths and in annotations without escaping.
require_tag() {
	local tag="${VERSION_TAG:-}"
	[[ "$tag" =~ ^[0-9A-Za-z][0-9A-Za-z.+_-]*$ ]] || fail "version_tag '$(printf '%s' "$tag" | tr '[:cntrl:]' '?')' is not a valid release tag."
}

require_repo() {
	[[ "${GITHUB_REPOSITORY:-}" =~ ^[0-9A-Za-z_.-]+/[0-9A-Za-z_.-]+$ ]] || fail "GITHUB_REPOSITORY is not an owner/repo name."
}

# require_release_shape keeps a full release from being published under a
# prerelease or other non-version tag.
require_release_shape() {
	[ "${IS_RELEASE:-}" = "true" ] || return 0
	[[ "$VERSION_TAG" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "is_release is 'true' but version_tag '$VERSION_TAG' is not an X.Y.Z or vX.Y.Z version."
}

# A failed lookup must not read as "no such tag": the release would go ahead.
cmd_check_tag() {
	require_tag
	require_release_shape
	local rc=0
	git ls-remote --exit-code --tags origin "refs/tags/$VERSION_TAG" >/dev/null || rc=$?
	case "$rc" in
	0)
		output "exists=true"
		echo "::warning::Tag $VERSION_TAG already exists; skipping release creation."
		;;
	"$LS_REMOTE_NO_MATCH")
		output "exists=false"
		echo "Tag $VERSION_TAG does not exist; proceeding with the release."
		;;
	*) fail "Could not query origin for tag $VERSION_TAG (git ls-remote exit $rc)." ;;
	esac
}

# delete_release removes one release and its tag; failures only warn.
delete_release() {
	local id="$1" tag="$2"
	if gh api -X DELETE "repos/$GITHUB_REPOSITORY/releases/$id" >/dev/null &&
		gh api -X DELETE "repos/$GITHUB_REPOSITORY/git/refs/tags/$tag" >/dev/null; then
		git tag -d "$tag" >/dev/null 2>&1 || true
		return 0
	fi
	echo "::warning::Failed to delete prerelease $tag; continuing."
	return 1
}

cmd_prune() {
	require_tag
	require_repo
	local clean="${VERSION_TAG#v}" prefix releases stale id tag deleted=0
	prefix="${VERSION_TAG%"$clean"}${clean%%-*}-"
	echo "Looking for prereleases matching '${prefix}*' other than '$VERSION_TAG'."
	if ! releases="$(gh api "repos/$GITHUB_REPOSITORY/releases?per_page=$RELEASES_PER_PAGE")"; then
		echo "::warning::Failed to list releases; no prerelease was removed."
		return 0
	fi
	stale="$(jq -r --arg prefix "$prefix" --arg current "$VERSION_TAG" '
		.[] | select(.prerelease == true and (.tag_name | startswith($prefix)) and .tag_name != $current)
		| "\(.id) \(.tag_name)"' <<<"$releases")"
	while read -r id tag; do
		[ -n "$id" ] || continue
		echo "Deleting superseded prerelease $tag."
		if delete_release "$id" "$tag"; then
			deleted=$((deleted + 1))
		fi
	done <<<"$stale"
	echo "Removed $deleted superseded prerelease(s) for ${prefix%-}."
}

# previous_tag prints the newest stable release other than VERSION_TAG, else
# the newest release of any kind, else nothing.
previous_tag() {
	local releases
	releases="$(gh api "repos/$GITHUB_REPOSITORY/releases?per_page=$NOTES_RELEASES_PER_PAGE" 2>/dev/null || echo '[]')"
	jq -r --arg current "$VERSION_TAG" '
		[.[] | select(.tag_name != $current)] as $others
		| ([$others[] | select(.prerelease == false)] | first | .tag_name)
		  // ($others | first | .tag_name) // empty' <<<"$releases"
}

cmd_notes() {
	require_tag
	require_repo
	local file="${NOTES_FILE:?NOTES_FILE is not set}" previous changelog compare
	local server="${GITHUB_SERVER_URL:-https://github.com}/$GITHUB_REPOSITORY"
	previous="$(previous_tag)"
	if [ -n "$previous" ]; then
		git fetch origin tag "$previous" --no-tags >/dev/null 2>&1 || true
		changelog="$(git log --pretty=format:'- %s' --no-merges "$previous..HEAD" 2>/dev/null || true)"
		compare="$server/compare/$previous...$VERSION_TAG"
	else
		changelog="$(git log --pretty=format:'- %s' --no-merges -"$RECENT_COMMITS" 2>/dev/null || true)"
		compare="$server/commits/$VERSION_TAG"
	fi
	[ -n "$changelog" ] || changelog="- Release $VERSION_TAG"
	{
		printf "## What's Changed\n\n"
		printf '%s\n\n' "$changelog"
		printf '**Full Changelog**: %s\n' "$compare"
	} >"$file"
	echo "Release notes:"
	cat "$file"
}

cmd_summary() {
	require_tag
	require_repo
	if [ "${TAG_EXISTS:-}" = "true" ]; then
		echo "::warning::Tag $VERSION_TAG already exists. Release creation was skipped."
		output "release_url="
		return 0
	fi
	local url="${GITHUB_SERVER_URL:-https://github.com}/$GITHUB_REPOSITORY/releases/tag/$VERSION_TAG"
	echo "::notice::Created release $VERSION_TAG: $url"
	output "release_url=$url"
}

case "${1:-}" in
check-tag) cmd_check_tag ;;
prune) cmd_prune ;;
notes) cmd_notes ;;
summary) cmd_summary ;;
*) fail "usage: golem-release.sh check-tag|prune|notes|summary" ;;
esac
