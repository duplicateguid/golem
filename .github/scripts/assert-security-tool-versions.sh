#!/usr/bin/env bash
#
# assert-security-tool-versions — fail when the security binary PATH resolves is
# not the one the toolchain manifest (projects/golem-tools/manifest/aqua.yaml)
# pins.
#
# WHY THIS EXISTS
#
# Golem pinned its security tooling in two places that never spoke to each
# other. The (then embedded) manifest pinned anchore/syft@v1.18.1 and
# anchore/grype@v0.87.0; four workflows installed syft 1.46.0 and asserted
# 1.46.0 against their own hardcoded copy of that number. Both sides were
# internally consistent, so both sides were green, and they had drifted 28 minor
# versions apart. The SBOM CI publishes was produced by a syft the shipped
# binary does not pin, and the grype a developer runs locally sits on a
# vulnerability database schema Anchore end-of-lifed — its feed stops updating,
# `db update` still exits 0, and the scan reports fewer findings without
# reporting that it is blind. It fails toward quiet.
#
# ONE REPRESENTATION, NOT TWO
#
# The workflows previously each carried `expected="1.46.0"`. That is a check
# that a pin agrees with itself: it can only catch PATH shadowing, never a
# manifest that disagrees. This script reads the expectation FROM THE MANIFEST,
# so there is exactly one place a pin is written down. No version literal
# appears below, and a test asserts that none ever does — a second copy of a pin
# is the defect, not the fix.
#
# WHY THE RESOLVED BINARY, NOT THE INSTALLER
#
# syft and grype are invoked by BARE NAME (internal/builder/sbom.go,
# internal/validate/security.go), so which binary runs is decided by PATH
# ordering. In CI the pinned copies win only because the installer action
# prepends its directory ahead of the aqua-managed copies baked into the runner
# image. That is true today and asserted nowhere; if the ordering changes, the
# build stays green, the SBOM stays valid, and the workflow still READS as
# pinned. Pinning the installer and running the pinned binary are different
# claims, and pinning the installer only establishes the first.
#
# THE COUPLING IS CHECKED, NOT ASSUMED
#
# grype consumes syft's SBOM and links a specific syft release
# (`grype version` reports it as `Syft Version:`). A mismatched pair does not
# error — grype reads the newer document through an older model and resolves
# fewer packages. So for grype this script also asserts the syft it embeds is
# the syft the manifest pins, which is what makes a one-sided bump impossible
# rather than merely discouraged.
#
# USAGE
#
#   assert-security-tool-versions.sh --tool syft [--tool grype] [--manifest PATH]
#
# --tool is MANDATORY and repeatable. There is no default set, deliberately:
# defaulting to "every tool" would make the script pass in an environment where
# a tool simply is not installed, and defaulting to "whatever is present" would
# make it pass by finding nothing. A caller states what must be verified, and an
# absent tool is a failure rather than a skip — a check that skips itself is
# indistinguishable from a check that passes.

set -euo pipefail

readonly SCRIPT_NAME="assert-security-tool-versions"

# MANIFEST_REL is the manifest's path relative to the repository root. It is the
# single source of truth for every managed tool version.
readonly MANIFEST_REL="projects/golem-tools/manifest/aqua.yaml"

# REGISTRY_OWNER is the aqua package owner both binaries resolve through, so
# `syft` maps to the manifest entry `anchore/syft@<pin>`.
readonly REGISTRY_OWNER="anchore"

die() {
  echo "::error::${SCRIPT_NAME}: $*" >&2
  exit 1
}

usage() {
  cat >&2 <<EOF
usage: ${SCRIPT_NAME}.sh --tool <syft|grype> [--tool ...] [--manifest <path>]

Compares the binary PATH resolves against the version pinned in
${MANIFEST_REL}. --tool is mandatory and may be repeated.
EOF
  exit 2
}

# default_manifest resolves the manifest from this script's own location, so the
# script works from any working directory and needs no environment setup.
default_manifest() {
  local script_dir repo_root
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  repo_root="$(cd "${script_dir}/../.." && pwd)"
  printf '%s/%s' "${repo_root}" "${MANIFEST_REL}"
}

