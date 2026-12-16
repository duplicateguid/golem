#!/usr/bin/env bash
# verify-release-assets.sh — pure release-asset verification for the golem-release action.
#
# The failure mode this exists to prevent is a SILENT one: a caller asks for
# assets via `files`, every pattern expands to nothing (wrong path, artifact
# never downloaded, build step skipped), and the release is still published —
# green, tagged, and empty. `softprops/action-gh-release` is deliberately run
# with `fail_on_unmatched_files: false` so that a partially-matching pattern set
# still uploads what it found, which means it will not catch this either.
# Callers that attach a binary plus SBOMs depend on this check to guarantee the
# artifacts actually made it onto the release.
#
# It therefore has to answer exactly one question — "will the uploader find
# anything?" — which means parsing `files` the way the uploader does. A guard
# that parsed it differently would be worse than none: it would either block
# releases that are fine, or (worse, and the very bug class this file exists to
# close) pass a release that uploads nothing. The rules below are transcribed
# from softprops/action-gh-release at the SHA pinned in
# .github/actions/golem-release/action.yml (src/util.ts: `smartSplit`,
# `parseInputFiles`, `expandHomePattern`, `paths`):
#
#   1. Split on newlines, then on commas that are NOT inside a `{...}` group.
#   2. Trim each resulting pattern; discard the empty ones.
#   3. Expand a leading `~` / `~/`.
#   4. Expand `{a,b}` alternations, then glob — including `**` — with dotfiles
#      matched (the uploader globs with `dot: true`).
#   5. Count only regular files; a directory is not an uploadable asset.
#
# One known divergence, verified fail-safe: the uploader's globber resolves a
# `..` segment lexically, so `dist/a.zip/../a.zip` matches even though `dist/a.zip`
# is not a directory, whereas bash requires each segment to exist. Every `..`
# through a real directory agrees. The guard therefore only ever UNDER-counts
# here, which fails the release loudly and can never wave an empty one through —
# the direction that matters. The parity harness that measured this against the
# uploader's own code was not carried over; re-derive it when bumping the pin.
#
# A pattern is a single unit: an embedded space belongs to the pattern and is
# not a separator. Splitting on spaces would over-count and let an empty release
# through — the exact hole this guard is meant to close.
#
# Pure: no network, no gh/git/CLI calls — it only expands globs and stats files,
# so projects/golem/tests/integration/golem_release_action_test.go can drive it
# directly against fixtures.
#
# Inputs (environment):
#   FILES              Newline-separated glob patterns (the action's `files` input).
#                      Empty or whitespace-only means no assets were requested,
#                      which is not an error.
#   FAIL_ON_NO_ASSETS  "true" (the action's default) => fail when FILES is
#                      non-empty but nothing matched. Any other value => warn only.
#   GITHUB_OUTPUT      Optional. When set, `asset_count=<n>` is appended to it.
#
# Exit status: 0 = verified (or nothing requested), 1 = FILES was non-empty, no
# file matched any pattern, and FAIL_ON_NO_ASSETS is "true".
set -euo pipefail

# nullglob: unmatched patterns expand to nothing rather than the literal string.
# globstar: enables recursive '**' expansion (e.g. ./artifacts/projects/**/*).
# extglob:  enables +(a|b) / !(x) / @(...) etc., which the uploader's globber
#           also understands.
# dotglob:  matches dotfiles, mirroring the uploader's `dot: true`.
#
# dotglob is a deliberate choice, not an inherited one. It means a caller passing
# `./artifacts/*` has a stray `.gitkeep` counted as an asset, so a release whose
# real assets all failed to build could pass this guard on the strength of a
# dotfile. That is uncomfortable, but the alternative is worse: the uploader
# WOULD attach that dotfile, so a guard without dotglob would report zero and
# hard-fail a release that is about to publish successfully. This step's contract
# is "will the uploader attach anything", not "are the attachments any good" —
# distinguishing a wanted asset from a junk one is the caller's pattern's job.
# The `dotfile-only-directory-still-counts` fixture pins this behaviour so the
# decision cannot be reversed by accident.
shopt -s globstar nullglob dotglob extglob

