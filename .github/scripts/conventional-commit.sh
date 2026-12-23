# shellcheck shell=bash
# conventional-commit.sh — sourced by the checks of PR titles and commit messages.

readonly CONVENTIONAL_RE='^(feat|fix|docs|style|refactor|perf|test|chore|build|ci|revert|wip)(\(.+\))?!?: .+'
