#!/usr/bin/env bash
#
# assert-bootstrap-compiler — fail when the binary that compiles this repo is
# not the one that was designated.
#
# TWO PROPERTIES, DELIBERATELY SEPARATED
#
# The first version of this script checked one thing and was wired to tasks that
# needed a different thing. That is exactly the defect to avoid — a control
# that verifies the property it names, but not the property we need — so the two
# are now distinct modes with distinct call sites.
#
#   --designated   Property A: the compiler is an explicitly named path that
#                  exists, runs, and identifies itself. Never a name resolved
#                  through PATH.
#
#   --released     Property A, plus Property B: the compiler is a bare released
#                  version (X.Y.Z).
#
# WHY A APPLIES EVERYWHERE
#
# A `gol` resolved through PATH is one name shared by every worktree on a
# machine and is overwritten by `replace-cli`, so the compiler would be
# whichever build installed last, including an unmerged one, and could change
# between two commands of one verification. Property A is what makes
# that impossible, and it holds wherever a build runs.
#
# WHY B APPLIES ONLY TO SELF-HOSTING BUILDS
#
# `build-cli` is golem compiling golem. There, the instrument and the specimen
# are the same code, so a defect in the build path can be present in both and
# conceal itself. Requiring a release breaks that circularity.
#
# The `build-golem-<plugin>` tasks are NOT self-hosting: golem compiles a
# plugin. There is no circularity to break, so B buys nothing — and in CI it is
# actively wrong. `setup-golem` hands those jobs the golem built from the
# commit under test, deliberately, per the accepted ADR "Golem Builds
# Itself": a builder fix must take effect on the very commit that lands it.
# Demanding a release there would mean a PR that changes plugin-build behaviour
# is compiled by an older CLI that does not contain the change.
#
# So the distinction is by TASK KIND, not by environment. Nothing here keys off
# CI; an environment-conditional guard would be unenforced exactly where nobody
# is watching.
#
# The version is read from the `version` SUBCOMMAND, which prints the bare
# version and nothing else; `--version` is not the contract this check reads.
#
# SCOPE LIMIT, so this is not mistaken for more than it is: this is a PROVENANCE
# control, not a RACE control. It runs once at the start of the build and cannot
# detect a swap during it. What closes that window is that no task writes the
# bootstrap path except `task bootstrap`.
#
# Usage: assert-bootstrap-compiler.sh --designated|--released <binary>
#
# Fails closed: a missing, non-executable or silent binary is an error in both
# modes.
set -euo pipefail

MODE=""
BOOTSTRAP=""

usage() {
  echo "usage: $(basename "$0") --designated|--released <binary>" >&2
  exit 64
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --designated|--released)
      [ -z "$MODE" ] || usage
      MODE="${1#--}"
      shift
      ;;
    -*)
      usage
      ;;
    *)
      [ -z "$BOOTSTRAP" ] || usage
      BOOTSTRAP="$1"
      shift
      ;;
  esac
done

[ -n "$MODE" ] || usage
[ -n "$BOOTSTRAP" ] || usage

RECOVERY=$(cat <<'EOF'
  Recover with:

      task bootstrap

  which downloads the pinned released golem, or builds this checkout from
  source when no release is published, and installs it for this user only. It needs no sudo and does not touch
  /usr/bin/gol, so it cannot disturb another worktree mid-build.

  In CI the designated compiler comes from the `setup-golem` action, which
  downloads the golem artifact built earlier in the same run and exports
  GOLEM_BOOTSTRAP. If this fired in CI, that step did not do its work.
EOF
)

if [ ! -x "$BOOTSTRAP" ]; then
  cat >&2 <<EOF

BOOTSTRAP COMPILER MISSING

  Not an executable file: $BOOTSTRAP

  This repo compiles itself with an explicitly designated binary rather than
  whatever currently owns the global name "gol", so the build cannot start
  until that binary exists. There is deliberately no PATH fallback: falling
  back would silently restore the ambient compiler.

$RECOVERY
EOF
  exit 1
fi

# `version` prints the bare version and nothing else.
if ! reported="$("$BOOTSTRAP" version 2>/dev/null)"; then
  cat >&2 <<EOF

BOOTSTRAP COMPILER DID NOT ANSWER "version"

  $BOOTSTRAP version

  failed. This check uses the "version" subcommand, which prints the bare
  version and nothing else.

$RECOVERY
EOF
  exit 1
fi

reported="$(printf '%s' "$reported" | tr -d '\r' | head -n 1 | tr -d '[:space:]')"

if [ -z "$reported" ]; then
  cat >&2 <<EOF

BOOTSTRAP COMPILER REPORTED NO VERSION

  $BOOTSTRAP version

  produced no output. A binary that cannot identify itself cannot be accepted
  as the compiler: there would be no input that yields a silent pass.

$RECOVERY
EOF
  exit 1
fi

echo "== checking bootstrap compiler =="
echo "  binary:  $BOOTSTRAP"
echo "  mode:    $MODE"

case "$MODE" in
  designated)
    # Property A only. An in-flight build is legitimate here: what is rejected
    # is an AMBIENT compiler, not a prerelease one.
    echo "  ✓ designated compiler present, reports $reported"
    ;;
  released)
    # WHAT THIS ANSWERS: the GRAMMAR of a self-report. The binary was asked to
    # describe itself and the answer has the shape of a release.
    #
    # WHAT THIS DOES NOT ANSWER: whether the binary IS a released artifact. The
    # input to this check comes from the thing being audited, so a hand-built
    # binary printing "9.9.9" passes. This is the one control here that takes
    # its evidence from the suspect rather than from a neighbouring observable,
    # and it is the one a reader is most likely to over-read.
    #
    # IT IS NOT THE PROVENANCE CONTROL, AND MUST NOT BE READ AS ONE.
    # Nothing verifies provenance by content today: `task bootstrap` compares no
    # checksum. It either downloads the release named by BOOTSTRAP_VERSION over
    # HTTPS or, when that returns 404, builds the checkout and stamps the
    # version itself. This check only catches a compiler that reports itself as
    # a prerelease.
    #
    # Misreading a shape check as a provenance check once produced a broken control: it
    # asserted this same regex against a PATH-resolved binary, with nothing
    # behind it, and so proved only that whatever owned the global name
    # could describe itself convincingly.
    if ! printf '%s' "$reported" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
      cat >&2 <<EOF

BOOTSTRAP COMPILER IS NOT A RELEASE

  $BOOTSTRAP reports "$reported"; this build requires a bare release version
  (X.Y.Z — no -alpha, no -dev, no .h<sha> suffix).

  This task is SELF-HOSTING: golem compiles golem, so instrument and specimen
  are the same code and a defect in the build path could be present in both.
  A released compiler breaks that circularity.

  If you are reading this because you wired a NON-self-hosting task to
  --released, the fix is --designated instead. Plugin builds compile a plugin,
  not the CLI, so there is no circularity for a release to break.

$RECOVERY
EOF
      exit 1
    fi
    echo "  ✓ released version $reported"
    ;;
  *)
    # Unreachable: MODE is set only by the parser above, which accepts exactly
    # two values. Present so that adding a mode cannot fall through to a silent
    # pass.
    echo "ERROR: unhandled mode: $MODE" >&2
    exit 1
    ;;
esac
