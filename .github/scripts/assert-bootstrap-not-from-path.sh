#!/usr/bin/env bash
#
# assert-bootstrap-not-from-path — fail when a build task compiles the CLI with
# whatever binary currently owns a shared name.
#
# WHY THIS EXISTS
#
# `method: none` (see assert-task-always-runs.sh) stops the freshness check
# from lying. This stops the *compiler* from being ambient.
#
# The root taskfile once ran `gol build go golem`, resolving PATH.
# `/usr/bin/gol` is shared by every worktree on a machine and is rewritten
# by `task replace-cli`, so the bootstrap compiler was whichever build
# installed last — in practice an unmerged feature build, which changed twice
# within one investigation. Sessions were mitigating this by asserting the
# version by hand before trusting a result: a workaround propagated by
# discipline, which fails the instant someone reads a prompt carelessly.
#
# The taskfile now calls {{.GOLEM_BOOTSTRAP}}, a release that only
# `task bootstrap` writes. Restoring a bare `gol <subcommand>` anywhere in
# the taskfile would quietly reinstate the ambient compiler and change no
# output whatsoever, which is exactly the class of regression this repository
# has already been bitten by. So it is a build failure, not a review note.
#
# Usage: assert-bootstrap-not-from-path.sh <taskfile>
#
# Comment lines and `desc:` lines are exempt — neither is executed, and prose
# describing the old form is fine. Paths such as artifacts/projects/golem/gol
# are not matches: a violation is the bare name followed by a CLI subcommand.
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $(basename "$0") <taskfile>" >&2
  exit 64
fi

TASKFILE="$1"

if [ ! -r "$TASKFILE" ]; then
  echo "ERROR: cannot read taskfile: $TASKFILE" >&2
  exit 1
fi

echo "== checking that no task compiles with a PATH-resolved golem =="
echo "  taskfile: $TASKFILE"

SUBCOMMANDS='build|deploy|publish|validate|generate|test|init|update|eject|haul'

# Comments and descriptions are blanked first so that prose about the old form
# does not trip the check. Line numbers are preserved. What remains is command
# text.
violations="$(
  sed -e 's/[[:space:]]*#.*$//' -e 's/^[[:space:]]*desc:.*$//' "$TASKFILE" \
    | grep -nE "(^|[^[:alnum:]_./-])gol(-dev)?[[:space:]]+($SUBCOMMANDS)([[:space:]]|\$)" \
    || true
)"

if [ -n "$violations" ]; then
  cat >&2 <<EOF

AMBIENT BOOTSTRAP COMPILER

  $TASKFILE invokes gol by bare name:

$(printf '%s\n' "$violations" | sed 's/^/    /')

  That resolves through PATH to a binary shared by every worktree on the
  machine and rewritten by \`task replace-cli\`, so the compiler that builds
  this CLI becomes whichever build installed last — including an unmerged
  feature build, and including one that changes midway through a verification.

  Use the designated bootstrap instead:

      "{{.GOLEM_BOOTSTRAP}}" build go golem

  and add \`assert-bootstrap-designated\` to the task's deps (or
  \`assert-bootstrap-released\` if the task is self-hosting) so the compiler is
  checked before the build starts. \`task bootstrap\` installs it.
EOF
  exit 1
fi

echo "  ✓ every gol invocation uses the designated bootstrap"
