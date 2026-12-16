#!/usr/bin/env bash
# Installs helm from the Golem toolchain manifest
# (projects/golem-tools/manifest/aqua.yaml), so CI provisions exactly the
# version the runner image bakes — a pin a guard keeps inside the range core's
# preflight accepts (internal/preflight/toolreq).
#
# WHY NOT A SETUP ACTION
#
# `helm` is a MANDATORY package in projects/golem-tools/manifest/aqua.yaml,
# pinned there at an exact version. Installing it with a
# third-party action and a version input would create a SECOND, disagreeing
# pinning authority — exactly what once happened with `task`, where three
# workflows pulled `arduino/setup-task@3.x` while the manifest pinned v3.40.0
# and nothing held the two together.
#
# Reading the pin out of the manifest means this workflow provably installs the
# same helm the image bakes rather than merely being expected to. It is
# the same move `provision-mintaka` makes, and the reason
# check-aqua-version-drift.sh exists: sites that were "kept in step" by a
# comment drifted anyway.
#
# WHY IT IS NEEDED AT ALL
#
# containers/golem-runner bakes this manifest and runs `aqua install --all
# --exclude-tags private`, so helm IS present there. The build jobs do not run on that
# image — they run on ubuntu-latest, where nothing consults the manifest.
# Same root cause as the `task` drift: a provisioning path that never reads the
# source of truth.
#
# The manifest declares its local registry by a path RELATIVE to itself
# (`path: registry.yaml`), so the manifest, registry and policy must sit in one
# directory before aqua can read them. containers/golem-runner/Dockerfile
# stages them identically, into /opt/aqua/config.
#
# Writes AQUA_GLOBAL_CONFIG/AQUA_POLICY_CONFIG/PATH to the GitHub step
# environment so later steps — notably run-helm-equivalence.sh, which resolves
# the real binary with `aqua which` — see the same configuration.
set -euo pipefail

# The `charts` tag selects exactly one package: helm. Installing by tag rather
# than by name keeps the selection in the manifest instead of restating it here.
TOOL_TAG="charts"
TOOL="helm"

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
MANIFEST_DIR="${REPO_ROOT}/projects/golem-tools/manifest"
STAGE="${AQUA_STAGE_DIR:-${RUNNER_TEMP:-/tmp}/golem-aqua-config}"

command -v aqua >/dev/null 2>&1 || {
	echo "error: aqua is not on PATH; the 'Install aqua' step must run first." >&2
	exit 1
}

mkdir -p "${STAGE}"
cp "${MANIFEST_DIR}/aqua.yaml" \
	"${MANIFEST_DIR}/registry.yaml" \
	"${MANIFEST_DIR}/aqua-policy.yaml" \
	"${STAGE}/"

export AQUA_ROOT_DIR="${AQUA_ROOT_DIR:-${RUNNER_TEMP:-/tmp}/golem-aqua-root}"
export AQUA_GLOBAL_CONFIG="${STAGE}/aqua.yaml"
export AQUA_POLICY_CONFIG="${STAGE}/aqua-policy.yaml"

echo "==> installing '${TOOL_TAG}'-tagged packages from ${MANIFEST_DIR}/aqua.yaml"
aqua install --all --tags "${TOOL_TAG}"

# Resolve through aqua rather than PATH: ${AQUA_ROOT_DIR}/bin holds launcher
# shims that re-exec aqua, and callers need the real binary.
BIN="$(aqua which "${TOOL}")"
VERSION="$("${BIN}" version --short)"
echo "==> ${TOOL} ${VERSION} at ${BIN}"

# Fail closed on a pin the install did not honour. Without this the step could
# report success having provisioned something other than the manifest's pin,
# which is the drift this script exists to prevent.
#
# NOT redundant with core's preflight version check, and the two cannot
# double-report: that gate inspects tools found on PATH against a RANGE, whereas
# this script deliberately keeps the helm it provisions OFF PATH (see the export
# below). Different binaries, different questions — preflight asks "is the
# environment's helm one this CLI supports", this asks "did aqua honour the
# manifest's exact pin".
#
# Compare EXACTLY, after stripping helm's build metadata ("+gcfd0749"). A prefix
# match would accept v3.16.30 against a v3.16.3 pin — the same substring
# collision that miscounts call sites, and that
# CheckTaskExists guards against with an exact name comparison.
PINNED="$(grep -oE "name: ${TOOL}/${TOOL}@[^[:space:]]+" "${STAGE}/aqua.yaml" | head -1 | sed 's/.*@//')"
if [ -z "${PINNED}" ]; then
	echo "error: no ${TOOL}/${TOOL} pin found in ${MANIFEST_DIR}/aqua.yaml." >&2
	exit 1
fi
if [ "${VERSION%%+*}" != "${PINNED}" ]; then
	echo "error: manifest pins ${TOOL} ${PINNED} but the install produced ${VERSION}." >&2
	exit 1
fi

# Export the resolved binary, NOT a PATH entry. ${AQUA_ROOT_DIR}/bin holds
# launcher shims for every package in the manifest, including ones this install
# never downloaded, so putting it on PATH would shadow tools later steps rely on
# — the "Verify syft version" step below already guards against exactly that
# shadowing. Naming the binary keeps this step's effect to the one tool it
# provisioned.
if [ -n "${GITHUB_ENV:-}" ]; then
	echo "GOLEM_HELM_BIN=${BIN}" >>"${GITHUB_ENV}"
fi
