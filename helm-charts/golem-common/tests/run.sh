#!/bin/bash
# run.sh: renders the golem-common templates through the consumer fixture chart and checks the output,
# the failure cases, and that the consumer passes the golem-helm-build semgrep rules on its templates
# and on its rendered output. Runs inside the golem-helm-build image (helm, semgrep).
#
# Usage: run.sh <golem-common chart dir> <semgrep-rules dir>
# The chart is copied to a temporary directory, so the source tree is never written to.

set -euo pipefail

USAGE="usage: run.sh <chart dir> <semgrep-rules dir>"
SRC="${1:?$USAGE}"
RULES="${2:?$USAGE}"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
NAME="golem-common"
RELEASE="consumer"
LIB="$WORK/$NAME"
cp -r "$SRC" "$LIB"
CONSUMER="$LIB/tests/consumer"
RENDERED="$WORK/rendered"

DIGEST="sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
FAILURES=0

INDENT="          "
MAIN_REPOSITORY="registry.example.com/team/app"
MAIN_IMAGE="${INDENT}image: $MAIN_REPOSITORY:1.2.3"
PULL_DEFAULT="${INDENT}imagePullPolicy: IfNotPresent"

fail() { echo "FAIL: $1" >&2; FAILURES=$((FAILURES + 1)); }

render() { helm template "$RELEASE" "$CONSUMER" "$@" 2>&1; }

# expect_render <description> <expected line> [helm --set args...]
expect_render() {
  local desc="$1" expected="$2" out
  shift 2
  if ! out="$(render "$@")"; then
    fail "$desc: render failed: $out"
    return
  fi
  if ! grep -qxF -- "$expected" <<<"$out"; then
    fail "$desc: expected line '$expected' in:"$'\n'"$out"
    return
  fi
  echo "ok: $desc"
}

# expect_failure <description> <expected error substring> [helm --set args...]
expect_failure() {
  local desc="$1" expected="$2" out
  shift 2
  if out="$(render "$@")"; then
    fail "$desc: render should have failed"
    return
  fi
  if ! grep -qF -- "$expected" <<<"$out"; then
    fail "$desc: expected error '$expected', got: $out"
    return
  fi
  echo "ok: $desc"
}

echo "== lint and dependencies"
helm lint "$LIB"
helm dependency update "$CONSUMER" >/dev/null
helm lint "$CONSUMER"

echo "== packaging leaves the tests out of the library"
helm package "$LIB" --destination "$WORK/package" >/dev/null
# Listing is its own command, so that a missing or unreadable package stops the run.
tar -tzf "$WORK/package/$NAME"-*.tgz >"$WORK/package.lst"
if grep -q "^$NAME/tests/" "$WORK/package.lst"; then
  fail "the packaged library contains tests/"
fi

# values_file <name> <line under images.main> prints the path of a values file holding it. Tags must come
# from a file: --set does not turn them into floats.
values_file() {
  local path="$WORK/$1.yaml"
  printf 'images:\n  main:\n    %s\n' "$2" >"$path"
  echo "$path"
}

echo "== rendering"
expect_render "image.v1 uses global.registry and the chart version" "$MAIN_IMAGE"
expect_render "image.v1 uses the image registry, tag and digest" \
  "${INDENT}image: other.example.com/team/sidecar:2.0.0@$DIGEST"
expect_render "image.v1 omits the registry when none is set" "${INDENT}image: team/app:1.2.3" \
  --set global.registry=null
expect_render "image.v1 trims a trailing slash from the global registry" "$MAIN_IMAGE" \
  --set global.registry=registry.example.com/
expect_render "image.v1 trims a trailing slash from the image registry" "${INDENT}image: host.example.com/team/app:1.2.3" \
  --set images.main.registry=host.example.com/
expect_render "image.v1 keeps a quoted tag from a values file" "${INDENT}image: $MAIN_REPOSITORY:1.10" \
  -f "$(values_file quoted 'tag: "1.10"')"
expect_render "image.v1 accepts an integer tag from --set" "${INDENT}image: $MAIN_REPOSITORY:20231201" \
  --set images.main.tag=20231201
expect_render "image.v1 treats a tag of 0 as set" "${INDENT}image: $MAIN_REPOSITORY:0" --set images.main.tag=0
expect_render "imagepullpolicy.v1 defaults to IfNotPresent" "$PULL_DEFAULT"
expect_render "imagepullpolicy.v1 reads images.main.pullPolicy" "${INDENT}imagePullPolicy: Never" \
  --set images.main.pullPolicy=Never
expect_render "imagepullpolicy.v2 reads the image pullPolicy" "${INDENT}imagePullPolicy: Always"
expect_render "imagepullpolicy.v2 defaults to IfNotPresent" "$PULL_DEFAULT" \
  --set images.main.pullPolicy=Never --set images.sidecar.pullPolicy=null

echo "== failure cases"
for tag in 1.10 20231201 0; do
  expect_failure "image.v1 rejects the unquoted tag $tag from a values file" "quote it in the values file" \
    -f "$(values_file unquoted "tag: $tag")"
done
expect_failure "image.v1 requires the image key" "has no 'image' key" --set images.main.image=null
expect_failure "image.v1 requires the image dictionary" "the image dictionary is missing" --set images.sidecar=null
expect_failure "imagepullpolicy.v1 rejects an invalid policy" 'invalid pullPolicy "Sometimes"' \
  --set images.main.pullPolicy=Sometimes
expect_failure "imagepullpolicy.v2 rejects an invalid policy" 'invalid pullPolicy "always"' \
  --set images.sidecar.pullPolicy=always

echo "== the consumer passes the golem-helm-build rules"
SEMGREP=(semgrep scan --metrics=off --disable-version-check --no-git-ignore --error --quiet)
"${SEMGREP[@]}" --config "$RULES/helm" "$CONSUMER/Chart.yaml" "$CONSUMER/templates" \
  || fail "helm rules reported findings on the consumer templates"
helm template "$RELEASE" "$CONSUMER" --output-dir "$RENDERED" >/dev/null
"${SEMGREP[@]}" --config "$RULES/k8s" "$RENDERED" || fail "k8s rules reported findings on the rendered consumer"

# Runs last: it changes the consumer chart's version.
echo "== build metadata in the chart version"
sed -i 's/^version: .*/version: 1.2.3+build.5/' "$CONSUMER/Chart.yaml"
expect_render "image.v1 replaces + in the default tag" "${INDENT}image: $MAIN_REPOSITORY:1.2.3_build.5"

if [ "$FAILURES" -ne 0 ]; then
  echo "$NAME tests: $FAILURES failure(s)" >&2
  exit 1
fi
echo "$NAME tests passed"
