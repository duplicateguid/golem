#!/usr/bin/env bash
#
# aqua-version — print the aqua version Golem pins, read from its ONE source of
# truth: projects/golem-tools/manifest/aqua-version.txt.
#
# Core no longer bootstraps aqua; the pin lives next to the toolchain
# manifest it installs, which the `tools` plugin and the golem-runner image
# consume. Every site that installs aqua must agree, because an unpinned
# aqua-installer resolves "latest" through an unauthenticated GitHub API call
# that 403s on CI runners sharing an egress IP. Rather than restate the version
# in each place and hope review keeps them in step, the consumers read it from
# here:
#
#   .github/workflows/*.yml                                     (feed aqua-installer)
#   containers/golem-runner/tests/verify-manifest-current.sh (gates the image)
#   .github/scripts/check-aqua-version-drift.sh                 (gates the Dockerfile)
#
# The Dockerfile's ARG AQUA_VERSION must be a literal (docker build has no way
# to run this), which is exactly why check-aqua-version-drift.sh and
# verify-manifest-current.sh exist: they compare the Dockerfile and the image's
# baked aqua against this value and fail on mismatch.
#
# Prints the version with its leading "v" (e.g. v2.60.1) on stdout. Exits
# non-zero unless the file holds exactly one `vX.Y.Z` line, so a malformed or
# reshaped pin fails CI loudly instead of silently reintroducing the drift this
# script exists to prevent.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SOURCE="$REPO_ROOT/projects/golem-tools/manifest/aqua-version.txt"

if [ ! -f "$SOURCE" ]; then
  echo "ERROR: cannot find $SOURCE" >&2
  exit 1
fi

# Exactly one line, exactly vX.Y.Z — no blank lines, comments or ranges.
if [ "$(grep -c '' "$SOURCE")" -ne 1 ]; then
  echo "ERROR: $SOURCE must contain exactly one line (the aqua pin, e.g. v2.60.1)." >&2
  exit 1
fi

IFS= read -r version <"$SOURCE" || true

if ! printf '%s' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$'; then
  echo "ERROR: could not read the aqua pin from $SOURCE." >&2
  echo "       Read: '$version' — expected a single line of the form vX.Y.Z." >&2
  exit 1
fi

printf '%s\n' "$version"
