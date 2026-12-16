#!/usr/bin/env bash
#
# check-aqua-version-drift — fail when the aqua version restated in a file that
# cannot read the pin file has drifted from
# projects/golem-tools/manifest/aqua-version.txt, which owns it.
#
# WHY THIS EXISTS
#
# Three places install aqua. Before this check they carried the version
# independently, guarded only by a comment saying "keep all three in step" —
# and they drifted anyway: the runtime bootstrap effectively installed 2.48.1
# while the workflow and the runner image pinned v2.60.1. That drift reached a
# release candidate and broke seven CI jobs, because an unpinned bootstrap
# resolves "latest" through an unauthenticated GitHub API call that 403s once
# CI runners sharing an egress IP exhaust the 60 req/hr anonymous quota.
#
# A comment is a request. This is the mechanism.
#
# The workflows derive the version rather than restating it; only the
# Dockerfile cannot (core stopped bootstrapping aqua, so the Go
# constant that used to own the pin is gone):
#
#   projects/golem-tools/manifest/aqua-version.txt  — SOURCE OF TRUTH
#   .github/workflows/*.yml             read it via aqua-version.sh (no literal)
#   containers/golem-runner/Dockerfile  ARG AQUA_VERSION — a literal, because
#                                       `docker build` cannot run a script to
#                                       resolve it. THIS is what drifts, so this
#                                       is what this check guards.
#
# It catches drift in BOTH directions: bumping the Dockerfile without the
# pin file, and bumping the pin file without the Dockerfile.
#
# This is a static, checkout-only check — no Docker, no network — so it runs on
# every PR from the build_golem workflow. Its counterpart
# containers/golem-runner/tests/verify-manifest-current.sh checks the
# complementary thing (the aqua actually BAKED into a candidate image) and needs
# a built image, so it runs at image-publish time instead.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
DOCKERFILE="$REPO_ROOT/containers/golem-runner/Dockerfile"

canonical="$("$SCRIPT_DIR/aqua-version.sh")"

if [ ! -f "$DOCKERFILE" ]; then
  echo "ERROR: cannot find $DOCKERFILE" >&2
  exit 1
fi

# Match `ARG AQUA_VERSION=v2.60.1` but NOT `ARG AQUA_INSTALLER_VERSION=...`,
# which is a different pin governed separately.
baked="$(sed -n 's/^ARG[[:space:]]\+AQUA_VERSION=\(v[^[:space:]#]*\).*/\1/p' "$DOCKERFILE")"

if [ -z "$baked" ]; then
  echo "ERROR: could not read ARG AQUA_VERSION from $DOCKERFILE." >&2
  echo "       Expected a line of the form: ARG AQUA_VERSION=vX.Y.Z" >&2
  exit 1
fi

if [ "$(printf '%s' "$baked" | grep -c '')" -ne 1 ]; then
  echo "ERROR: found multiple ARG AQUA_VERSION declarations in $DOCKERFILE" >&2
  exit 1
fi

echo "== checking aqua version agreement =="
echo "  aqua-version.txt (source of truth): $canonical"
echo "  golem-runner Dockerfile ARG:     $baked"

if [ "$baked" != "$canonical" ]; then
  cat >&2 <<EOF

AQUA VERSION DRIFT DETECTED

  containers/golem-runner/Dockerfile pins         $baked
  projects/golem-tools/manifest/aqua-version.txt is $canonical

  These MUST agree: the runner image must bake the same aqua the workflows and
  the tools plugin install from the same manifest, and a mismatch means the
  image ships one aqua while everything else installs another.

  Fix by changing BOTH:
    - projects/golem-tools/manifest/aqua-version.txt
    - containers/golem-runner/Dockerfile           (ARG AQUA_VERSION)

  and rebuild golem-runner so the published image matches.
EOF
  exit 1
fi

echo "  ✓ in agreement"