# pin_for prints the version the manifest pins for an aqua package, with any
# leading "v" removed so it can be compared against what the binary reports.
#
# The manifest is parsed with sed rather than yq because this script must run in
# a bare CI step before any toolchain is provisioned; depending on a managed
# tool to verify the managed tools would put the check downstream of the thing
# it is checking.
pin_for() {
  local manifest="$1" tool="$2" raw

  raw="$(sed -n \
    "s|^[[:space:]]*-[[:space:]]*name:[[:space:]]*${REGISTRY_OWNER}/${tool}@\([^[:space:]#]*\).*|\1|p" \
    "${manifest}" | head -n 1)"

  if [ -z "${raw}" ]; then
    die "no ${REGISTRY_OWNER}/${tool} package found in ${manifest}. Either the tool was removed from the manifest, or this parse no longer matches how packages are declared — fix whichever it is rather than deleting the assertion."
  fi

  printf '%s' "${raw#v}"
}

# reported_version prints the version a binary reports.
#
# Both tools print an "Application/Version" block from `<tool> version`. The
# anchor on ^Version: matters: grype's block also contains a "Syft Version:"
# line, and an unanchored match would read the coupled syft version as grype's
# own.
reported_version() {
  local tool="$1" out
  if ! out="$("${tool}" version 2>/dev/null)"; then
    die "\`${tool} version\` failed. The binary on PATH is not a working ${tool}."
  fi
  printf '%s' "$(printf '%s\n' "${out}" | awk '/^Version:/ { print $2; exit }')"
}

# embedded_syft_version prints the syft release a grype binary links, as grype
# itself reports it, with any leading "v" removed.
embedded_syft_version() {
  local out
  out="$(grype version 2>/dev/null || true)"
  printf '%s' "$(printf '%s\n' "${out}" | awk '/^Syft Version:/ { print $3; exit }' | sed 's|^v||')"
}

# assert_coupling fails when grype embeds a syft other than the pinned one.
assert_coupling() {
  local manifest="$1" syft_pin embedded

  syft_pin="$(pin_for "${manifest}" syft)"
  embedded="$(embedded_syft_version)"

  if [ -z "${embedded}" ]; then
    die "grype did not report the syft version it embeds, so the syft/grype coupling could not be verified. Do not treat an unverifiable coupling as a verified one."
  fi

  if [ "${embedded}" != "${syft_pin}" ]; then
    die "grype on PATH embeds syft ${embedded}, but the manifest pins syft ${syft_pin}. These two pins are coupled: grype consumes syft's SBOM, and a grype built against a different syft reads that document through an older model — it resolves fewer packages and reports fewer vulnerabilities WITHOUT erroring. Move both pins together in ${MANIFEST_REL}, or escalate; do not converge one and leave the other."
  fi

  echo "grype embeds syft ${embedded}, matching the pinned syft — coupled pair confirmed"
}

# assert_tool verifies one tool against its manifest pin.
assert_tool() {
  local manifest="$1" tool="$2" expected resolved got

  expected="$(pin_for "${manifest}" "${tool}")"

  if ! resolved="$(command -v "${tool}")"; then
    die "${tool} is not on PATH, so the version pinned in ${MANIFEST_REL} (${expected}) cannot be verified. This step asserts what actually runs; it does not skip when the subject is missing."
  fi

  got="$(reported_version "${tool}")"

  if [ "${got}" != "${expected}" ]; then
    die "expected ${tool} ${expected} on PATH, got '${got}' (resolved to ${resolved}). Either the pinned binary is being shadowed — check PATH ordering against the aqua-managed copy baked into the runner image — or the workflow's installer pin and ${MANIFEST_REL} have drifted apart. Do not fix this by editing whichever number is closest to hand: the manifest decides what the shipped binary and a developer's laptop use, so both sides must move together."
  fi

  echo "${tool} ${got} confirmed on PATH at ${resolved}, matching ${MANIFEST_REL}"

  if [ "${tool}" = "grype" ]; then
    assert_coupling "${manifest}"
  fi
}

main() {
  local manifest="" tools=()

  while [ $# -gt 0 ]; do
    case "$1" in
      --tool)
        [ $# -ge 2 ] || usage
        tools+=("$2")
        shift 2
        ;;
      --manifest)
        [ $# -ge 2 ] || usage
        manifest="$2"
        shift 2
        ;;
      -h | --help) usage ;;
      *) die "unknown argument '$1'" ;;
    esac
  done

  [ ${#tools[@]} -gt 0 ] || usage

  [ -n "${manifest}" ] || manifest="$(default_manifest)"
  [ -f "${manifest}" ] || die "manifest not found at ${manifest}"

  local tool
  for tool in "${tools[@]}"; do
    case "${tool}" in
      syft | grype) assert_tool "${manifest}" "${tool}" ;;
      *) die "unsupported tool '${tool}'. Only the security tooling this repository resolves by bare name is covered; adding another requires a version probe here, not just a new name." ;;
    esac
  done
}

main "$@"
