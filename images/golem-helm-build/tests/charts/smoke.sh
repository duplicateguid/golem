#!/bin/bash
# smoke.sh: Offline smoke test for the chart build/validate tasks, run while the image is built.
#
# It copies tests/charts/fixture-repo into the bind-mount location (repo/) and checks that:
#   1. `build` works on a clean checkout, without `validate` (preflight) having run first
#   2. `validate` can run repeatedly
#   3. `build` still works after `validate`, and replaces an outdated dependency archive
#   4. `build` fails when a dependency cannot be downloaded
#   5. `validate_chart`, which `validate` runs for every chart, fails on a subchart that the parent does not
#      declare, on a lint error in a parent and on one in a subchart
#   6. `validate` passes on a repo whose charts are all library charts (nothing is templated)
#   7. `validate` fails on each ERROR finding of the repos in tests/charts/known-bad (chart sources, rendered
#      output in a git repo that ignores artifacts/, and the general repository rules), reporting only ERROR
#      findings, with repo-relative paths
#   8. `validate` and `build` use HELM_CHARTS_DIR when the repo keeps its charts elsewhere
# None of 1 to 3 may change a committed file.
# Every passing `validate` of 2, 6 and 8 must also leave a JSON and a SARIF report per semgrep scan.
# INFO and WARNING findings do not fail it. The fixture has INFO findings on its chart sources (no golem-common
# dependency) and, from smoke-parent's Deployment, a WARNING there (literal image) and one on the rendered output
# (no securityContext), which 2 asserts is printed.
# Only file:// dependencies are used, so no network access is needed.

set -euo pipefail

APP_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
FIXTURE="$APP_DIR/tests/charts/fixture-repo"
KNOWN_BAD="$APP_DIR/tests/charts/known-bad"
REPO="$APP_DIR/repo"
PARENT="$REPO/helm-charts/smoke-parent"
EMBEDDED="$PARENT/charts/smoke-embedded"
PACKAGE="$REPO/artifacts/charts/smoke-parent-1.2.3.tgz"
REPORTS="$REPO/artifacts/semgrep"
export SEMVER=1.2.3
# The k8s WARNING that the fixture raises
FIXTURE_WARNING=semgrep-rules.k8s.privilege-escalation-not-disabled

cd "$APP_DIR"

TMP_ROOT="$(mktemp -d)"

cleanup() {
  find "$REPO" -mindepth 1 -delete
  rm -rf "$TMP_ROOT"
}
trap cleanup EXIT

fail() { echo "SMOKE TEST FAILED: $1" >&2; exit 1; }

assert_package() {
  [ -f "$PACKAGE" ] || fail "$PACKAGE was not produced"
  local listing
  listing="$(tar -tzf "$PACKAGE")"
  for entry in \
    smoke-parent/charts/smoke-lib/Chart.yaml \
    smoke-parent/charts/smoke-embedded/charts/smoke-lib/Chart.yaml \
    smoke-parent/values.schema.json \
    smoke-parent/charts/smoke-embedded/values.schema.json; do
    grep -qx "$entry" <<<"$listing" || fail "package is missing $entry"
  done
  tar -xzOf "$PACKAGE" smoke-parent/Chart.yaml | grep -qx "version: $SEMVER" \
    || fail "the package does not have version $SEMVER"
}

reset_repo() {
  find "$REPO" -mindepth 1 -delete
  cp -r "$FIXTURE/." "$REPO/"
}

assert_sources_unchanged() {
  local file
  while IFS= read -r file; do
    cmp "$FIXTURE/$file" "$REPO/$file" || fail "$file was changed"
  done < <(cd "$FIXTURE" && find . -type f)
}

# expect_failure <description> <text in the output> <command...>
expect_failure() {
  local desc="$1" text="$2" log="$TMP_ROOT/failure.log"
  shift 2
  echo "-- $desc"
  if "$@" >"$log" 2>&1; then
    cat "$log"
    fail "$desc: '$*' should have failed"
  fi
  cat "$log"
  grep -qF -- "$text" "$log" || fail "$desc: '$*' did not report '$text'"
}

# Each semgrep scan writes its JSON results and its SARIF log to the files named for them.
assert_reports() {
  local scan
  for scan in helm k8s general; do
    jq -e '.results' "$REPORTS/semgrep-$scan-results.json" >/dev/null || fail "no JSON report of the $scan scan"
    jq -e '.runs' "$REPORTS/semgrep-$scan.sarif" >/dev/null || fail "no SARIF report of the $scan scan"
  done
}

echo "== reset: copy the fixture into the workspace"
reset_repo

echo "== 1. build without validate"
task build
assert_package
assert_sources_unchanged

