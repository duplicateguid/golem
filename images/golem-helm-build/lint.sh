#!/bin/bash
# lint.sh: Lint a Helm chart or all subcharts if the chart is a parent chart, with colored output
#
# Dependencies must already be in place: run deps.sh (the `prepare_dependencies` task) first.

set -e

CHART_DIR="$1"

# shellcheck source=common.sh
. "$(dirname "$0")/common.sh"

if [ -z "$CHART_DIR" ]; then
  error "Usage: $0 <chart-directory>"
fi

# Lint each embedded subchart (see list_embedded_subcharts in common.sh).
has_embedded_subcharts=false
while IFS= read -r sub; do
  [ -n "$sub" ] || continue
  has_embedded_subcharts=true
  info "Linting subchart: $sub"
  helm lint "$sub" --quiet || error "Lint failed for $sub"
done < <(list_embedded_subcharts "$CHART_DIR")

# Lint the chart. When embedded subcharts exist, skip the parent lint because
# helm lint rejects undeclared charts/ entries. The subcharts were already
# linted above and the parent is still validated by helm template in the
# validate_chart task.
if [ "$has_embedded_subcharts" = false ]; then
  info "Linting chart: $CHART_DIR"
  helm lint "$CHART_DIR" --quiet || error "Lint failed for $CHART_DIR"
else
  info "Skipping parent lint for $CHART_DIR (subcharts linted individually; parent validated by helm template)"
fi
