#!/usr/bin/env bash
#
# check-pr-commits.sh — require every commit of a pull request to have a
# Conventional Commits subject. Merge commits are left out.
#
# Environment:
#   REPO       owner/name of the repository (required).
#   PR_NUMBER  number of the pull request (required).
#   GH_TOKEN   token for gh (read by gh itself).
#
# The API lists at most 250 commits of a pull request; later ones are not checked.
set -euo pipefail

. "$(dirname "${BASH_SOURCE[0]}")/conventional-commit.sh"

commits="$(gh api --paginate "repos/${REPO:?}/pulls/${PR_NUMBER:?}/commits?per_page=100" \
  --jq '.[] | select((.parents | length) < 2) | .sha[0:9] + " " + (.commit.message | split("\n")[0])')"

failed=0
while IFS= read -r commit; do
  [ -n "$commit" ] || continue
  subject="${commit#* }"
  if [[ ! "$subject" =~ $CONVENTIONAL_RE ]]; then
    # %-encoding keeps the subject from starting a workflow command of its own.
    printf '::error::Commit %s does not follow Conventional Commits: %s\n' "${commit%% *}" "${subject//%/%25}"
    failed=1
  fi
done <<<"$commits"
exit "$failed"
