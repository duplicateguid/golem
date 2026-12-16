#!/usr/bin/env bash
# setup-golem.sh: the shell behind the setup-golem composite action.
#
# Usage:
#   setup-golem.sh install   put `gol` on PATH and designate it as GOLEM_BOOTSTRAP
#   setup-golem.sh plugins   install the requested plugins and, optionally, the toolchain
#
# Inputs (environment):
#   SOURCE            `release` or `artifact`.
#   VERSION           release mode: <major>-latest, <major>.<minor>-latest or an
#                     exact X.Y.Z; a leading `v` is accepted.
#   ARTIFACT_DIR      artifact mode: the directory the artifact was downloaded to.
#   INSTALL_DIR       release mode: where the downloaded `gol` is placed.
#   GOLEM_REPO        release mode: the repository releases are read from.
#   PLUGINS           whitespace-separated plugin names (plugins step).
#   TOOLCHAIN         `none` or `tools` (plugins step).
#   GH_TOKEN          token `gh` and `gol` use for release and plugin downloads.
#   GITHUB_PATH, GITHUB_ENV, GITHUB_OUTPUT   the runner's command files.
#
# Every value that reaches an annotation is printed through `printable`, so a
# newline in an input cannot start a workflow command of its own.
set -euo pipefail

readonly SOURCE_RELEASE="release"
readonly SOURCE_ARTIFACT="artifact"
readonly TOOLCHAIN_NONE="none"
readonly TOOLCHAIN_TOOLS="tools"
readonly BINARY="gol"
readonly ACCEPTED_FORMS="accepted forms: '<major>-latest' (e.g. 1-latest), '<major>.<minor>-latest' (e.g. 1.2-latest) or an exact 'X.Y.Z'; a leading 'v' is allowed"
readonly TOKEN_HINT="check that github-token (GOLEM_TOKEN) has read access to the repository"

fail() {
	echo "::error::$*"
	exit 1
}

# printable strips control characters so a value cannot inject a workflow command.
printable() {
	printf '%s' "$1" | tr '[:cntrl:]' '?'
}

append_to() {
	local file="$1" line="$2"
	[ -n "$file" ] || return 0
	printf '%s\n' "$line" >>"$file"
}

# designate exposes the binary at $1 and records the outputs.
designate() {
	local path="$1" dir version
	dir="$(cd "$(dirname "$path")" && pwd)"
	path="$dir/$(basename "$path")"
	append_to "${GITHUB_PATH:-}" "$dir"
	append_to "${GITHUB_ENV:-}" "GOLEM_BOOTSTRAP=$path"
	version="$("$path" version --json 2>/dev/null | jq -r '.version // empty' 2>/dev/null || true)"
	if [ -z "$version" ]; then
		echo "::warning::$path did not report a version through 'gol version --json'."
	fi
	append_to "${GITHUB_OUTPUT:-}" "golem-path=$path"
	append_to "${GITHUB_OUTPUT:-}" "golem-version=$version"
	echo "golem $version at $path is on PATH and designated as GOLEM_BOOTSTRAP."
}

install_from_artifact() {
	local dir="${ARTIFACT_DIR:-}"
	[ -n "$dir" ] || fail "ARTIFACT_DIR is not set."
	[ -f "$dir/$BINARY" ] || fail "The artifact holds no '$BINARY' at $(printable "$dir")/$BINARY."
	chmod +x "$dir/$BINARY"
	designate "$dir/$BINARY"
}

