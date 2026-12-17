#!/usr/bin/env bash
#
# assert-artifact-provenance — refuse to let a "validated at SHA X" claim be
# made about a binary that did not come from X on a clean tree.
#
# WHY THIS EXISTS
#
# Every session in this workstream reports "task build-cli and task integration:local
# both exit 0" as proof of correctness. That sentence names two exit codes and
# implies a third thing it never checks: that the binary the suite ran against
# was built from the commit being claimed. The bracket around a validation run
# recorded no provenance at all, so a stale artifact — or one built from a tree
# with uncommitted edits — produced a report indistinguishable from a true one.
#
# `gol version --json` reports the commit injected by the Go builder.
# Unlike a version tag's prerelease-only .h<sha> suffix, this works for stable
# releases too. JSON is authoritative; a suffix never overrides missing,
# unknown or mismatched commit metadata. jq is required to parse it.
#
# A dirty tree fails outright rather than being reported as a warning: a dirty
# build still takes HEAD's commit, so the metadata cannot distinguish it from
# a clean one. This checks a self-report and the current tree, not a signed
# attestation of the sources or the tree's state at build time.
#
# Inputs are passed explicitly rather than being read from git, so the guard is
# testable without constructing repositories.
#
# Usage:
#   assert-artifact-provenance.sh --binary <path> --head-sha <sha> --dirty <true|false>
set -euo pipefail

BINARY=""
HEAD_SHA=""
DIRTY=""

usage() {
  echo "usage: $(basename "$0") --binary <path> --head-sha <sha> --dirty <true|false>" >&2
  exit 64
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --binary)   [ "$#" -ge 2 ] || usage; BINARY="$2";   shift 2 ;;
    --head-sha) [ "$#" -ge 2 ] || usage; HEAD_SHA="$2"; shift 2 ;;
    --dirty)    [ "$#" -ge 2 ] || usage; DIRTY="$2";    shift 2 ;;
    *)          usage ;;
  esac
done

[ -n "$BINARY" ] || usage
case "$DIRTY" in
  true|false) ;;
  *) usage ;;
esac

echo "== verifying artifact provenance =="
echo "  binary:   $BINARY"
echo "  head:     ${HEAD_SHA:-<empty>}"
echo "  dirty:    $DIRTY"

fail() {
  printf '\n%s\n\n' "$1" >&2
  shift
  printf '%s\n' "$@" >&2
  printf '\n%s\n' "  Rebuild with \`task build-cli\` on a clean tree, then re-run this check." >&2
  exit 1
}

if [ "$DIRTY" = "true" ]; then
  fail "WORKING TREE IS DIRTY" \
    "  The artifact takes HEAD's commit whether or not the tree was" \
    "  clean when it was built, so the metadata cannot tell a committed build" \
    "  from one containing uncommitted edits. No claim of the form" \
    "  \"validated at $HEAD_SHA\" can be supported from here."
fi

if [ -z "$HEAD_SHA" ]; then
  fail "NO COMMIT TO ATTRIBUTE THE ARTIFACT TO" \
    "  --head-sha was empty. A provenance check with no expected commit" \
    "  would pass against any binary at all, which is worse than no check."
fi

if [[ ! "$HEAD_SHA" =~ ^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$ ]]; then
  fail "INVALID HEAD COMMIT" \
    "  --head-sha must be a full 40- or 64-character hexadecimal Git hash," \
    "  not an abbreviated prefix: $HEAD_SHA"
fi

if [ ! -f "$BINARY" ] || [ ! -x "$BINARY" ]; then
  fail "ARTIFACT MISSING OR NOT EXECUTABLE" \
    "  $BINARY cannot be run, so it cannot be the binary anything was" \
    "  validated against."
fi

if ! command -v jq >/dev/null 2>&1; then
  fail "JQ IS REQUIRED TO VERIFY ARTIFACT PROVENANCE" \
    "  Install jq and make it available on PATH; JSON cannot be verified without it."
fi

if ! VERSION_OUTPUT="$("$BINARY" version --json)" || [ -z "$VERSION_OUTPUT" ]; then
  fail "ARTIFACT CANNOT REPORT ITS VERSION" \
    "  \`$BINARY version --json\` failed or printed nothing:" \
    "" \
    "${VERSION_OUTPUT:-<no output>}"
fi

# Validate before extracting: shell command substitution would strip trailing
# newlines from an otherwise malformed commit string. Slurping also rejects
# multiple JSON documents rather than accepting whichever one jq prints last.
if ! COMMIT="$(printf '%s' "$VERSION_OUTPUT" | jq -ers '
    if length != 1 then error("expected one JSON object") else .[0] end
    | if type != "object" then error("expected one JSON object") else . end
    | if (.version | if type == "string" then test("\\S") else false end)
      then . else error("version must be a nonempty string") end
    | .commit
    | if type != "string" then error("commit must be a string")
      elif length < 8 or length > 64 or test("[^0-9a-fA-F]")
      then error("commit must contain 8 to 64 hexadecimal characters")
      else . end
  ' 2>&1)"; then
  fail "ARTIFACT CANNOT REPORT VALID COMMIT JSON" \
    "  \`$BINARY version --json\` did not provide usable build metadata:" \
    "  $COMMIT" \
    "  stdout: $VERSION_OUTPUT"
fi

# The Go builder uses exactly eight hex characters; longer hashes are also
# accepted, but never arbitrary shorter prefixes or an abbreviated HEAD.
case "${HEAD_SHA,,}" in
  "${COMMIT,,}"*) ;;
  *)
    fail "ARTIFACT WAS BUILT FROM A DIFFERENT COMMIT" \
      "  artifact commit: $COMMIT" \
      "  HEAD:            $HEAD_SHA" \
      "" \
      "  Whatever this binary was tested against, it was not this commit." \
      "  This is the failure that a green \"task build-cli && task integration:local\"" \
      "  cannot see: both exit 0 while measuring the wrong artifact."
    ;;
esac

echo "  ✓ artifact commit $COMMIT matches HEAD $HEAD_SHA; working tree is clean"
