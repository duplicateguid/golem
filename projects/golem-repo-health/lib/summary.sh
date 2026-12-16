#!/bin/sh
# summary.sh RESULTS_FILE
#
# Totals the verdicts recorded by lib/record.sh, prints the summary line, and
# turns the result into an exit status.
#
# Two defects lived here.
#
# 1. Each counter was read with `grep -c … || echo 0`. `grep -c` prints its
#    count — including "0" — on stdout AND exits 1 when nothing matched, so the
#    `|| echo 0` did not supply a missing value: it appended a SECOND zero to
#    the one grep had already printed. A zero counter became the two-line
#    string "0\n0", which broke the summary line across three lines and made
#    any arithmetic on it a shell error. Every counter shared the construct, so
#    a healthy repository — three or four counters at zero — was the worst
#    affected. Only grep's exit status needs neutralising.
#
# 2. The totals were printed and discarded, and the results file deleted, so
#    nothing downstream could act on a failure. A recorded FAIL now exits 1.
#    Warnings stay non-fatal on purpose: gitignore and its siblings warn on
#    healthy repositories.
set -u

results_file=${1:?summary.sh: results file path required}

if [ -n "${NO_COLOR:-}" ]; then
    GREEN=''
    YELLOW=''
    RED=''
    BOLD=''
    NC=''
else
    GREEN='\033[0;32m'
    YELLOW='\033[0;33m'
    RED='\033[0;31m'
    BOLD='\033[1m'
    NC='\033[0m'
fi

printf '\n'
printf '%b─── Summary ───%b\n' "$BOLD" "$NC"

if [ ! -f "$results_file" ]; then
    # A summary with nothing to summarise means the checks did not run. Saying
    # so and exiting 0 would make "verified nothing" look like "found nothing",
    # which is the failure this plugin was fixed to stop producing.
    printf 'No results recorded — no check reported a verdict.\n' >&2
    exit 2
fi

# count_verdict VERDICT — prints how many records carry that verdict.
count_verdict() {
    _n=$(grep -c "^$1 " "$results_file" 2>/dev/null) || true
    if [ -z "${_n:-}" ]; then
        _n=0
    fi
    printf '%s' "$_n"
}

PASS=$(count_verdict PASS)
WARN=$(count_verdict WARN)
FAIL=$(count_verdict FAIL)
INFO=$(count_verdict INFO)

FAILED_CHECKS=$(sed -n 's/^FAIL  *//p' "$results_file" | tr '\n' ' ')
FAILED_CHECKS=${FAILED_CHECKS% }

printf '%b%d passed%b  %b%d warnings%b  %b%d failed%b  %d info\n' \
    "$GREEN" "$PASS" "$NC" \
    "$YELLOW" "$WARN" "$NC" \
    "$RED" "$FAIL" "$NC" \
    "$INFO"

rm -f "$results_file"

if [ "$FAIL" -gt 0 ]; then
    # Name them. An exit code alone tells a caller that something failed, not
    # what, and the per-check output may be far up a long log.
    printf '\n%bFailed checks:%b %s\n' "$RED" "$NC" "$FAILED_CHECKS"
    exit 1
fi