FILES="${FILES:-}"
FAIL_ON_NO_ASSETS="${FAIL_ON_NO_ASSETS:-true}"

is_blank() {
	# True when "$1" is empty or contains only whitespace (spaces, tabs, newlines).
	# `files` is a multi-line YAML input, so trailing newlines and indentation are
	# routine and must not be mistaken for a requested pattern.
	[ -z "${1//[[:space:]]/}" ]
}

trim() {
	local s="$1"
	s="${s#"${s%%[![:space:]]*}"}"
	s="${s%"${s##*[![:space:]]}"}"
	printf '%s' "${s}"
}

emit_asset_count() {
	# No-op outside Actions so the script stays runnable locally.
	if [ -n "${GITHUB_OUTPUT:-}" ]; then
		printf 'asset_count=%s\n' "$1" >>"${GITHUB_OUTPUT}"
	fi
}

split_patterns() {
	# Mirrors the uploader's `smartSplit`: emit one pattern per line, splitting
	# "$1" on commas at brace depth 0, trimming each field and dropping empties.
	local line="$1"
	local current="" depth=0
	local i ch field
	for ((i = 0; i < ${#line}; i++)); do
		ch="${line:i:1}"
		case "${ch}" in
		'{') depth=$((depth + 1)) ;;
		'}') depth=$((depth - 1)) ;;
		esac
		if [ "${ch}" = "," ] && [ "${depth}" -eq 0 ]; then
			field="$(trim "${current}")"
			if [ -n "${field}" ]; then
				printf '%s\n' "${field}"
			fi
			current=""
		else
			current+="${ch}"
		fi
	done
	field="$(trim "${current}")"
	if [ -n "${field}" ]; then
		printf '%s\n' "${field}"
	fi
}
next_unescaped() {
	# Echoes the index of the first unescaped occurrence of character "$2" in
	# "$1" at or after index "$3", or -1. Escape awareness is not optional: the
	# uploader's brace expander treats `\,` and `\{` as literals, so a scanner
	# that ignored escapes would split `{a\,b,c}` into three alternatives and
	# report matches for files that are never uploaded — an empty release with a
	# non-zero asset_count, which is exactly what this guard exists to prevent.
	local s="$1" want="$2" i="$3"
	local ch
	while [ "${i}" -lt "${#s}" ]; do
		ch="${s:i:1}"
		if [ "${ch}" = "\\" ]; then
			i=$((i + 2))
			continue
		fi
		if [ "${ch}" = "${want}" ]; then
			printf '%s' "${i}"
			return 0
		fi
		i=$((i + 1))
	done
	printf '%s' "-1"
}

# A brace range is a convenience; it must never become a way to hang the release
# job. Expansions beyond this many values are refused and the group is treated
# literally (which fails loudly) rather than materialised.
RANGE_EXPANSION_LIMIT=10000

is_small_int() {
	# True when "$1" is an integer bash can safely compare and iterate over.
	# The digit-length bound keeps values inside int64 without relying on the
	# arithmetic evaluation that would itself overflow.
	[[ "$1" =~ ^-?[0-9]+$ ]] && [ "${#1}" -le 15 ]
}

format_range_value() {
	# $1 value, $2 "yes" to zero-pad, $3 width. Padding keeps a leading '-'.
	local value="$1" pad="$2" width="$3"
	if [ "${pad}" != "yes" ]; then
		printf '%s\n' "${value}"
	elif [ "${value#-}" != "${value}" ]; then
		printf -- '-%0*d\n' "$((width - 1))" "${value#-}"
	else
		printf '%0*d\n' "${width}" "${value}"
	fi
}

expand_range() {
	# Expands a `{1..9}` / `{1..9..2}` / `{a..z}` brace body, one value per line,
	# mirroring the `brace-expansion` package behind the uploader's globber.
	# Prints nothing when "$1" is not a range, leaving it to be treated literally.
	local body="$1"
	local from to step

	if [[ "${body}" =~ ^(-?[0-9]+)\.\.(-?[0-9]+)(\.\.(-?[0-9]+))?$ ]]; then
		from="${BASH_REMATCH[1]}"
		to="${BASH_REMATCH[2]}"
		step="${BASH_REMATCH[4]:-1}"
		step="${step#-}"
		# Refuse endpoints bash cannot compare as integers. Without this,
		# `{99999999999999999999..1}` makes the `-le` test below fail with
		# "integer expression expected"; because that test is an `if` condition
		# `set -e` does not fire, control falls into the descending branch, and
		# the C-style loop wraps the overflowed literal and never terminates —
		# an unbounded loop buffering into mapfile inside a release job, with no
		# error output to explain the hang. Treating the group as literal instead
		# makes the pattern match nothing, which fails the release loudly and
		# safely. Also cap the expansion: a range is a convenience, not a licence
		# to materialise millions of candidate paths on a runner.
		if ! is_small_int "${from}" || ! is_small_int "${to}" || ! is_small_int "${step}"; then
			return 0
		fi
		if [ "${step}" -eq 0 ]; then
			step=1
		fi
		local span=$((from > to ? from - to : to - from))
		if [ $((span / step)) -ge "${RANGE_EXPANSION_LIMIT}" ]; then
			echo "::warning::Brace range '{${body}}' expands to more than ${RANGE_EXPANSION_LIMIT} values; treating it as a literal." >&2
			return 0
		fi
		# brace-expansion zero-pads when either endpoint is written with a
		# leading zero (e.g. {01..10} -> 01 02 ... 10).
		local width=0 pad="no"
		if [[ "${from}" =~ ^-?0[0-9] ]] || [[ "${to}" =~ ^-?0[0-9] ]]; then
			pad="yes"
			width="${#from}"
			if [ "${#to}" -gt "${width}" ]; then
				width="${#to}"
			fi
		fi
		local i
		if [ "${from}" -le "${to}" ]; then
			for ((i = from; i <= to; i += step)); do
				format_range_value "${i}" "${pad}" "${width}"
			done
		else
			for ((i = from; i >= to; i -= step)); do
				format_range_value "${i}" "${pad}" "${width}"
			done
		fi
		return 0
	fi

	if [[ "${body}" =~ ^([a-zA-Z])\.\.([a-zA-Z])(\.\.(-?[0-9]+))?$ ]]; then
		from="$(printf '%d' "'${BASH_REMATCH[1]}")"
		to="$(printf '%d' "'${BASH_REMATCH[2]}")"
		step="${BASH_REMATCH[4]:-1}"
		step="${step#-}"
		if ! is_small_int "${step}"; then
			return 0
		fi
		if [ "${step}" -eq 0 ]; then
			step=1
		fi
		local c chr
		if [ "${from}" -le "${to}" ]; then
			for ((c = from; c <= to; c += step)); do
				printf -v chr '%b' "\\x$(printf '%02x' "${c}")"
				printf '%s\n' "${chr}"
			done
		else
			for ((c = from; c >= to; c -= step)); do
				printf -v chr '%b' "\\x$(printf '%02x' "${c}")"
				printf '%s\n' "${chr}"
			done
		fi
		return 0
	fi

	return 0
}

expand_braces() {
	# Emit one line per `{a,b}` alternation or `{a..z}` range of "$1",
	# recursively, so the results can be handed to bash's globber — which does
	# NOT brace-expand the result of a variable expansion, unlike the glob
	# library the uploader uses.
	#
	# Implemented by hand rather than with `eval`, which would execute whatever
	# the caller put in `files`. Escaped braces and commas are honoured as
	# literals, and an unbalanced or non-alternating group (`{a}`) is left alone —
	# all three matching the uploader.
	local s="$1"
	local open close

	open="$(next_unescaped "${s}" '{' 0)"
	if [ "${open}" -lt 0 ]; then
		printf '%s\n' "${s}"
		return 0
	fi

	# Walk to the brace that closes this group, honouring nesting and escapes.
	local depth=0 i="${open}" ch
	close=-1
	while [ "${i}" -lt "${#s}" ]; do
		ch="${s:i:1}"
		if [ "${ch}" = "\\" ]; then
			i=$((i + 2))
			continue
		fi
		if [ "${ch}" = "{" ]; then
			depth=$((depth + 1))
		elif [ "${ch}" = "}" ]; then
			depth=$((depth - 1))
			if [ "${depth}" -eq 0 ]; then
				close="${i}"
				break
			fi
		fi
		i=$((i + 1))
	done
	if [ "${close}" -lt 0 ]; then
		printf '%s\n' "${s}"
		return 0
	fi

	local prefix="${s:0:open}"
	local body="${s:open+1:close-open-1}"
	local suffix="${s:close+1}"

	# Split the body on top-level, unescaped commas.
	local alts=() current="" alt
	depth=0
	i=0
	while [ "${i}" -lt "${#body}" ]; do
		ch="${body:i:1}"
		if [ "${ch}" = "\\" ]; then
			current+="${ch}${body:i+1:1}"
			i=$((i + 2))
			continue
		fi
		case "${ch}" in
		'{') depth=$((depth + 1)) ;;
		'}') depth=$((depth - 1)) ;;
		esac
		if [ "${ch}" = "," ] && [ "${depth}" -eq 0 ]; then
			alts+=("${current}")
			current=""
		else
			current+="${ch}"
		fi
		i=$((i + 1))
	done
	alts+=("${current}")

	if [ "${#alts[@]}" -le 1 ]; then
		# No alternation — but it may still be a `{a..z}` range. If it is not,
		# the braces are literal and the pattern passes through untouched.
		local range_values=()
		mapfile -t range_values < <(expand_range "${body}")
		if [ "${#range_values[@]}" -gt 0 ]; then
			for alt in "${range_values[@]}"; do
				expand_braces "${prefix}${alt}${suffix}"
			done
		else
			printf '%s\n' "${s}"
		fi
		return 0
	fi

	for alt in "${alts[@]}"; do
		expand_braces "${prefix}${alt}${suffix}"
	done
}

