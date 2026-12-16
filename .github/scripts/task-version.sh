#!/usr/bin/env bash
#
# task-version — print the go-task version Golem pins, read from its ONE source
# of truth: the `go-task/task@vX.Y.Z` package entry in
# projects/golem-tools/manifest/aqua.yaml (the toolchain manifest; core's
# preflight only declares the supported RANGE, in internal/preflight/toolreq,
# and a guard keeps this pin inside it).
#
# WHY THIS EXISTS
#
# `task` had TWO pinning authorities that disagreed, with nothing holding them
# together. The toolchain manifest pins go-task/task and tags it
# required; several workflows independently installed it with
# `arduino/setup-task` at `version: 3.x`. This is not an unpinned input — it is
# a pinned input pinned twice, differently. The manifest is the source of truth
# and `setup-task@3.x` never consulted it.
#
# How fast the floating side moves is the point, and it is measured, not
# predicted: `3.x` was believed to resolve to 3.52.0, and a build_golem CI log
# then reported "Successfully setup Task version v3.53.1" within hours. The
# believed-current value was already stale. Chasing the float by bumping the
# manifest pin would have been red on arrival; deriving the value cannot be,
# because there is then only one authority left to disagree with.
#
# The contrast that proves it: in the SAME CI job on the SAME runner, mintaka
# was provisioned from the toolchain manifest and verified clean, while `task`
# came from the floating third-party action and drifted. One consulted the
# source of truth; one did not.
#
# So the workflows now derive the version from here rather than restating it —
# the same move .github/scripts/aqua-version.sh made for aqua, and for the same
# reason its sibling check-aqua-version-drift.sh records: those sites were once
# guarded only by a comment saying "keep all three in step", and they drifted
# anyway. A comment is a request; this is the mechanism.
#
# Consumers (no version literal appears in any of them):
#
#   .github/workflows/build_golem.yml
#   .github/workflows/build_docker.yml
#   .github/workflows/build_plugin.yaml
#   .github/workflows/integration_tests.yml
#
# NOT consumers, deliberately: the org-wide reusable surfaces. Those are
# consumed by OTHER repositories, where `actions/checkout` checks out the
# CALLER's repo — this manifest is not present there, so they cannot derive from
# it and keep their own pin. Those surfaces used to live here as
# .github/workflows/golem-*.yaml and .github/actions/security/*; they now live
# in duplicateguid/orion-workflows and duplicateguid/orion-actions respectively, which
# does not change the reasoning: still not consumers, and still for the same
# reason.
#
# Nor is containers/golem-runner/Dockerfile: it bakes this very manifest to
# /opt/aqua/config/aqua.yaml and points AQUA_GLOBAL_CONFIG at it, so that
# image is already correct by construction. The drift is confined to jobs on
# ubuntu-latest, where setup-task wins.
#
# Prints the version WITHOUT its leading "v" (e.g. 3.40.0) on stdout, which is
# the form `arduino/setup-task`'s `version:` input takes.
#
# Exits non-zero if the pin cannot be read or does not match the expected shape.
# Failing closed is the whole point: a script that silently emitted an empty
# version would hand `setup-task` an empty `version:` and let it float again —
# recreating the exact defect this exists to prevent, only more quietly.
#
# CALLERS MUST ASSIGN, NOT INTERPOLATE. Use:
#
#     version="$(.github/scripts/task-version.sh)"
#     echo "version=$version" >> "$GITHUB_OUTPUT"
#
# and NOT `echo "version=$(.github/scripts/task-version.sh)"`. In the latter,
# `echo` succeeds regardless of what the substitution did, so `set -e` never
# fires: the step goes GREEN, writes an empty `version=`, and setup-task floats
# — exactly the failure this script exists to prevent, reintroduced one layer
# up. This was observed, not theorised. An assignment propagates the failure.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
MANIFEST="$REPO_ROOT/projects/golem-tools/manifest/aqua.yaml"

if [ ! -f "$MANIFEST" ]; then
  echo "ERROR: cannot find $MANIFEST" >&2
  exit 1
fi

# Match the package entry `  - name: go-task/task@v3.40.0` and capture the
# version without its leading "v". Anchored on the `- name:` key so a mention of
# go-task in a comment cannot satisfy it.
version="$(sed -n 's|^[[:space:]]*-[[:space:]]*name:[[:space:]]*go-task/task@v\([^[:space:]#]*\).*|\1|p' "$MANIFEST")"

if [ -z "$version" ]; then
  echo "ERROR: could not read the go-task/task pin from $MANIFEST." >&2
  echo "       Expected a package entry of the form: - name: go-task/task@vX.Y.Z" >&2
  echo "       If the pin was renamed, removed or reformatted, update this script" >&2
  echo "       and its consumers together — see the header for the list." >&2
  exit 1
fi

if [ "$(printf '%s' "$version" | grep -c '')" -ne 1 ]; then
  echo "ERROR: found multiple go-task/task pins in $MANIFEST" >&2
  echo "       The manifest must pin exactly one version. Found:" >&2
  printf '%s\n' "$version" | sed 's/^/         /' >&2
  exit 1
fi

# Guard the SHAPE too, not just non-emptiness: `setup-task` accepts semver
# RANGES, so a malformed capture like "3" or "3.x" would be silently accepted by
# it and float — the very failure being fixed here. Require an exact X.Y.Z,
# optionally with a prerelease/build suffix.
if ! printf '%s' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$'; then
  echo "ERROR: the go-task/task pin in $MANIFEST is not an exact version." >&2
  echo "       Read: '$version' — expected X.Y.Z (e.g. 3.40.0)." >&2
  echo "       Versions in this manifest are pinned EXACTLY; a range would let" >&2
  echo "       arduino/setup-task float, which is what this script prevents." >&2
  exit 1
fi

printf '%s\n' "$version"
