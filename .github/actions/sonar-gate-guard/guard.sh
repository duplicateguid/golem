#!/usr/bin/env bash
#
# Post the required Sonar check as FAILURE when no genuine verdict exists for a commit.
#
# The hazard this closes: `SonarQube Code Analysis` is produced by the SonarQube
# GitHub App, not by Actions. When the analysis never runs, the check is never posted, and
# GitHub treats a never-posted required check as permanently *pending* rather than failed.
# The pull request is then blocked by an absence: no red X, no annotation, nothing that
# looks like an error.
#
# This script only ever writes conclusion=failure. There is deliberately no code path that
# can post a successful conclusion: a green required check that measured nothing is strictly
# worse than the bug being fixed, because green is the one state nobody looks behind.
set -euo pipefail

: "${GH_TOKEN:?GH_TOKEN is required}"
: "${REPOSITORY:?REPOSITORY is required}"
: "${HEAD_SHA:?HEAD_SHA is required}"
: "${CHECK_NAME:?CHECK_NAME is required}"
: "${CHECK_TITLE:?CHECK_TITLE is required}"
: "${CHECK_SUMMARY:?CHECK_SUMMARY is required}"
: "${DETAILS_URL:?DETAILS_URL is required}"

WAIT_SECONDS="${WAIT_SECONDS:-0}"
POLL_INTERVAL_SECONDS="${POLL_INTERVAL_SECONDS:-15}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:-/dev/null}"
GITHUB_STEP_SUMMARY="${GITHUB_STEP_SUMMARY:-/dev/null}"

export CHECK_NAME

# A required context can be satisfied by either a check run or a commit status, so both are
# queried. Looking in only one place is exactly how you conclude "absent" about something
# that is present.
completed_check_run_exists() {
  local count
  count=$(gh api "repos/${REPOSITORY}/commits/${HEAD_SHA}/check-runs" \
    --method GET \
    -f check_name="${CHECK_NAME}" \
    --jq '[.check_runs[] | select(.status == "completed")] | length')
  [ "${count:-0}" -gt 0 ]
}

settled_commit_status_exists() {
  local count
  count=$(gh api "repos/${REPOSITORY}/commits/${HEAD_SHA}/status" \
    --jq '[.statuses[] | select(.context == env.CHECK_NAME and .state != "pending")] | length')
  [ "${count:-0}" -gt 0 ]
}

# A verdict is a *settled* result. An in-progress check run is not a verdict: it is the same
# indefinite pending state the guard exists to eliminate.
verdict_exists() {
  completed_check_run_exists || settled_commit_status_exists
}

wait_for_verdict() {
  local deadline now remaining nap
  deadline=$(( $(date +%s) + WAIT_SECONDS ))

  while true; do
    if verdict_exists; then
      return 0
    fi

    now=$(date +%s)
    if [ "${now}" -ge "${deadline}" ]; then
      return 1
    fi

    remaining=$(( deadline - now ))
    nap=$(( POLL_INTERVAL_SECONDS < remaining ? POLL_INTERVAL_SECONDS : remaining ))
    echo "No verdict for '${CHECK_NAME}' on ${HEAD_SHA} yet; retrying in ${nap}s (${remaining}s left)."
    sleep "${nap}"
  done
}

post_failing_verdict() {
  local payload check_id
  payload=$(jq -n \
    --arg name "${CHECK_NAME}" \
    --arg head_sha "${HEAD_SHA}" \
    --arg details_url "${DETAILS_URL}" \
    --arg title "${CHECK_TITLE}" \
    --arg summary "${CHECK_SUMMARY}" \
    '{
      name: $name,
      head_sha: $head_sha,
      status: "completed",
      conclusion: "failure",
      details_url: $details_url,
      output: { title: $title, summary: $summary }
    }')

  check_id=$(printf '%s' "${payload}" |
    gh api "repos/${REPOSITORY}/check-runs" --method POST --input - --jq '.id')

  echo "Posted '${CHECK_NAME}' as FAILURE on ${HEAD_SHA} (check run ${check_id})."
}

record_outcome() {
  local posted="$1" heading="$2"
  echo "posted=${posted}" >>"${GITHUB_OUTPUT}"
  {
    echo "### ${heading}"
    echo
    echo "- Check: \`${CHECK_NAME}\`"
    echo "- Commit: \`${HEAD_SHA}\`"
  } >>"${GITHUB_STEP_SUMMARY}"
}

main() {
  if wait_for_verdict; then
    echo "A genuine verdict for '${CHECK_NAME}' exists on ${HEAD_SHA}; the guard stays silent."
    record_outcome "false" "Sonar gate guard: genuine verdict present"
    return 0
  fi

  post_failing_verdict
  record_outcome "true" "Sonar gate guard: posted a FAILING verdict"
  {
    echo
    echo "${CHECK_SUMMARY}"
  } >>"${GITHUB_STEP_SUMMARY}"
}

main "$@"
