#!/usr/bin/env bash
#
# golem-helm-build smoke test: runs the image the way `gol build charts` and
# `gol validate charts` do (host UID, the repository mounted at /app/repo) on a
# copy of the chart fixture, and checks that a chart with an ERROR finding
# fails. The tests in tests/charts/smoke.sh run while the image is built, as
# root; they cover the tasks themselves.
#
# Usage: images/golem-helm-build/tests/smoke.sh [IMAGE]
#   IMAGE defaults to localhost/golem-helm-build:<MAJOR>-latest,
#   MAJOR read from version.yaml. Needs docker (or podman as docker) and network
#   access for the Kubernetes schemas kubeconform reads.
set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
readonly SCRIPT_DIR
readonly FIXTURE="${SCRIPT_DIR}/charts/fixture-repo"
readonly BAD_CHARTS="${SCRIPT_DIR}/charts/known-bad/source-error/helm-charts"
readonly MOUNT="/app/repo"
readonly HOST_USER="4321:4321"
readonly VERSION="1.2.3"
readonly PACKAGE="artifacts/charts/smoke-parent-${VERSION}.tgz"

# shellcheck source-path=SCRIPTDIR source=../../_shared/tests/build-image-smoke-lib.sh
. "${SCRIPT_DIR}/../../_shared/tests/build-image-smoke-lib.sh"

# run_task <build|validate> runs the image as golem does, logging to
# WORK/build.log.
run_task() {
  run_image -u "${HOST_USER}" -e "SEMVER=${VERSION}" \
    --mount "type=bind,src=${WORK}/project,dst=${MOUNT}" "${IMAGE}" "$1" > "${WORK}/build.log" 2>&1
}

require_file() {
  [ -f "${WORK}/project/$2" ] || { cat "${WORK}/build.log"; fail "$1: no $2"; }
}

# Every tool the taskfile calls starts for a user the image does not know.
check_tools() {
  run_image -u "${HOST_USER}" --entrypoint bash "${IMAGE}" -ec '
    helm version
    kubectl version --client
    kubeconform -v
    task --version
    semgrep --version
    yq --version
    jq --version
    git --version' > "${WORK}/build.log" 2>&1 || { cat "${WORK}/build.log"; fail "tools: one does not run"; }
  pass "tools: helm, kubectl, kubeconform, task, semgrep, yq, jq and git run as UID ${NON_ROOT_UID}"
}

check_build_and_validate() {
  local label="chart repository" scan
  prepare_project "${FIXTURE}"
  own_mount "${HOST_USER}" "${MOUNT}"
  run_task build || { cat "${WORK}/build.log"; fail "${label}: build"; }
  require_file "${label}" "${PACKAGE}"
  check_owner "${label}" "${NON_ROOT_UID}" "${MOUNT}" "${PACKAGE}"
  run_task validate || { cat "${WORK}/build.log"; fail "${label}: validate"; }
  require_file "${label}" artifacts/charts/validation-results.json
  for scan in helm k8s general; do
    require_file "${label}" "artifacts/semgrep/semgrep-${scan}-results.json"
  done
  pass "${label}: build and validate"
}

check_failing_validate() {
  local label="chart with an ERROR finding"
  prepare_project "${FIXTURE}"
  cp -R -- "${BAD_CHARTS}/." "${WORK}/project/helm-charts/"
  own_mount "${HOST_USER}" "${MOUNT}"
  if run_task validate; then
    cat "${WORK}/build.log"
    fail "${label}: validate succeeded"
  fi
  grep -qF 'Chart Validation failed!' "${WORK}/build.log" ||
    { cat "${WORK}/build.log"; fail "${label}: unexpected error"; }
  pass "${label}: validate fails"
}

main() {
  smoke_init golem-helm-build "${1:-}"
  check_image_labels golem-helm-build
  check_tools
  check_build_and_validate
  check_failing_validate
  printf 'SMOKE TEST PASSED\n'
}

main "$@"
