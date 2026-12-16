#!/usr/bin/env bash
#
# verify-manifest-current — "is the runner image out of date?" gate.
#
# The golem-runner image bakes the toolchain manifest in
# projects/golem-tools/manifest into /opt/aqua/config. If the
# canonical manifest in the repo changes (a new or bumped tool) but the image is
# not rebuilt, the image is STALE: its baked toolchain no longer matches the
# pins the repo declares. This script catches that by
# comparing the manifest baked into a candidate image against the canonical
# source of truth in the repo, and fails with a clear "out of date" message so
# CI can block publication until the image is rebuilt.
#
# Usage:
#   containers/golem-runner/tests/verify-manifest-current.sh <image-ref>
#
# Runs on the CI host (with the repo checked out), not inside the image.
set -euo pipefail

IMAGE="${1:-}"
if [ -z "$IMAGE" ]; then
  echo "usage: $0 <image-ref>" >&2
  exit 2
fi

# Canonical sources of truth in the repo.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../.." && pwd)"
CANON_DIR="$REPO_ROOT/projects/golem-tools/manifest"
CANON_AQUA="$CANON_DIR/aqua.yaml"
CANON_REGISTRY="$CANON_DIR/registry.yaml"
CANON_POLICY="$CANON_DIR/aqua-policy.yaml"
# Reads $CANON_DIR/aqua-version.txt, the one aqua pin.
AQUA_VERSION_SCRIPT="$REPO_ROOT/.github/scripts/aqua-version.sh"

# Where they are baked inside the image.
BAKED_DIR=/opt/aqua/config
BAKED_AQUA="$BAKED_DIR/aqua.yaml"
BAKED_REGISTRY="$BAKED_DIR/registry.yaml"
BAKED_POLICY="$BAKED_DIR/aqua-policy.yaml"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# extract copies a baked file out of the image to a temp path.
extract() {
  local in_image="$1" out="$2"
  if ! docker run --rm --entrypoint cat "$IMAGE" "$in_image" > "$out" 2>/dev/null; then
    echo "ERROR: could not read $in_image from image $IMAGE" >&2
    exit 1
  fi
}

compare() {
  local name="$1" canon="$2" in_image="$3"
  local baked="$tmp/$name"
  extract "$in_image" "$baked"
  if diff -u "$canon" "$baked" >"$tmp/$name.diff" 2>&1; then
    echo "  ✓ $name matches the canonical source of truth"
    return 0
  fi
  echo "  ✗ $name in image $IMAGE is OUT OF DATE:" >&2
  sed 's/^/      /' "$tmp/$name.diff" >&2
  return 1
}

# compare_aqua_version checks the aqua binary baked into the image against
# projects/golem-tools/manifest/aqua-version.txt — the one source of truth for
# aqua's version, read through aqua-version.sh. The Dockerfile's ARG
# AQUA_VERSION has to be a literal (docker build cannot read the file), so this
# is what stops the baked aqua from drifting away from the pin.
compare_aqua_version() {
  local canon baked_raw baked
  if ! canon="$("$AQUA_VERSION_SCRIPT")"; then
    echo "  ✗ could not read the canonical aqua version from the repo" >&2
    return 1
  fi
  if ! baked_raw="$(docker run --rm --entrypoint aqua "$IMAGE" --version 2>/dev/null)"; then
    echo "  ✗ could not run aqua inside image $IMAGE" >&2
    return 1
  fi

  # `aqua --version` prints "aqua version 2.60.1" — no leading v — so compare
  # on the bare number rather than the tag form.
  baked="$(printf '%s' "$baked_raw" | awk '{print $NF}')"
  if [ "$baked" = "${canon#v}" ]; then
    echo "  ✓ aqua version ($baked) matches the pin in aqua-version.txt"
    return 0
  fi
  echo "  ✗ aqua in image $IMAGE is OUT OF DATE:" >&2
  echo "      baked:     $baked" >&2
  echo "      canonical: ${canon#v} (projects/golem-tools/manifest/aqua-version.txt)" >&2
  return 1
}

echo "== verifying golem-runner image is current: $IMAGE =="
rc=0
compare "aqua.yaml" "$CANON_AQUA" "$BAKED_AQUA" || rc=1
compare "registry.yaml" "$CANON_REGISTRY" "$BAKED_REGISTRY" || rc=1
compare "aqua-policy.yaml" "$CANON_POLICY" "$BAKED_POLICY" || rc=1
compare_aqua_version || rc=1

echo
if [ "$rc" -eq 0 ]; then
  echo "IMAGE IS CURRENT"
else
  echo "RUNNER IMAGE IS OUT OF DATE: rebuild golem-runner from the current projects/golem-tools/manifest before publishing." >&2
fi
exit "$rc"