expand_tilde() {
	# Mirrors the uploader's `expandHomePattern`. Left alone when HOME is unset,
	# which is also what a shell would do with a bare `~`.
	local s="$1"
	if [ -z "${HOME:-}" ]; then
		printf '%s' "${s}"
	elif [ "${s}" = "~" ]; then
		printf '%s' "${HOME}"
	elif [ "${s#\~/}" != "${s}" ]; then
		printf '%s/%s' "${HOME}" "${s#\~/}"
	elif [ "${s#\~\\}" != "${s}" ]; then
		printf '%s/%s' "${HOME}" "${s#\~\\}"
	else
		printf '%s' "${s}"
	fi
}
escape_to_brackets() {
	# Rewrites backslash escapes into single-character bracket expressions
	# (`\,` -> `[,]`), which is how bash matches a literal that the uploader's
	# globber would have unescaped.
	#
	# Needed because bash only applies pathname expansion to a word containing a
	# glob metacharacter. `dist/my\ report.pdf` contains none, so bash leaves it
	# completely untouched — backslash and all — and the file is never found,
	# failing a release that would have uploaded fine.
	#
	# Two subtleties, both of which failed OPEN before they were handled:
	#
	#   * `\!` must become `[\!]`, not a bare `!`. With extglob on, a bare `!(`
	#     is bash's negation operator, so an escaped literal `!` would match
	#     every file that is NOT the alternative — a large asset_count for a
	#     release the uploader attaches nothing to.
	#   * Inside an existing `[...]` class, wrapping an escape in another
	#     `[...]` does not add a literal, it changes the class membership and
	#     can widen it. Bash honours backslash escapes inside a bracket
	#     expression, so within one the escape is passed through untouched.
	local s="$1" out="" i=0
	local ch nxt in_bracket="no" bracket_pos=-1
	while [ "${i}" -lt "${#s}" ]; do
		ch="${s:i:1}"
		if [ "${ch}" = "\\" ] && [ $((i + 1)) -lt "${#s}" ]; then
			nxt="${s:i+1:1}"
			if [ "${in_bracket}" = "yes" ]; then
				out+="${ch}${nxt}"
			elif [ "${nxt}" = "]" ]; then
				out+='[]]'
			elif [ "${nxt}" = "\\" ]; then
				out+='[\\]'
			else
				out+="[\\${nxt}]"
			fi
			i=$((i + 2))
			continue
		fi
		if [ "${in_bracket}" = "no" ] && [ "${ch}" = "[" ]; then
			in_bracket="yes"
			# A leading '!'/'^' negates and a leading ']' is a literal member, so
			# neither closes the class.
			bracket_pos=0
		elif [ "${in_bracket}" = "yes" ]; then
			if [ "${ch}" = "]" ] && [ "${bracket_pos}" -gt 0 ]; then
				in_bracket="no"
			elif [ "${bracket_pos}" -eq 0 ] && { [ "${ch}" = "!" ] || [ "${ch}" = "^" ]; }; then
				bracket_pos=0
				out+="${ch}"
				i=$((i + 1))
				continue
			fi
			bracket_pos=$((bracket_pos + 1))
		fi
		out+="${ch}"
		i=$((i + 1))
	done
	printf '%s' "${out}"
}

