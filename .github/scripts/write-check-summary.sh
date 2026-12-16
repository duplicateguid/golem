#!/usr/bin/env bash
#
# write-check-summary.sh — compose the pull request summary of failed checks.
#
# Usage: write-check-summary.sh [<failed> <heading>]...
#
# Lists each heading whose <failed> is "true". NEEDS_FAILED="true" (a needed job
# did not succeed) adds a pointer to the logs when no heading applies. Writes `failed` and,
# when true, `summary` to GITHUB_OUTPUT, and the summary to GITHUB_STEP_SUMMARY,
# which is where a fork PR, whose token cannot comment, shows it.
set -euo pipefail

readonly FALLBACK="Kindly review the logs for the error you are experiencing."

lines=()
while [ "$#" -ge 2 ]; do
  if [ "$1" = "true" ]; then
    lines+=("$2")
  fi
  shift 2
done
if [ "$#" -ne 0 ]; then
  echo "::error::write-check-summary.sh takes <failed> <heading> pairs." >&2
  exit 1
fi

if [ "${#lines[@]}" -eq 0 ] && [ "${NEEDS_FAILED:-}" = "true" ]; then
  lines+=("$FALLBACK")
fi

if [ "${#lines[@]}" -eq 0 ]; then
  echo "failed=false" >>"$GITHUB_OUTPUT"
  exit 0
fi

summary="$(printf '%s\n' "${lines[@]}")"
delimiter="ghadelimiter_${RANDOM}${RANDOM}"
{
  echo "failed=true"
  echo "summary<<${delimiter}"
  echo "$summary"
  echo "$delimiter"
} >>"$GITHUB_OUTPUT"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  echo "$summary" >>"$GITHUB_STEP_SUMMARY"
fi
