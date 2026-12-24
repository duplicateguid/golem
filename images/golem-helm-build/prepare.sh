#!/bin/bash
# prepare.sh: Get every chart in a directory ready for helm lint, template and package.
#
# Usage: prepare.sh <charts-directory>
#
# A chart is a directory of <charts-directory>, or a subchart in the charts/ directory of a chart. All of them get the
# same two steps: values.schema.json is generated from values.schema.yaml where there is one, and `helm dependency
# update` downloads what Chart.yaml declares.

set -euo pipefail
shopt -s nullglob

CHARTS_DIR="${1:?Usage: $0 <charts-directory>}"

# Prints the charts in a directory, each after its subcharts: Helm does not update the dependencies of a subchart when
# it updates the parent, and a subchart has to be complete before that.
list_charts() {
  local chart
  for chart in "$1"/*/; do
    list_charts "${chart}charts"
    echo "${chart%/}"
  done
}
charts="$(list_charts "$CHARTS_DIR")"

# All schemas come first, because a dependency can be another chart of this repository (file://).
while IFS= read -r chart; do
  [ -f "$chart/values.schema.yaml" ] || continue
  echo "Generating $chart/values.schema.json"
  # Embeds definitions.json and points the references to the base schema at it
  yq -o=json "$chart/values.schema.yaml" |
    jq --slurpfile defs definitions.json '.definitions = $defs[0]' |
    sed 's|base_schema-1.0.json#/definitions|#/definitions|g' >"$chart/values.schema.json"
done <<<"$charts"

while IFS= read -r chart; do
  echo "Updating the dependencies of $chart"
  helm dependency update "$chart"
done <<<"$charts"
