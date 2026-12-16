#!/bin/sh
# tool-check.sh — presence and minimum-version checking for `setup-dev doctor`.
#
# This file is SOURCED, not executed. It defines functions and does not run a
# check on its own, so a caller can drive `check_tool` with arbitrary arguments
# — which is what makes the version comparison testable without go-task, and
# go-task is not present in the container the test suite runs in.
#
# Counters. The caller must initialise PASS, WARN, FAIL and OUTDATED; every
# function here only increments them.
#
#   PASS      tool present, and at or above its minimum when one is declared
#   WARN      tool absent and optional
#   FAIL      tool absent and required
#   OUTDATED  tool present but below its declared minimum, or present with a
#             minimum declared and no readable version
#
# OUTDATED is deliberately distinct from FAIL: "you have not installed helm" and
# "the helm you have is too old" are different problems with different fixes,
# and `gol preflight` only solves the first.

# _tc_split VERSION — splits a dotted version into _tc_v1/_tc_v2/_tc_v3,
# defaulting absent components to 0 so "4" and "4.0.0" compare equal.
_tc_split() {
    _tc_saved_ifs=$IFS
    IFS='.'
    # Word-splitting on "." is the whole point here.
    # shellcheck disable=SC2086
    set -- $1
    IFS=$_tc_saved_ifs
    _tc_v1=${1:-0}
    _tc_v2=${2:-0}
    _tc_v3=${3:-0}
}

# version_ge ACTUAL MINIMUM — succeeds when ACTUAL >= MINIMUM.
#
# The comparison is component-wise over major.minor.patch, NOT lexical: a
# lexical test would rank "1.4.2" above "1.25" and pass exactly the toolchain
# this function exists to reject.
#
# Equality passes. A declared minimum is the lowest version the build is known
# to work with, so being at it is being supported; ">= 1.25" is what this
# plugin's own `go-env` task already means by GO_MIN_VERSION, and doctor must
# not disagree with it about the same number.
version_ge() {
    _tc_split "$1"
    _tc_a1=$_tc_v1
    _tc_a2=$_tc_v2
    _tc_a3=$_tc_v3

    _tc_split "$2"

    if [ "$_tc_a1" -ne "$_tc_v1" ]; then
        [ "$_tc_a1" -gt "$_tc_v1" ]
        return $?
    fi
    if [ "$_tc_a2" -ne "$_tc_v2" ]; then
        [ "$_tc_a2" -gt "$_tc_v2" ]
        return $?
    fi
    if [ "$_tc_a3" -ne "$_tc_v3" ]; then
        [ "$_tc_a3" -gt "$_tc_v3" ]
        return $?
    fi
    return 0
}

# tool_version BINARY VERSION_FLAG — prints the first dotted number found on the
# first line of the tool's version output, or nothing if there is none.
tool_version() {
    # VERSION_FLAG is intentionally unquoted: some tools need several words
    # ("version --client --short").
    # shellcheck disable=SC2086
    "$1" $2 2>&1 | head -1 | grep -oE '[0-9]+\.[0-9]+(\.[0-9]+)?' | head -1
}

# check_tool NAME BINARY VERSION_FLAG REQUIRED MIN_VERSION
#
#   REQUIRED     "yes" when a missing binary is a failure, "no" when optional.
#   MIN_VERSION  lowest acceptable version, or "" when the tool has none.
#
# These are two INDEPENDENT axes and must stay in separate parameters. They
# previously shared one positional slot, so a declared minimum such as "1.25"
# reached the function only as the truthy value of a required-flag and was never
# compared against anything. Every version pin in this plugin was inert for as
# long as that slot was shared; do not merge them again.
check_tool() {
    _tc_name="$1"
    _tc_binary="$2"
    _tc_flag="${3:---version}"
    _tc_required="$4"
    _tc_min="$5"

    if ! command -v "$_tc_binary" >/dev/null 2>&1; then
        _tc_report_missing
        return
    fi

    _tc_ver=$(tool_version "$_tc_binary" "$_tc_flag")

    if [ -z "$_tc_min" ]; then
        _tc_pass
        return
    fi

    if [ -z "$_tc_ver" ]; then
        # A minimum is declared and the tool's version cannot be read, so
        # whether it satisfies that minimum is unknown. Reporting a green tick
        # here would restate the defect this function was rewritten to remove:
        # an unverified toolchain presented as verified.
        printf '   %b✗%b %s — version not readable; requires >= %s\n' \
            "$TC_RED" "$TC_NC" "$_tc_name" "$_tc_min"
        OUTDATED=$((OUTDATED + 1))
        return
    fi

    if version_ge "$_tc_ver" "$_tc_min"; then
        _tc_pass
    else
        printf '   %b✗%b %s (%s) — requires >= %s\n' \
            "$TC_RED" "$TC_NC" "$_tc_name" "$_tc_ver" "$_tc_min"
        OUTDATED=$((OUTDATED + 1))
    fi
}

_tc_report_missing() {
    if [ "$_tc_required" = "yes" ]; then
        printf '   %b✗%b %s — not found\n' "$TC_RED" "$TC_NC" "$_tc_name"
        FAIL=$((FAIL + 1))
    else
        printf '   %b⚠%b %s — not found (optional)\n' \
            "$TC_YELLOW" "$TC_NC" "$_tc_name"
        WARN=$((WARN + 1))
    fi
}

_tc_pass() {
    if [ -n "$_tc_ver" ]; then
        printf '   %b✓%b %s (%s)\n' "$TC_GREEN" "$TC_NC" "$_tc_name" "$_tc_ver"
    else
        printf '   %b✓%b %s\n' "$TC_GREEN" "$TC_NC" "$_tc_name"
    fi
    PASS=$((PASS + 1))
}

# Colours, suppressed when NO_COLOR is set so output can be asserted on.
if [ -n "${NO_COLOR:-}" ]; then
    TC_GREEN=''
    TC_YELLOW=''
    TC_RED=''
    TC_BOLD=''
    TC_NC=''
else
    TC_GREEN='\033[0;32m'
    TC_YELLOW='\033[0;33m'
    TC_RED='\033[0;31m'
    TC_BOLD='\033[1m'
    TC_NC='\033[0m'
fi