echo "== 2. validate twice"
validate_log="$TMP_ROOT/validate.log"
task validate >"$validate_log" 2>&1 || { cat "$validate_log"; fail "validate should pass with only INFO and WARNING findings"; }
cat "$validate_log"
grep -qF "$FIXTURE_WARNING" "$validate_log" || fail "the fixture no longer raises $FIXTURE_WARNING"
assert_reports
task validate
assert_sources_unchanged

echo "== 3. build after validate, with an outdated dependency archive"
sed 's/^version: .*/version: 0.0.9/' "$FIXTURE/libs/smoke-lib/Chart.yaml" >"$REPO/libs/smoke-lib/Chart.yaml"
helm package "$REPO/libs/smoke-lib" --destination "$PARENT/charts"
cp "$FIXTURE/libs/smoke-lib/Chart.yaml" "$REPO/libs/smoke-lib/Chart.yaml"
task build
assert_package
assert_sources_unchanged
[ ! -e "$PARENT/charts/smoke-lib-0.0.9.tgz" ] || fail "the outdated dependency archive was not removed"

echo "== 4. a dependency that cannot be downloaded"
for chart in "$PARENT" "$EMBEDDED"; do
  reset_repo
  sed -i 's|libs/smoke-lib|libs/missing-lib|' "$chart/Chart.yaml"
  expect_failure "a missing dependency in $(basename "$chart")" missing-lib task build
done

echo "== 5. every chart is linted"
reset_repo
yq -i 'del(.dependencies[] | select(.name == "smoke-embedded"))' "$PARENT/Chart.yaml"
task prepare
expect_failure "a subchart that the parent does not declare" "chart(s) failed" \
  task validate_chart CHART_NAME=smoke-parent
for chart in "$PARENT" "$EMBEDDED"; do
  reset_repo
  # helm template accepts this icon, so only the lint can fail
  yq -i '.icon = "not-a-url"' "$chart/Chart.yaml"
  task prepare
  helm template "$PARENT" >/dev/null
  expect_failure "a lint error in $(basename "$chart")" "invalid icon URL" \
    task validate_chart CHART_NAME=smoke-parent
done

echo "== 6. validate a repo whose charts are all libraries"
find "$REPO" -mindepth 1 -delete
mkdir -p "$REPO/helm-charts"
cp -r "$FIXTURE/libs/smoke-lib" "$REPO/helm-charts/"
task validate
assert_reports

echo "== 7. a known-bad chart fails validate"
# check_known_bad <directory in known-bad> <scan> <rule> <reported path>
check_known_bad() {
  local name="$1" scan="$2" rule="semgrep-rules.$2.$3" path="$4" log="$TMP_ROOT/$1.log" found
  echo "-- $name"
  reset_repo
  cp -r "$KNOWN_BAD/$name/." "$REPO/"
  # As in a real checkout: the rendered output lives under a git-ignored directory
  git -C "$REPO" init --quiet
  echo "artifacts/" >"$REPO/.gitignore"

  if task validate >"$log" 2>&1; then
    cat "$log"
    fail "$name: validate should have failed"
  fi
  cat "$log"
  grep -q '^Chart Validation failed!' "$log" || fail "$name: the failure was not reported"
  found="$(jq -r '.results[] | "\(.check_id) \(.extra.severity) \(.path)"' "$REPORTS/semgrep-$scan-results.json")"
  [ "$found" = "$rule ERROR $path" ] || fail "$name: expected only '$rule ERROR $path', got: $found"
  found="$(jq -r '.runs[].results[].ruleId' "$REPORTS/semgrep-$scan.sarif")"
  [ "$found" = "$rule" ] || fail "$name: expected only '$rule' in the SARIF report, got: $found"
}

check_known_bad source-error helm hardcoded-namespace helm-charts/bad-source/templates/configmap.yaml
check_known_bad rendered-error k8s deployment-revision-history-limit helm-charts/bad-rendered/templates/deployment.yaml
check_known_bad general-error general gemfile-containertools-version Gemfile

echo "== 8. charts in another directory"
reset_repo
mkdir -p "$REPO/deploy"
mv "$REPO/helm-charts" "$REPO/deploy/charts"
# The fixture's file:// dependencies are relative to the chart, which is now one level deeper
mv "$REPO/libs" "$REPO/deploy/libs"
HELM_CHARTS_DIR=deploy/charts task validate
assert_reports
HELM_CHARTS_DIR=deploy/charts task build
assert_package
[ ! -e "$REPO/helm-charts" ] || fail "helm-charts/ was created although the charts are in deploy/charts"

echo "Smoke test passed"
