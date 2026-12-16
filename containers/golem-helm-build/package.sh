#!/bin/bash
# package.sh: Package a chart with `helm package`, stamping every embedded subchart with the chart version.
#
# Usage: package.sh <chart-directory> <semver> <destination-directory>
#
# The original Chart.yaml of each subchart is restored on every exit path (including a failed
# `helm package`), so the working tree is never left modified.

set -e

CHART_DIR="$1"
SEMVER="$2"
DEST_DIR="$3"

# shellcheck source=common.sh
. "$(dirname "$0")/common.sh"

if [ -z "$CHART_DIR" ] || [ -z "$SEMVER" ] || [ -z "$DEST_DIR" ]; then
  error "Usage: $0 <chart-directory> <semver> <destination-directory>"
fi

BACKUP_DIR="$(mktemp -d)"
STAMPED_LIST="$BACKUP_DIR/stamped.list"
: > "$STAMPED_LIST"

restore_subchart_versions() {
  local i=0 file
  while IFS= read -r file; do
    cp -p "$BACKUP_DIR/$i" "$file"
    i=$((i + 1))
  done < "$STAMPED_LIST"
  rm -rf "$BACKUP_DIR"
}
trap restore_subchart_versions EXIT

if [ -d "$CHART_DIR/charts" ]; then
  i=0
  while IFS= read -r file; do
    # Recorded before the stamp, so an interrupted stamping loop is still fully restored.
    cp -p "$file" "$BACKUP_DIR/$i"
    echo "$file" >> "$STAMPED_LIST"
    i=$((i + 1))
    sed -i "s/^version:.*/version: $SEMVER/" "$file"
  done < <(find "$CHART_DIR/charts" -name Chart.yaml -type f)
  [ "$i" -eq 0 ] || info "Subchart versions updated to $SEMVER for $CHART_DIR"
fi

mkdir -p "$DEST_DIR"
helm package "$CHART_DIR" --version "$SEMVER" --destination "$DEST_DIR"
