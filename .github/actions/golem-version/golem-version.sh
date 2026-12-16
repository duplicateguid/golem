#!/usr/bin/env bash
# golem-version.sh: the shell behind the golem-version composite action.
#
# Runs `gol repo-version --json`, validates the payload, and hands the result on
# as version.env, GITHUB_ENV and step outputs.
#
# Inputs (environment):
#   PRERELEASE_NAME   optional; passed as `--prerelease-name`.
#   GITHUB_WORKSPACE  marked as a git safe.directory.
#   GITHUB_ENV, GITHUB_OUTPUT   the runner's command files.
set -euo pipefail

readonly VERSION_FILE="version.env"

fail() {
	echo "::error::$*"
	exit 1
}

command -v gol >/dev/null || fail "gol is not on PATH. Run the setup-golem action before golem-version."

if [ -n "${GITHUB_WORKSPACE:-}" ]; then
	git config --global --add safe.directory "$GITHUB_WORKSPACE"
fi

args=(repo-version --json)
if [ -n "${PRERELEASE_NAME:-}" ]; then
	args+=(--prerelease-name "$PRERELEASE_NAME")
fi

# The payload is a machine-read contract. Validate all of it BEFORE deriving
# version.env: `jq -r` in a command substitution cannot fail the step, so a
# contaminated stdout would otherwise yield a version.env of empty values that
# nothing notices until the release. TestRepoVersionJSONSatisfiesTheCIGuard
# keeps the producer side of this check in agreement.
VERSION_JSON="$(gol "${args[@]}")"
if ! jq -e '
	(.version_tag  | type) == "string"  and (.version_tag  | length) > 0 and
	(.base_version | type) == "string"  and (.base_version | length) > 0 and
	(.is_release   | type) == "boolean"
' >/dev/null 2>&1 <<<"$VERSION_JSON"; then
	echo "::error::gol repo-version --json did not emit a usable version payload."
	echo "--- raw stdout ---"
	printf '%s\n' "$VERSION_JSON" | tr '[:cntrl:]' '?'
	echo
	echo "--- end raw stdout ---"
	exit 1
fi

VERSION_TAG="$(jq -r '.version_tag' <<<"$VERSION_JSON")"
BASE_VERSION="$(jq -r '.base_version' <<<"$VERSION_JSON")"
IS_RELEASE="$(jq -r '.is_release' <<<"$VERSION_JSON")"

# A value carrying a newline would add lines to version.env and GITHUB_ENV.
for value in "$VERSION_TAG" "$BASE_VERSION"; do
	[[ "$value" =~ ^[0-9A-Za-z.+_-]+$ ]] || fail "gol repo-version --json returned an unusable version '$(printf '%s' "$value" | tr '[:cntrl:]' '?')'."
done

{
	echo "VERSION_TAG=$VERSION_TAG"
	echo "BASE_VERSION=$BASE_VERSION"
	echo "IS_RELEASE=$IS_RELEASE"
} >"$VERSION_FILE"

if [ -n "${GITHUB_ENV:-}" ]; then
	cat "$VERSION_FILE" >>"$GITHUB_ENV"
fi
if [ -n "${GITHUB_OUTPUT:-}" ]; then
	{
		echo "version_tag=$VERSION_TAG"
		echo "base_version=$BASE_VERSION"
		echo "is_release=$IS_RELEASE"
	} >>"$GITHUB_OUTPUT"
fi

echo "=== Version Info ==="
cat "$VERSION_FILE"