glob_matches() {
	# Emits, NUL-separated, every regular file matching the single glob "$1".
	# IFS is emptied so the pattern is not split on whitespace; only pathname
	# expansion may turn it into multiple words. Directories are skipped — they
	# are not uploadable assets.
	local IFS=''
	# shellcheck disable=SC2206 # deliberate pathname expansion of a glob pattern
	local matches=($1)
	local entry
	if [ "${#matches[@]}" -eq 0 ]; then
		return 0
	fi
	for entry in "${matches[@]}"; do
		if [ -f "${entry}" ]; then
			printf '%s\0' "${entry}"
		fi
	done
}

count_pattern_files() {
	# Echoes the number of DISTINCT regular files matched by pattern "$1" across
	# all of its brace expansions. Distinct matters: the uploader issues one glob
	# call per pattern and de-duplicates within it, so summing the expansions
	# would over-report `asset_count` whenever alternatives overlap (`{a,a}.zip`).
	local pattern="$1"
	local -A seen=()
	local expansion match
	# Tilde expansion happens on the RAW pattern, before brace expansion, because
	# that is the order the uploader uses (expandHomePattern feeds glob, and glob
	# does not tilde-expand its own brace results). Expanding afterwards would
	# resolve a `~` that only becomes leading post-expansion — `{~,.}/x` — which
	# the uploader leaves literal, reporting assets for a release with none.
	while IFS= read -r expansion; do
		expansion="$(escape_to_brackets "${expansion}")"
		while IFS= read -r -d '' match; do
			seen["${match}"]=1
		done < <(glob_matches "${expansion}")
	done < <(expand_braces "$(expand_tilde "${pattern}")")
	printf '%s' "${#seen[@]}"
}

