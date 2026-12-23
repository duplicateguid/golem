#!/usr/bin/env bash
#
# check-pr-title.sh — require PR_TITLE to be a Conventional Commits title.
set -euo pipefail

. "$(dirname "${BASH_SOURCE[0]}")/conventional-commit.sh"

if [[ ! "${PR_TITLE:-}" =~ $CONVENTIONAL_RE ]]; then
  echo "::error::PR title check failed: PR title does not follow Conventional Commits specification."
  exit 1
fi
