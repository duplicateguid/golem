#!/usr/bin/env bash
#
# install-trivy.sh — download a pinned Trivy release and verify it.
#
# Usage: install-trivy.sh <bin-dir>
#
# Environment (required):
#   TRIVY_VERSION  release version, without the leading v.
#   TRIVY_SHA256   sha256 of that release's Linux-64bit archive.
#
# Nothing is extracted unless the archive matches.
set -euo pipefail

bin_dir="${1:?usage: install-trivy.sh <bin-dir>}"
: "${TRIVY_VERSION:?TRIVY_VERSION is not set}"
: "${TRIVY_SHA256:?TRIVY_SHA256 is not set}"

archive="trivy_${TRIVY_VERSION}_Linux-64bit.tar.gz"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

curl -fsSL --retry 3 -o "${work}/${archive}" \
  "https://github.com/aquasecurity/trivy/releases/download/v${TRIVY_VERSION}/${archive}"
# Short options only: BusyBox sha256sum has no long ones.
if ! echo "${TRIVY_SHA256}  ${work}/${archive}" | sha256sum -c - >/dev/null; then
  echo "::error::sha256 mismatch for ${archive}"
  exit 1
fi

mkdir -p "$bin_dir"
tar -xzf "${work}/${archive}" -C "$bin_dir" trivy
chmod +x "${bin_dir}/trivy"
