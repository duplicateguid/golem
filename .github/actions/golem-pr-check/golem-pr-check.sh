#!/usr/bin/env bash
# golem-pr-check.sh: the shell behind the golem-pr-check composite action.
#
# Runs every check that is on, so that one run reports all that is wrong.
#
# Inputs (environment): PR_TITLE, PR_NUMBER, BASE_REF, REPO, GH_TOKEN, and
# CHECK_VERSION and CHECK_COMMITS, each `true` or anything else for off.
set -euo pipefail

if [ -z "${PR_NUMBER:-}" ]; then
  echo "::error::golem-pr-check needs a pull_request event."
  exit 1
fi

scripts="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../scripts" && pwd)"
failed=0

bash "$scripts/check-pr-title.sh" || failed=1

if [ "${CHECK_COMMITS:-}" = true ]; then
  bash "$scripts/check-pr-commits.sh" || failed=1
fi

if [ "${CHECK_VERSION:-}" = true ]; then
  base_file="$(mktemp)"
  if bash "$scripts/version-yaml-fetch-base.sh" "$base_file"; then
    bash "$scripts/version-yaml-enforce.sh" version.yaml "$base_file" || failed=1
  else
    failed=1
  fi
  rm -f "$base_file"
fi

exit "$failed"
