#!/usr/bin/env bash
# Stage the manifest-pinned official static Linux jq for a container bind mount.
# Never reuse PATH's jq: it may be an Aqua proxy or depend on the host's libc.
# Usage: bash provision-jq.sh <output-directory>
# Prints the expected `jq --version` on stdout; callers must assert it inside
# the container before testing. Downloads and diagnostics stay off stdout.
set -euo pipefail

fail() {
  printf 'error: %s\n' "$1" >&2
  exit 1
}

[ "$#" -eq 1 ] && [ -d "$1" ] || fail "provide an existing jq output directory."
DEST="$(cd "$1" && pwd)"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
MANIFEST="$REPO_ROOT/projects/golem-tools/manifest/aqua.yaml"
[ -r "$MANIFEST" ] || fail "cannot read jq manifest: $MANIFEST"
VERSION="$(sed -n 's|^[[:space:]]*-[[:space:]]*name:[[:space:]]*jqlang/jq@\([^[:space:]#]*\).*|\1|p' "$MANIFEST")"
[[ "$VERSION" =~ ^jq-[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
  fail "manifest must contain exactly one jqlang/jq@jq-X.Y.Z pin; found: '$VERSION'"

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) fail "unsupported host architecture for the Linux jq container asset." ;;
esac
for tool in curl sha256sum; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is required to provision jq."
done

ASSET="jq-linux-$ARCH"
URL="https://github.com/jqlang/jq/releases/download/$VERSION"
STAGE="$(mktemp -d "$DEST/.jq-download.XXXXXX")"
trap 'rm -f "$STAGE/checksums" "$STAGE/jq"; rmdir "$STAGE"' EXIT

download() {
  if ! curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
    --connect-timeout 15 --max-time 120 --retry 2 --output "$2" "$1"; then
    fail "jq download failed: $1"
  fi
  [ -s "$2" ] || fail "jq download was empty: $1"
}

download "$URL/sha256sum.txt" "$STAGE/checksums"
CHECKSUM="$(awk -v asset="$ASSET" '$2 == asset {print $1}' "$STAGE/checksums")"
[[ "$CHECKSUM" =~ ^[0-9a-fA-F]{64}$ ]] ||
  fail "release checksums must contain exactly one SHA-256 for $ASSET."
download "$URL/$ASSET" "$STAGE/jq"
if ! (cd "$STAGE" && printf '%s  jq\n' "$CHECKSUM" | sha256sum -c >&2); then
  fail "jq checksum mismatch for $VERSION/$ASSET."
fi
chmod 755 "$STAGE/jq"
mv "$STAGE/jq" "$DEST/jq"
printf '%s\n' "$VERSION"
