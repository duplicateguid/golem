#!/usr/bin/env bash
#
# ghcr-login.sh — log docker in to ghcr.io with the run's token, so a job can
# pull this repository's private build images.
#
# Usage: GHCR_TOKEN=<token> ghcr-login.sh
#
# GHCR_TOKEN is the token to log in with, normally `github.token`; the job must
# hold `packages: read` for it to read a package. GHCR_USER is the user name,
# defaulting to GITHUB_ACTOR (ghcr.io checks the token, not the name).
#
# The login is best effort and this script always succeeds: a job that cannot
# log in (no token, a fork's or Dependabot's restricted token, a registry
# outage) falls back to ensure-build-image.sh, which builds an image it cannot
# pull. A failure is reported as a warning. The token goes to docker on stdin
# and is never printed.
set -uo pipefail

readonly REGISTRY="ghcr.io"

warn() {
  echo "::warning title=ghcr.io login skipped::$*; images that cannot be pulled are built from source" >&2
}

token="${GHCR_TOKEN:-}"
user="${GHCR_USER:-${GITHUB_ACTOR:-}}"

if [ -z "$token" ]; then
  warn "no token to log in with"
  exit 0
fi
if [ -z "$user" ]; then
  user="github-actions"
fi

if printf '%s' "$token" | docker login "$REGISTRY" --username "$user" --password-stdin >&2; then
  echo "logged in to $REGISTRY as $user" >&2
  exit 0
fi
warn "docker login to $REGISTRY failed"
exit 0
