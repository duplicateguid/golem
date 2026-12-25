#!/usr/bin/env bash
# Fails unless the jobs of this workflow run concluded as expected.
#
# Usage: assert-job-conclusions.sh '<job>=<success|skipped>'...
#
# <job> is the name GitHub shows for it, such as `golem_ci / CI result`. It
# also covers the jobs of a called workflow, listed as `<job> / <name>`:
#   success  at least one succeeded and the rest succeeded or were skipped
#   skipped  all were skipped
# A job that is not in the run at all fails either way, so a renamed job cannot
# pass as a skipped one.
#
# Needs GH_TOKEN with `actions: read`, and the GITHUB_REPOSITORY,
# GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT that a run sets.
set -euo pipefail

if [ "$#" -eq 0 ]; then
  echo "::error::no expectations given"
  exit 1
fi

jobs=$(gh api --paginate \
  "repos/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}/attempts/${GITHUB_RUN_ATTEMPT}/jobs?per_page=100" \
  --jq '.jobs[] | [.name, .conclusion // "none"] | @tsv')

# conclusions <job> prints the conclusion of the job and of each job under it.
conclusions() {
  local name conclusion
  while IFS=$'\t' read -r name conclusion; do
    if [[ "$name" == "$1" || "$name" == "$1 / "* ]]; then echo "$conclusion"; fi
  done <<< "$jobs"
}

# met <want> <conclusion>... succeeds when the conclusions satisfy <want>.
met() {
  local want="$1" seen=false conclusion
  shift
  for conclusion in "$@"; do
    if [ "$conclusion" = "$want" ]; then
      seen=true
    elif [ "$conclusion" != skipped ]; then
      return 1
    fi
  done
  [ "$seen" = true ]
}

failed=false
for expectation in "$@"; do
  job="${expectation%=*}"
  want="${expectation##*=}"
  case "$want" in
    success | skipped) ;;
    *)
      echo "::error::'${expectation}' wants neither success nor skipped"
      exit 1 ;;
  esac
  mapfile -t got < <(conclusions "$job")
  if met "$want" "${got[@]}"; then
    echo "${job}: ${want}"
  else
    echo "::error::${job}: want ${want}, got '${got[*]:-no such job}'"
    failed=true
  fi
done
if [ "$failed" = true ]; then exit 1; fi