if is_blank "${FILES}"; then
	emit_asset_count 0
	echo "No 'files' patterns were supplied — the release will be created without assets."
	exit 0
fi

total=0
while IFS= read -r line; do
	# Tolerate CRLF, which the uploader strips via its /\r?\n/ split.
	line="${line%$'\r'}"
	while IFS= read -r pattern; do
		matched="$(count_pattern_files "${pattern}")"
		if [ "${matched}" -eq 0 ]; then
			echo "::warning::Pattern '${pattern}' matched no files."
		else
			echo "Pattern '${pattern}' matched ${matched} file(s)."
		fi
		total=$((total + matched))
	done < <(split_patterns "${line}")
done <<<"${FILES}"

emit_asset_count "${total}"

if [ "${total}" -eq 0 ]; then
	empty_msg="'files' was specified but no files matched any pattern — the release would have no assets attached."
	# The pattern list alone is rarely enough to debug this: the usual causes are
	# upstream of the patterns, and one of them destroys the evidence.
	hint_msg="Check that the build actually produced the files, that the artifact was downloaded before this step, and that they were not deleted first — a checkout after the download removes a non-matching workspace before 'git init' regardless of the 'clean' input. The caller owns checkout-then-download ordering."
	if [ "${FAIL_ON_NO_ASSETS}" = "true" ]; then
		echo "::error::${empty_msg}"
		echo "${hint_msg}"
		exit 1
	fi
	echo "::warning::${empty_msg}"
	echo "${hint_msg}"
	exit 0
fi

echo "Verified ${total} release asset(s) matched the 'files' patterns."
