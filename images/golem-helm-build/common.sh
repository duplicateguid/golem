#!/bin/bash
# common.sh: helpers shared by deps.sh, lint.sh and package.sh. Source it, do not execute it.

# Function for colored output
info() { echo -e "\033[32m$1\033[0m"; }
warn() { echo -e "\033[33m$1\033[0m"; }
error() { echo -e "\033[31m$1\033[0m"; exit 1; }

# Print the embedded subcharts of a chart: directories under <chart>/charts holding at least one non-tgz file.
# Leftover helm working directories (tmpcharts*) are never subcharts, even when they are not empty.
list_embedded_subcharts() {
  local chart_dir="$1" sub
  [ -d "$chart_dir/charts" ] || return 0
  for sub in "$chart_dir/charts"/*/; do
    case "$(basename "$sub")" in tmpcharts*) continue ;; esac
    if [ -d "$sub" ] && [ -n "$(find "$sub" -type f ! -name '*.tgz' -print -quit)" ]; then
      echo "${sub%/}"
    fi
  done
}
