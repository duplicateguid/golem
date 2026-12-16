#!/bin/bash
# smoke.sh: Offline smoke test for the chart build/validate tasks, run while the image is built.
#
# It copies tests/charts/fixture-repo into the bind-mount location (repo/) and checks that:
#   1. `build` works on a clean checkout, without `validate` (preflight) having run first
#   2. `validate` can run repeatedly, and recovers from a leftover helm tmpcharts directory
#   3. `build` still works after `validate`
#   4. subchart Chart.yaml versions are restored, even when packaging fails
#   5. a failing `helm dependency update` restores every set-aside dependency archive byte-for-byte and
#      leaves no tmpcharts* or backup residue (table of scenarios in a temporary directory)
#   6. `validate` passes on a repo whose charts are all library charts (nothing is templated)
# Only file:// dependencies are used, so no network access is needed.

set -euo pipefail

APP_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
FIXTURE="$APP_DIR/tests/charts/fixture-repo"
REPO="$APP_DIR/repo"
PARENT="$REPO/charts/smoke-parent"
EMBEDDED="$PARENT/charts/smoke-embedded"
PACKAGE="$REPO/artifacts/charts/smoke-parent-1.2.3.tgz"
export SEMVER=1.2.3

cd "$APP_DIR"

DEPS_TMP=""

cleanup() {
  find "$REPO" -mindepth 1 -delete
  [ -z "$DEPS_TMP" ] || rm -rf "$DEPS_TMP"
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
  tar -xzOf "$PACKAGE" smoke-parent/charts/smoke-embedded/Chart.yaml | grep -qx "version: $SEMVER" \
    || fail "embedded subchart was not stamped with $SEMVER in the package"
}

assert_versions_restored() {
  cmp -s "$FIXTURE/charts/smoke-parent/charts/smoke-embedded/Chart.yaml" "$EMBEDDED/Chart.yaml" \
    || fail "embedded subchart Chart.yaml was not restored"
  cmp -s "$FIXTURE/charts/smoke-parent/Chart.yaml" "$PARENT/Chart.yaml" \
    || fail "parent Chart.yaml was modified"
}

echo "== reset: copy the fixture into the workspace"
cp -r "$FIXTURE/." "$REPO/"

echo "== 1. build without validate"
task build
assert_package
assert_versions_restored

echo "== 2. validate twice, then validate again with a leftover tmpcharts directory"
task validate
task validate
mkdir -p "$PARENT/charts/tmpcharts-1234" "$EMBEDDED/charts/tmpcharts-1234"
cp "$PARENT/charts/smoke-lib-0.1.0.tgz" "$PARENT/charts/tmpcharts-1234/"
cp "$PARENT/charts/smoke-lib-0.1.0.tgz" "$EMBEDDED/charts/tmpcharts-1234/"
task validate
ls -d "$PARENT"/charts/tmpcharts* "$EMBEDDED"/charts/tmpcharts* 2>/dev/null && fail "tmpcharts leftovers were not removed"

echo "== 3. build after validate"
task build
assert_package
assert_versions_restored

echo "== 4. a failing package leaves the subchart versions untouched"
touch "$REPO/not-a-directory"
if bash package.sh "$PARENT" "$SEMVER" "$REPO/not-a-directory"; then
  fail "package.sh should have failed"
fi
assert_versions_restored

echo "== 5. a failing dependency update restores the set-aside archives"
DEPS_TMP="$(mktemp -d)"

# write_chart <dir> <name> <dependency-name> <dependency-repository>
write_chart() {
  mkdir -p "$1/charts"
  cat >"$1/Chart.yaml" <<YAML
apiVersion: v2
name: $2
version: 1.0.0
dependencies:
  - name: $3
    repository: $4
    version: 0.1.0
YAML
}

# Snapshot every file except Chart.lock, which helm rewrites on a successful subchart update.
snapshot() {
  (cd "$1" && find . -type f ! -name Chart.lock -print0 | sort -z | xargs -0 sha256sum)
}

# Each scenario: name | parent dependency repository | embedded subchart dependency repository ("" = none).
# The file:// paths are relative to the chart: ../../lib from the parent, ../../../../lib from the subchart.
deps_scenarios=(
  "unreachable-parent|file://../../missing-lib|"
  "unreachable-subchart-after-parent-set-aside|file://../../lib|file://../../../../missing-lib"
  "unreachable-parent-after-subchart-updated|file://../../missing-lib|file://../../../../lib"
)

for scenario in "${deps_scenarios[@]}"; do
  IFS='|' read -r name parent_repo sub_repo <<<"$scenario"
  echo "-- $name"
  work="$DEPS_TMP/$name"
  scratch="$DEPS_TMP/$name-tmp"
  mkdir -p "$work/lib" "$scratch"
  cp -r "$FIXTURE/libs/smoke-lib/." "$work/lib/"
  chart="$work/charts/parent"
  write_chart "$chart" parent smoke-lib "$parent_repo"
  echo "placeholder parent archive" >"$chart/charts/smoke-lib-0.0.9.tgz"
  mkdir -p "$work/vendored"
  printf 'apiVersion: v2\nname: vendored\nversion: 2.0.0\n' >"$work/vendored/Chart.yaml"
  helm package "$work/vendored" --destination "$chart/charts" >/dev/null
  if [ -n "$sub_repo" ]; then
    write_chart "$chart/charts/embedded" embedded smoke-lib "$sub_repo"
    echo "placeholder subchart archive" >"$chart/charts/embedded/charts/smoke-lib-0.0.9.tgz"
  fi
  before="$(snapshot "$work")"

  if TMPDIR="$scratch" bash deps.sh "$chart" >"$DEPS_TMP/$name.log" 2>&1; then
    cat "$DEPS_TMP/$name.log"
    fail "$name: deps.sh should have failed"
  fi
  cat "$DEPS_TMP/$name.log"
  grep -q 'missing-lib' "$DEPS_TMP/$name.log" || fail "$name: deps.sh did not fail on the unreachable dependency"
  [ "$(snapshot "$work")" = "$before" ] || fail "$name: dependency archives were not restored byte-for-byte"
  [ -z "$(find "$work" -name 'tmpcharts*' -print -quit)" ] || fail "$name: tmpcharts residue left behind"
  [ -z "$(find "$scratch" -mindepth 1 -print -quit)" ] || fail "$name: backup residue left behind"
done

echo "== 6. validate a repo whose charts are all libraries"
find "$REPO" -mindepth 1 -delete
mkdir -p "$REPO/charts"
cp -r "$FIXTURE/libs/smoke-lib" "$REPO/charts/"
task validate

echo "Smoke test passed"
