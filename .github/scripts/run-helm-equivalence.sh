#!/usr/bin/env bash
# Runs the Helm merge-equivalence tier: the only executable check that Golem's
# ordered `-f` layering produces the values Helm actually computes.
#
# WHY THIS SCRIPT EXISTS
#
# The tier needs two things that no single environment provides:
#
#   * a real helm — absent from the hardened Go image the unit suite runs in;
#   * a Go toolchain — absent from the CI runner, which does have helm.
#
# So the tests skipped everywhere by default, including CI, and a skip reports
# as a non-failure. The documentation in cli-reference/deploy.md rests on these
# tests as a tripwire against a future Helm behaviour change; a tripwire that
# never fires is not armed.
#
# The fix is this repo's own established precedent: bind-mount the missing
# binary into the container that has the rest. See the `task` mount in
# .github/workflows/integration_tests.yml, added for the identical defect shape
# — real-`task` eject cases that "would skip instead of exercising" go-task.
#
# Using one path for both local and CI runs is deliberate. Two paths would let
# the environments diverge, which is how a check ends up passing in the place
# that does not matter and skipping in the place that does.
#
# Usage: run-helm-equivalence.sh [advisory]
#
#   (no argument) — required mode. Missing helm or docker is a failure.
#   advisory      — used by `task dev`: missing helm or docker prints a loud
#                   NOT VERIFIED banner and exits 0. `task dev` must not be
#                   able to report success while *silently* skipping this tier,
#                   but it must also not break contributors who lack helm, so
#                   the skip is made noisy rather than fatal.
set -euo pipefail

MODE="${1:-required}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
if [ -z "${GO_BUILD_IMAGE:-}" ]; then
	GO_BUILD_IMAGE="$("$REPO_ROOT/.github/scripts/go-build-image.sh")"
fi
# "1" demands a real helm; "pinned" additionally demands the version aqua.yaml
# pins. CI sets "pinned" so a green build is a statement about the helm that
# ships, not about whichever helm happened to be on PATH.
REQUIREMENT="${GOLEM_REQUIRE_HELM_EQUIVALENCE:-1}"

# The toolchain manifest that owns the helm pin. Only projects/golem is mounted
# at /app, so the test cannot reach ../golem-tools on its own: the manifest is
# mounted read-only alongside and named through GOLEM_TOOLCHAIN_MANIFEST.
MANIFEST="${REPO_ROOT}/projects/golem-tools/manifest/aqua.yaml"
MANIFEST_IN_CONTAINER="/toolchain/aqua.yaml"
[ -r "${MANIFEST}" ] || {
	echo "error: cannot read the toolchain manifest ${MANIFEST}." >&2
	exit 1
}

# fail_or_warn ends the run: fatally in required mode, with a loud banner
# otherwise. Advisory mode still exits 0, because the reason for the skip is an
# absent tool on the developer's machine and not a defect in their change. The
# banner is the point: `task dev` must not be able to report success while
# *silently* skipping this tier.
fail_or_warn() {
	if [ "${MODE}" != "advisory" ]; then
		echo "error: ${1}" >&2
		echo "The Helm merge-equivalence tier cannot run, and this mode requires it." >&2
		exit 1
	fi
	echo ""
	echo "  ======================================================================"
	echo "   HELM MERGE EQUIVALENCE: NOT VERIFIED"
	echo ""
	echo "   ${1}"
	echo ""
	echo "   This is the only executable check that Helm merges Golem's layered"
	echo "   -f arguments the way cli-reference/deploy.md says it does. Nothing"
	echo "   else in this build verified it."
	echo "  ======================================================================"
	echo ""
	exit 0
}

# is_standalone reports whether a helm binary runs with nothing else on PATH.
#
# This is a behavioural probe, not a heuristic, and it tests exactly the
# property the bind-mount needs: the container has no aqua, so a binary that
# cannot run without aqua cannot run there either. Probing is necessary because
# the wrong candidate fails at container runtime with "aqua isn't found", which
# reads as a broken image rather than a wrong path.
is_standalone() {
	env -i "${1}" version --short >/dev/null 2>&1
}

# resolve_helm prints the path to a REAL, standalone helm binary.
#
# `command -v helm` is not good enough. Under aqua — which is how this repo's
# runners and most developer machines get helm — that resolves to a launcher
# shim that re-execs aqua. `aqua which` prints the real binary, but only when an
# aqua config is in scope, and this repo deliberately has no root aqua.yaml (see
# the "Install aqua" step in .github/workflows/build_golem.yml). So try both
# and let the probe decide, rather than assuming either one is right here.
#
# GOLEM_HELM_BIN is checked first: provision-helm.sh sets it to the binary it
# installed from the toolchain manifest, which is more specific than anything
# PATH resolution can tell us and avoids putting aqua's shim directory on PATH.
resolve_helm() {
	local candidate
	for candidate in \
		"${GOLEM_HELM_BIN:-}" \
		"$(aqua which helm 2>/dev/null || true)" \
		"$(command -v helm 2>/dev/null || true)"; do
		if [ -n "${candidate}" ] && [ -x "${candidate}" ] && is_standalone "${candidate}"; then
			echo "${candidate}"
			return 0
		fi
	done
	return 1
}

command -v docker >/dev/null 2>&1 ||
	fail_or_warn "docker is unavailable, so the Go build image cannot be started."

HELM_BIN="$(resolve_helm)" || HELM_BIN=""
[ -n "${HELM_BIN}" ] ||
	fail_or_warn "helm is not installed. Install the version pinned in projects/golem-tools/manifest/aqua.yaml (e.g. 'gol plugin install tools && gol tools install helm')."

echo "==> helm merge equivalence: ${HELM_BIN} ($("${HELM_BIN}" version --short 2>/dev/null || echo "version unknown"))"
echo "==> requirement: GOLEM_REQUIRE_HELM_EQUIVALENCE=${REQUIREMENT}"

# Mount helm onto an existing PATH directory and prepend it, additively: the
# image's own PATH entries still resolve the Go toolchain.
docker run --rm \
	--user "$(id -u):$(id -g)" \
	-e HOME=/tmp \
	-e "GOLEM_REQUIRE_HELM_EQUIVALENCE=${REQUIREMENT}" \
	-e "GOLEM_TOOLCHAIN_MANIFEST=${MANIFEST_IN_CONTAINER}" \
	--mount "type=bind,src=${REPO_ROOT}/projects/golem,dst=/app" \
	--mount "type=bind,src=${MANIFEST},dst=${MANIFEST_IN_CONTAINER},readonly" \
	--mount "type=bind,src=${HELM_BIN},dst=/usr/local/bin/helm,readonly" \
	--entrypoint /bin/sh \
	"${GO_BUILD_IMAGE}" \
	-c 'export PATH="/usr/local/bin:$PATH"; cd /app && go test -count=1 -v -run "TestMerge_" ./internal/chartprofile/'