# normalize_version trims whitespace and a leading v/V.
normalize_version() {
	local v="$1"
	v="${v#"${v%%[![:space:]]*}"}"
	v="${v%"${v##*[![:space:]]}"}"
	if [[ "$v" =~ ^[vV][0-9] ]]; then
		v="${v:1}"
	fi
	printf '%s' "$v"
}

# RESOLVED_TAG is set by resolve_version. A global rather than a command
# substitution, so a failure's ::error:: annotation reaches the log.
RESOLVED_TAG=""

# resolve_line sets RESOLVED_TAG to the highest stable X.Y.Z release whose major (and, when
# $2 is set, minor) match. Drafts, prereleases and non-X.Y.Z tags are ignored.
resolve_line() {
	local major="$1" minor="$2" tags tag
	tags="$(gh api --paginate "repos/$GOLEM_REPO/releases?per_page=100" --jq '.[] | select(.draft != true and .prerelease != true) | .tag_name')" ||
		fail "Could not list the releases of $GOLEM_REPO; $TOKEN_HINT."
	tag="$(jq -Rr --arg major "$major" --arg minor "$minor" -s '
			[ split("\n")[]
			  | select(test("^[0-9]+\\.[0-9]+\\.[0-9]+$"))
			  | { tag: ., v: (split(".") | map(tonumber)) }
			  | select(.v[0] == ($major | tonumber))
			  | select($minor == "" or .v[1] == ($minor | tonumber)) ]
			| max_by(.v) | .tag // empty' <<<"$tags")"
	[ -n "$tag" ] || fail "No stable golem release in $GOLEM_REPO matches '$(printable "$VERSION")'."
	RESOLVED_TAG="$tag"
}

resolve_version() {
	local v
	v="$(normalize_version "${VERSION:-}")"
	if [[ "$v" =~ ^([0-9]+)-latest$ ]]; then
		resolve_line "${BASH_REMATCH[1]}" ""
	elif [[ "$v" =~ ^([0-9]+)\.([0-9]+)-latest$ ]]; then
		resolve_line "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
	elif [[ "$v" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
		RESOLVED_TAG="$v"
	else
		fail "Invalid golem version '$(printable "${VERSION:-}")'. $ACCEPTED_FORMS."
	fi
}

install_from_release() {
	local existing dir tag
	if existing="$(command -v "$BINARY")"; then
		echo "Using the $BINARY already on PATH; the requested version '$(printable "${VERSION:-}")' is not checked against it."
		designate "$existing"
		return 0
	fi
	: "${GOLEM_REPO:?GOLEM_REPO is not set}"
	resolve_version
	tag="$RESOLVED_TAG"
	dir="${INSTALL_DIR:?INSTALL_DIR is not set}"
	mkdir -p "$dir"
	echo "Downloading golem $tag from $GOLEM_REPO."
	gh release download "$tag" --repo "$GOLEM_REPO" --pattern "$BINARY" --dir "$dir" --clobber ||
		fail "Could not download '$BINARY' from release $tag of $GOLEM_REPO; check that the release has that asset and $TOKEN_HINT."
	[ -f "$dir/$BINARY" ] || fail "Release $tag of $GOLEM_REPO has no '$BINARY' asset."
	chmod +x "$dir/$BINARY"
	designate "$dir/$BINARY"
}

cmd_install() {
	case "${SOURCE:-}" in
	"$SOURCE_ARTIFACT") install_from_artifact ;;
	"$SOURCE_RELEASE") install_from_release ;;
	*) fail "Unknown source '$(printable "${SOURCE:-}")'; use '$SOURCE_RELEASE' or '$SOURCE_ARTIFACT'." ;;
	esac
}

install_plugin() {
	local name="$1"
	[[ "$name" =~ ^[a-z0-9][a-z0-9-]*$ ]] || fail "Invalid plugin name '$(printable "$name")'."
	echo "Installing golem plugin $name."
	"$BINARY" plugin install "$name"
}

cmd_plugins() {
	local toolchain="${TOOLCHAIN:-$TOOLCHAIN_NONE}" name tools_listed=false
	local -a names=()
	case "$toolchain" in
	"$TOOLCHAIN_NONE" | "$TOOLCHAIN_TOOLS") ;;
	*) fail "Unknown toolchain '$(printable "$toolchain")'; use '$TOOLCHAIN_NONE' or '$TOOLCHAIN_TOOLS'." ;;
	esac
	# Split on whitespace without pathname expansion: a `*` is a bad name, not a glob.
	read -r -d '' -a names <<<"${PLUGINS:-}" || true
	for name in "${names[@]}"; do
		install_plugin "$name"
		[ "$name" != "$TOOLCHAIN_TOOLS" ] || tools_listed=true
	done
	[ "$toolchain" = "$TOOLCHAIN_TOOLS" ] || return 0
	command -v aqua >/dev/null || fail "toolchain 'tools' needs aqua on PATH."
	[ "$tools_listed" = true ] || install_plugin "$TOOLCHAIN_TOOLS"
	"$BINARY" tools install --yes
}

case "${1:-}" in
install) cmd_install ;;
plugins) cmd_plugins ;;
*) fail "usage: setup-golem.sh install|plugins" ;;
esac
