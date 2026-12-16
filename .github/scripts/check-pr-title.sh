#!/usr/bin/env bash
#
# check-pr-title.sh — require PR_TITLE to be a Conventional Commits title.
set -euo pipefail

readonly TITLE_RE='^(feat|fix|docs|style|refactor|perf|test|chore|build|ci|revert|wip)(\(.+\))?!?: .+'

if [[ ! "${PR_TITLE:-}" =~ $TITLE_RE ]]; then
  echo "::error::PR title check failed: PR title does not follow Conventional Commits specification."
  exit 1
fi
