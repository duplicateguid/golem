#!/usr/bin/env bash
#
# assert-task-always-runs — fail when a task whose correctness depends on always
# running has become skippable.
#
# WHY THIS EXISTS
#
# go-task only fingerprints a task when it declares BOTH `sources:` and
# `generates:`. `build-cli` declares `generates:` alone, so it rebuilds every
# time — and that is the only reason any "is this binary current?" check means
# anything. Its correctness rested on the ABSENCE of a key.
#
# Adding `sources:` is an obvious, well-intentioned speedup that a reviewer
# would read as COMPLETING the declaration. It would silently permit a stale
# artifact to be validated, and no output would change. A control whose
# correctness depends on nobody improving it is not a control.
#
# `method: none` disables the up-to-date check regardless of what
# `sources:`/`generates:` say, so a later `sources:` addition becomes inert
# rather than fatal. This script makes that key REQUIRED: it is greppable, and
# removing it is a visible diff line that fails the build. An absence is
# neither greppable nor visible.
#
# The second guarded task, `sync-instructions`, is skippable today. Measured on
# go-task 3.52.0 (2026-08-20):
#
#   sources+generates, generated file CONTENT overwritten  → "up to date", SKIPPED
#   sources+generates, generates directory deleted         → "not up-to-date"
#
# The `checksum` method hashes sources only; for `generates` it checks that the
# glob still matches at least one file, never what those files contain. So a
# corrupted generated file is skipped over and `//go:embed all:data` embeds the
# garbage: successful build, correct exit code, wrong shipped content.
#
# Usage: assert-task-always-runs.sh <taskfile> <task>...
#
# Fails closed: an unreadable taskfile or an absent task is an error, never a
# pass. A guard that cannot see what it guards must not report success.
set -euo pipefail

if [ "$#" -lt 2 ]; then
  echo "usage: $(basename "$0") <taskfile> <task>..." >&2
  exit 64
fi

TASKFILE="$1"
shift

if [ ! -r "$TASKFILE" ]; then
  echo "ERROR: cannot read taskfile: $TASKFILE" >&2
  exit 1
fi

echo "== checking that guarded tasks always run =="
echo "  taskfile: $TASKFILE"

# Walks the `tasks:` section only, so a var or env key sharing a task's name
# cannot satisfy the check. Task headers sit at two spaces, their keys at four.
#   exit 0 = declares `method: none`   2 = task absent   3 = task skippable
scan_task() {
  awk -v want="$1" '
    /^tasks:[[:space:]]*$/            { in_tasks = 1; next }
    in_tasks && /^[^[:space:]#]/      { in_tasks = 0 }
    !in_tasks                         { next }
    /^  [^[:space:]#][^:]*:[[:space:]]*$/ {
      name = $0
      sub(/^  /, "", name)
      sub(/:[[:space:]]*$/, "", name)
      current = (name == want)
      if (current) { found = 1 }
      next
    }
    current && /^    method:[[:space:]]*none[[:space:]]*$/ { declared = 1 }
    END {
      if (!found)    { exit 2 }
      if (!declared) { exit 3 }
      exit 0
    }
  ' "$TASKFILE"
}

status=0

for task in "$@"; do
  rc=0
  scan_task "$task" || rc=$?

  case "$rc" in
    0)
      echo "  ✓ $task declares method: none"
      ;;
    2)
      cat >&2 <<EOF

GUARDED TASK NOT FOUND

  $TASKFILE declares no task named "$task".

  This script is wired into the build precisely so that this task cannot
  quietly stop existing. If the task was renamed, update the caller in
  taskfile.yml (verify-taskfile-fingerprints) to name the new task.
EOF
      status=1
      ;;
    3)
      cat >&2 <<EOF

TASK IS SKIPPABLE: $task

  "$task" does not declare "method: none", so go-task is free to decide it is
  up to date and skip it.

  This matters even if the task declares no "sources:" today: go-task
  fingerprints only when BOTH "sources:" and "generates:" are present, so a
  task with "generates:" alone runs every time BY ACCIDENT. Adding "sources:"
  later — which looks like completing the declaration — silently turns that
  accident off, and a stale artifact gets validated with no change in output.

  Fix by adding, inside the "$task" task:

      method: none

  Do not instead remove "generates:" — the up-to-date check must be disabled
  explicitly, so that the guarantee is a key someone has to delete rather than
  an absence someone can fill in.
EOF
      status=1
      ;;
    *)
      echo "ERROR: could not scan \"$task\" in $TASKFILE (awk exit $rc)" >&2
      status=1
      ;;
  esac
done

exit "$status"
