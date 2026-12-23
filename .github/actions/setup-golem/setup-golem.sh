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
#   PLUGIN_SYNC       `auto`, `always` or `never` (plugins step): run
#                     `gol plugin sync --dir "$GITHUB_WORKSPACE"` after installing
#                     the plugins; `auto` runs it when the workspace has a lock.
#   GITHUB_WORKSPACE  the checkout the plugin sync reads (plugins step).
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
readonly SYNC_AUTO="auto"
readonly SYNC_ALWAYS="always"
readonly SYNC_NEVER="never"
readonly LOCK_FILE=".golem/plugins.lock"
readonly BINARY="gol"
readonly ACCEPTED_FORMS="accepted forms: '<major>-latest' (e.g. 1-latest), '<major>.<minor>-latest' (e.g. 1.2-latest) or an exact 'X.Y.Z'; a leading 'v' is allowed"
readonly TOKEN_HINT="check that github-token (GOLEM_TOKEN) has read access to the repository"
# What gh prints when GitHub answers 404, as it does for a private repository
# the token cannot read.
readonly NOT_FOUND_PATTERN='HTTP 404|release not found'
readonly RUN_TOKEN_HINT="the likely cause is that the run token cannot read a private repository: set the GOLEM_TOKEN secret to a token with read access to it"

fail() {
	echo "::error::$*"
	exit 1
}

# printable strips control characters so a value cannot inject a workflow command.
printable() {
	printf '%s' "$1" | tr '[:cntrl:]' '?'
}

# access_hint names the fix for a failed gh run that printed $1.
access_hint() {
	if [ -n "${GITHUB_ACTIONS:-}" ] && [[ "$1" =~ $NOT_FOUND_PATTERN ]]; then
		printf '%s' "$RUN_TOKEN_HINT"
	else
		printf '%s' "$TOKEN_HINT"
	fi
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
	# stderr is captured for access_hint; the version filter below drops any of
	# it that a successful run leaves in tags.
	if ! tags="$(gh api --paginate "repos/$GOLEM_REPO/releases?per_page=100" --jq '.[] | select(.draft != true and .prerelease != true) | .tag_name' 2>&1)"; then
		printf '%s\n' "$tags" >&2
		fail "Could not list the releases of $GOLEM_REPO; $(access_hint "$tags")."
	fi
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
	local existing dir tag out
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
	if ! out="$(gh release download "$tag" --repo "$GOLEM_REPO" --pattern "$BINARY" --dir "$dir" --clobber 2>&1)"; then
		printf '%s\n' "$out" >&2
		fail "Could not download '$BINARY' from release $tag of $GOLEM_REPO; check that the release has that asset and $(access_hint "$out")."
	fi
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

# sync_plugins runs `gol plugin sync` over the checkout when PLUGIN_SYNC asks
# for it: `always`, or `auto` and the checkout has a lock. A failed sync fails
# the step.
sync_plugins() {
	local mode="$1" workspace="${GITHUB_WORKSPACE:-$PWD}"
	case "$mode" in
	"$SYNC_NEVER") return 0 ;;
	"$SYNC_AUTO") [ -f "$workspace/$LOCK_FILE" ] || return 0 ;;
	esac
	"$BINARY" plugin sync --dir "$workspace" ||
		fail "'gol plugin sync' failed for $(printable "$workspace/$LOCK_FILE"); run 'gol plugin sync' locally to see why."
}

# export_aqua_config hands later steps what aqua's shims need to run the tools
# `gol tools install` added: aqua reads its global config and policy only from
# the environment. The defaults are the paths `gol tools` resolves, and a value
# the caller set is left alone.
export_aqua_config() {
	local config="${AQUA_GLOBAL_CONFIG:-}" root="${AQUA_ROOT_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/aquaproj-aqua}"
	append_to "${GITHUB_PATH:-}" "$root/bin"
	if [ -z "$config" ]; then
		config="${XDG_CONFIG_HOME:-$HOME/.config}/aquaproj-aqua/aqua.yaml"
		append_to "${GITHUB_ENV:-}" "AQUA_GLOBAL_CONFIG=$config"
	fi
	if [ -z "${AQUA_POLICY_CONFIG:-}" ]; then
		config="${config#"${config%%[!:]*}"}"
		append_to "${GITHUB_ENV:-}" "AQUA_POLICY_CONFIG=$(dirname "${config%%:*}")/aqua-policy.yaml"
	fi
}

cmd_plugins() {
	local toolchain="${TOOLCHAIN:-$TOOLCHAIN_NONE}" sync="${PLUGIN_SYNC:-$SYNC_AUTO}" name tools_listed=false
	local -a names=()
	case "$toolchain" in
	"$TOOLCHAIN_NONE" | "$TOOLCHAIN_TOOLS") ;;
	*) fail "Unknown toolchain '$(printable "$toolchain")'; use '$TOOLCHAIN_NONE' or '$TOOLCHAIN_TOOLS'." ;;
	esac
	case "$sync" in
	"$SYNC_AUTO" | "$SYNC_ALWAYS" | "$SYNC_NEVER") ;;
	*) fail "Unknown plugin-sync '$(printable "$sync")'; use '$SYNC_AUTO', '$SYNC_ALWAYS' or '$SYNC_NEVER'." ;;
	esac
	# Split on whitespace without pathname expansion: a `*` is a bad name, not a glob.
	read -r -d '' -a names <<<"${PLUGINS:-}" || true
	for name in "${names[@]}"; do
		install_plugin "$name"
		[ "$name" != "$TOOLCHAIN_TOOLS" ] || tools_listed=true
	done
	sync_plugins "$sync"
	[ "$toolchain" = "$TOOLCHAIN_TOOLS" ] || return 0
	command -v aqua >/dev/null || fail "toolchain 'tools' needs aqua on PATH."
	[ "$tools_listed" = true ] || install_plugin "$TOOLCHAIN_TOOLS"
	"$BINARY" tools install --yes
	export_aqua_config
}

case "${1:-}" in
install) cmd_install ;;
plugins) cmd_plugins ;;
*) fail "usage: setup-golem.sh install|plugins" ;;
esac
