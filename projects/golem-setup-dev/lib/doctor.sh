#!/bin/sh
# doctor.sh — the body of `gol setup-dev doctor`.
#
# Checks that every tool the build needs is present AND, where the Taskfile
# declares a minimum version, that the installed tool actually meets it. Before
# this script existed the minimums were passed to the check function and never
# compared, so doctor reported a healthy workstation unconditionally.
#
# Required environment (supplied by Taskfile.yml, which owns the numbers because
# the `go-env` task compares against the same GO_MIN_VERSION):
#
#   GO_MIN_VERSION  minimum Go version, e.g. "1.25"
#   HELM_MAJOR      minimum Helm major version, e.g. "4"
#
# Both are checked with ${VAR:?} rather than defaulted. An empty minimum means
# "no minimum declared" to check_tool, so silently defaulting would restore the
# original defect — every tool passing — through the exact door it came in.
set -u

: "${GO_MIN_VERSION:?doctor.sh: GO_MIN_VERSION must be set by the caller}"
: "${HELM_MAJOR:?doctor.sh: HELM_MAJOR must be set by the caller}"

. "$(dirname "$0")/tool-check.sh"

PASS=0
WARN=0
FAIL=0
OUTDATED=0

printf '%b🔍 Checking required tools...%b\n' "$TC_BOLD" "$TC_NC"

#         name          binary     version flag                 required  minimum
check_tool "Go"         go         "version"                    yes       "$GO_MIN_VERSION"
check_tool "Task"       task       "--version"                  yes       ""
check_tool "Git"        git        "--version"                  yes       ""
check_tool "Docker"     docker     "--version"                  yes       ""
check_tool "Helm"       helm       "version"                    yes       "$HELM_MAJOR"
check_tool "kubectl"    kubectl    "version --client --short"   yes       ""
check_tool "GitHub CLI" gh         "--version"                  yes       ""

# Build tools (required for the full pipeline)
check_tool "jq"         jq         "--version"                  yes       ""
check_tool "yq"         yq         "--version"                  yes       ""
check_tool "Syft"       syft       "version"                    no        ""
check_tool "Grype"      grype      "version"                    no        ""

# Deployment tools (optional)
check_tool "Hauler"     hauler     "version"                    no        ""
check_tool "AWS CLI"    aws        "--version"                  no        ""

printf '\n'
printf '   Summary: %b%d passed%b, %b%d optional missing%b, %b%d required missing%b, %b%d outdated%b\n' \
    "$TC_GREEN" "$PASS" "$TC_NC" \
    "$TC_YELLOW" "$WARN" "$TC_NC" \
    "$TC_RED" "$FAIL" "$TC_NC" \
    "$TC_RED" "$OUTDATED" "$TC_NC"

if [ "$FAIL" -gt 0 ]; then
    printf '\n'
    printf '   Install missing tools with %bgol plugin install tools && gol tools install%b\n' "$TC_BOLD" "$TC_NC"
    printf '   (%bgol preflight%b shows the manual download for each).\n' "$TC_BOLD" "$TC_NC"
fi

if [ "$OUTDATED" -gt 0 ]; then
    printf '\n'
    printf '   %d tool(s) are installed but below their required version.\n' "$OUTDATED"
    printf '   Upgrade them; %bgol preflight%b reports the range each tool must satisfy.\n' \
        "$TC_BOLD" "$TC_NC"
fi

if [ "$FAIL" -gt 0 ] || [ "$OUTDATED" -gt 0 ]; then
    exit 1
fi
