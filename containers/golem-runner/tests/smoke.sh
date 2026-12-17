#!/usr/bin/env bash
#
# golem-runner-smoke — container smoke test for the golem-runner image.
#
# Verifies that aqua and the pinned toolchain
# (mandatory and optional) are baked into the image and resolve, as a NON-ROOT user, with NO
# network access — and, for a publishable image, that `gol preflight --check`
# itself passes, i.e. that Golem's preflight finds everything present and does
# nothing. Mirrors the bin -> aqua container smoke pattern from
# duplicateguid/linux-workstation-docs (scripts/test/wsl-container-smoke.sh).
#
# Usage (--entrypoint is required: the image's entrypoint is bash, which would
# only source this script, run nothing and exit 0):
#   # against a published/candidate image, as a non-root user:
#   docker run --rm --user 65532:65532 --entrypoint golem-runner-smoke <image>
#
#   # assert mintaka regardless of what the image claims to be (CI gate):
#   docker run --rm --user 65532:65532 --entrypoint golem-runner-smoke <image> --require-mintaka
#
#   # fail, rather than degrade to an online run, when commands cannot be run
#   # without network — neither the unshare sandbox is available nor is the
#   # container already offline (docker run --network=none):
#   docker run --rm --user 65532:65532 --entrypoint golem-runner-smoke <image> --require-offline
#
#   # build-time self-check (invoked from the Dockerfile as USER 65532):
#   golem-runner-smoke --build
#
#   # only the default config directory check (check 8); the Dockerfile runs
#   # this as root, the user the entrypoint runs as:
#   golem-runner-smoke --config-dir-only
#
# Exit codes: 0 = all good; non-zero = a required tool/PATH/permission problem
# (the caller — CI or the image build — should treat this as a publication gate).
set -euo pipefail

# ── expected mandatory toolchain ─────────────────────────────────────────────
# The PUBLIC required-tier commands (tagged `required` and NOT `private` in the
# toolchain manifest) MUST be baked into every image. They are NOT listed here:
# they are derived at run time from `gol preflight --list-mandatory` (see
# load_mandatory_cmds), i.e. from the requirement table compiled into the very
# golem binary this image ships (internal/preflight/toolreq), named by binary
# (task, syft, ...). A hand-kept copy could only drift from the gate it is meant
# to vouch for. A repo guard keeps that table's binaries identical to the
# manifest's required tier, and every pin at or above the table's minimum.
MANDATORY_PUBLIC_CMDS=()
# MANDATORY_RANGES maps each listed binary to the version range core supports
# (e.g. ">=1.46.0"), for the report.
declare -A MANDATORY_RANGES=()

# The PUBLIC optional-tier commands: baked too, though core does not check them,
# so the CLI cannot list them. A repo guard
# (tests/integration/runner_smoke_test.go) keeps this list identical to the
# manifest's `optional`, non-`private` packages.
OPTIONAL_PUBLIC_CMDS=(docker helm kubectl jq yq gh hauler)

# The private, token-gated mandatory command.
#
# It is REQUIRED whenever the image claims to be a published image. That claim
# is read from /opt/aqua/.image-mode, which the Dockerfile writes from its
# IMAGE_MODE arg BEFORE attempting the bake — deliberately not from the
# .mintaka-baked success marker.
#
# The distinction is the whole point of this block. This check used to run only
# `if [ -f "$MINTAKA_MARKER" ]`, i.e. it required mintaka only when mintaka had
# already been proven present. Gating an assertion on the very condition that
# can fail makes it unfalsifiable: a published image with no mintaka reported
# SMOKE TEST PASSED, shipped, and 403'd in every consumer pipeline. The marker
# is still checked — but as an additional assertion in published mode, never as
# the thing that decides whether to assert.
MINTAKA_CMD=mintaka
MINTAKA_MARKER=/opt/aqua/.mintaka-baked
IMAGE_MODE_FILE=/opt/aqua/.image-mode
PUBLISHED_MODE=published

BUILD_MODE=false
ALLOW_ROOT=false
REQUIRE_MINTAKA=false
REQUIRE_OFFLINE=false
CONFIG_DIR_ONLY=false
for arg in "$@"; do
  case "$arg" in
    --build) BUILD_MODE=true ;;
    --allow-root) ALLOW_ROOT=true ;;
    --require-mintaka) REQUIRE_MINTAKA=true ;;
    --require-offline) REQUIRE_OFFLINE=true ;;
    --config-dir-only) CONFIG_DIR_ONLY=true ;;
    *) echo "unknown argument: $arg" >&2; exit 2 ;;
  esac
done

fail() { echo "  ✗ $*" >&2; failures=$((failures + 1)); }
ok()   { echo "  ✓ $*"; }

failures=0
AQUA_ROOT_DIR="${AQUA_ROOT_DIR:-/opt/aqua}"

# golem runs against a throwaway config dir with auto-update off, so the smoke
# test neither reads nor writes a real config and never swaps in a newer CLI
# mid-test. Created in main, removed on exit.
SMOKE_CONFIG_DIR=""
golem_isolated() {
  GOLEM_CONFIG_DIR="$SMOKE_CONFIG_DIR" gol "$@"
}

setup_golem_config() {
  SMOKE_CONFIG_DIR="$(mktemp -d)"
  trap 'rm -rf "$SMOKE_CONFIG_DIR"' EXIT
  printf 'auto-update: false\n' > "$SMOKE_CONFIG_DIR/config.yaml"
}

# load_mandatory_cmds fills MANDATORY_PUBLIC_CMDS (and MANDATORY_RANGES) from the
# CLI. Each line of `gol preflight --list-mandatory` is
# `<binary>\t<range>\t<public|private>`, where <range> is the version range core
# supports, e.g. `>=1.46.0`. A CLI that cannot list the tier, or lists no
# public tool, is a failure: an empty list would make check 4 pass vacuously.
load_mandatory_cmds() {
  local listing bin range visibility
  if ! listing="$(golem_isolated preflight --list-mandatory 2>/dev/null)"; then
    fail "gol preflight --list-mandatory failed: cannot derive the mandatory toolchain"
    return 0
  fi
  while IFS=$'\t' read -r bin range visibility; do
    [ -n "$bin" ] || continue
    MANDATORY_RANGES["$bin"]="$range"
    if [ "$visibility" = public ]; then
      MANDATORY_PUBLIC_CMDS+=("$bin")
    fi
  done <<< "$listing"
  if [ "${#MANDATORY_PUBLIC_CMDS[@]}" -eq 0 ]; then
    fail "gol preflight --list-mandatory listed no public mandatory tool"
  fi
}

# ── 1. non-root ──────────────────────────────────────────────────────────────
# The image must be usable as a non-root user. The build-time self-check
# runs as USER 65532; CI must invoke this with --user <non-root>.
check_non_root() {
  echo "[1/10] running as a non-root user"
  if [ "$(id -u)" -eq 0 ]; then
    if [ "$ALLOW_ROOT" = true ]; then
      ok "root (allowed via --allow-root; debugging only)"
    else
      fail "running as root; run with --user <non-root uid> (e.g. --user 65532:65532)"
    fi
  else
    ok "uid=$(id -u)"
  fi
}

# ── 2. aqua present ──────────────────────────────────────────────────────────
check_aqua() {
  echo "[2/10] aqua on PATH"
  local p
  if p="$(command -v aqua 2>/dev/null)" && aqua --version >/dev/null 2>&1; then
    ok "aqua at $p ($(aqua --version 2>/dev/null | head -n1))"
  else
    fail "aqua not found or not runnable on PATH"
  fi
}

# ── 3. baked manifest present ────────────────────────────────────────────────
check_manifest() {
  echo "[3/10] baked aqua manifest present"
  local cfg="${AQUA_GLOBAL_CONFIG:-/opt/aqua/config/aqua.yaml}"
  local reg="${cfg%/*}/registry.yaml"
  if [ -s "$cfg" ]; then ok "aqua.yaml at $cfg"; else fail "missing/empty aqua.yaml at $cfg"; fi
  if [ -s "$reg" ]; then ok "registry.yaml at $reg"; else fail "missing/empty registry.yaml at $reg"; fi
}

# resolve_one asserts a single command resolves through aqua's bin dir and that
# aqua points it at an executable, pinned binary. The optional second argument is
# the range core supports for it, shown in the report. Returns non-zero on any
# problem.
resolve_one() {
  local cmd="$1" range="${2:-}" resolved pinned
  resolved="$(command -v "$cmd" 2>/dev/null || true)"
  if [ -z "$resolved" ]; then
    fail "$cmd: not on PATH"
    return 1
  fi
  case "$resolved" in
    "$AQUA_ROOT_DIR"/bin/*) : ;;
    *) fail "$cmd: resolves to $resolved, not aqua ($AQUA_ROOT_DIR/bin)"; return 1 ;;
  esac
  pinned="$(aqua which "$cmd" 2>/dev/null || true)"
  if [ -z "$pinned" ] || [ ! -x "$pinned" ]; then
    fail "$cmd: aqua which did not resolve an executable pinned binary (got '${pinned:-}')"
    return 1
  fi
  if [ -n "$range" ]; then
    ok "$cmd -> $pinned (core range $range)"
  else
    ok "$cmd -> $pinned"
  fi
  return 0
}

# ── 4. mandatory public tools ────────────────────────────────────────────────
check_public_tools() {
  echo "[4/10] mandatory toolchain baked and pinned"
  load_mandatory_cmds
  echo "  derived from gol preflight --list-mandatory: ${MANDATORY_PUBLIC_CMDS[*]:-<none>}"
  local cmd
  for cmd in "${MANDATORY_PUBLIC_CMDS[@]}"; do
    resolve_one "$cmd" "${MANDATORY_RANGES[$cmd]:-}" || true
  done
}

# ── optional public tools ────────────────────────────────────────────────────
check_optional_tools() {
  echo "[4b/10] optional toolchain baked and pinned"
  local cmd
  for cmd in "${OPTIONAL_PUBLIC_CMDS[@]}"; do
    resolve_one "$cmd" || true
  done
}

# ── 5. mintaka (private, required for published images) ──────────────────────
# image_mode reports what the image claims to be. Written by the Dockerfile
# before the bake is attempted, so it cannot be falsified by a failed bake.
image_mode() {
  if [ -r "$IMAGE_MODE_FILE" ]; then
    tr -d '[:space:]' < "$IMAGE_MODE_FILE"
  else
    echo unknown
  fi
}

mintaka_required() {
  if [ "$REQUIRE_MINTAKA" = true ]; then
    return 0
  fi
  if [ "$(image_mode)" = "$PUBLISHED_MODE" ]; then
    return 0
  fi
  return 1
}

check_mintaka() {
  echo "[5/10] private mandatory tool (mintaka)"
  local mode reason
  mode="$(image_mode)"

  if ! mintaka_required; then
    ok "image mode '$mode': mintaka not required — skipped (this image is NOT publishable)"
    return 0
  fi
  if [ "$mode" = "$PUBLISHED_MODE" ]; then
    reason="image mode '$mode'"
  else
    reason="--require-mintaka (image mode '$mode')"
  fi
  echo "  $reason: mintaka is REQUIRED"

  if [ ! -f "$MINTAKA_MARKER" ]; then
    fail "bake marker $MINTAKA_MARKER absent: the private tool was never baked into this image"
  fi
  resolve_one "$MINTAKA_CMD" "${MANDATORY_RANGES[$MINTAKA_CMD]:-}" || true

  # Resolving is NOT enough. Every tool here is the same aqua-proxy shim, so
  # `command -v mintaka` succeeds whether or not its payload was ever
  # downloaded; the shim then installs it over the network on first use, which
  # in CI is an unauthenticated call to a private repo that 403s. Requiring it
  # to RUN — with no network — is the assertion that distinguishes a baked
  # payload from a shim that will phone home.
  #
  # The success line must name the mode that actually ran. Without the
  # sandbox the command runs WITH network, so success there proves only that
  # mintaka runs — a shim that installs itself over the network passes too.
  if ! run_offline "$MINTAKA_CMD" --version; then
    fail "mintaka did not run offline: its aqua payload is missing, so it would attempt a network install at runtime"
  elif ran_offline; then
    ok "mintaka runs offline (payload baked, no runtime install)"
  elif [ "$REQUIRE_OFFLINE" = true ]; then
    fail "mintaka ran, but with network: no offline sandbox (unshare) and the network is present, and --require-offline was given — a baked payload was not proven"
  else
    ok "mintaka runs (offline sandbox unavailable — not proof of a baked payload; marker and build-time payload check still enforced)"
  fi
}

# ── 6. offline + golem ──────────────────────────────────────────────────────
# offline_available reports whether commands can be run in a network namespace
# with no connectivity. Unavailable on hosts without unshare or unprivileged
# user namespaces.
offline_available() {
  command -v unshare >/dev/null 2>&1 && unshare -rn true >/dev/null 2>&1
}

# network_absent reports whether this process already has no network beyond
# loopback — e.g. `docker run --network=none`, where Docker's default seccomp
# profile also typically denies unshare. A plain run there is as offline as the
# sandbox, so it must not be reported as the weaker fallback.
#
# Every interface other than lo must be operationally down: a kernel with the
# ipip/sit/ip6_tunnel modules loaded adds placeholder tunnel devices (tunl0,
# sit0, ip6tnl0) to every new namespace, down and unaddressed. It errs towards
# "network present": lo must be visible, and an interface whose state cannot be
# read counts as up.
SYS_NET_DIR=/sys/class/net
network_absent() {
  local iface state saw_lo=false
  for iface in "$SYS_NET_DIR"/*; do
    [ -e "$iface" ] || continue
    if [ "${iface##*/}" = lo ]; then
      saw_lo=true
      continue
    fi
    state="$(cat "$iface/operstate" 2>/dev/null)" || return 1
    [ "$state" = down ] || return 1
  done
  [ "$saw_lo" = true ]
}

# run_offline runs a command with NO network — in the unshare sandbox, or
# directly when the process has no network anyway — and falls back to running
# it normally otherwise. The fallback keeps the assertion meaningful (the
# command must still succeed) but it is a WEAKER assertion: callers must check
# ran_offline and word their result to match, never claim "offline" for a
# fallback run. OFFLINE_MODE records which of sandbox, isolated or
# fallback ran.
OFFLINE_MODE=
run_offline() {
  if offline_available; then
    OFFLINE_MODE=sandbox
    unshare -rn env PATH="$PATH" \
      AQUA_ROOT_DIR="$AQUA_ROOT_DIR" \
      AQUA_GLOBAL_CONFIG="${AQUA_GLOBAL_CONFIG:-}" \
      AQUA_POLICY_CONFIG="${AQUA_POLICY_CONFIG:-}" \
      "$@" >/dev/null 2>&1
  elif network_absent; then
    OFFLINE_MODE=isolated
    "$@" >/dev/null 2>&1
  else
    OFFLINE_MODE=fallback
    "$@" >/dev/null 2>&1
  fi
}

# ran_offline reports whether the last run_offline call actually had no network.
ran_offline() {
  [ "$OFFLINE_MODE" = sandbox ] || [ "$OFFLINE_MODE" = isolated ]
}

# Prove the baked tools resolve with NO network, and that the golem CLI runs.
check_offline_and_golem() {
  echo "[6/10] offline resolution + golem CLI"
  if ! offline_available && ! network_absent; then
    if [ "$REQUIRE_OFFLINE" = true ]; then
      fail "offline sandbox unavailable (unshare), network present, and --require-offline was given: offline resolution was not checked"
    else
      ok "offline sandbox unavailable (unshare) and network present; offline resolution NOT checked — pass --require-offline to make this a failure"
    fi
  elif run_offline aqua which task; then
    ok "task resolves with no network"
  else
    fail "task did not resolve offline (network dependency baked in?)"
  fi

  # `gol --version` is handled before any command runs, so it triggers no
  # preflight/network; it just proves the CLI is present and runnable. It still
  # resolves and reads a config dir, so it runs isolated: the build user's
  # configuration must not decide the result.
  if command -v gol >/dev/null 2>&1 && golem_isolated --version >/dev/null 2>&1; then
    ok "golem runnable ($(golem_isolated --version 2>/dev/null | head -n1))"
  else
    fail "golem not found or not runnable on PATH"
  fi
}

# ── 7. the preflight gate itself ─────────────────────────────────────────────
# Checks 4 and 5 prove each tool resolves; this proves the thing consumers run
# agrees: `gol preflight --check` verifies the WHOLE required tier against
# the version ranges this CLI supports, exactly as the CLI's gate does. It covers mintaka too, so it
# can only pass on an image that carries mintaka — the same condition as check 5.
check_golem_preflight() {
  echo "[7/10] gol preflight --check"
  local out
  if ! mintaka_required; then
    ok "image mode '$(image_mode)': skipped — the full tier includes mintaka, which this non-publishable image lacks"
    return 0
  fi
  if out="$(golem_isolated preflight --check 2>&1)"; then
    ok "gol preflight --check passed"
  else
    fail "gol preflight --check failed:"
    printf '%s\n' "$out" | sed 's/^/      /' >&2
  fi
}

# ── 8. default config directory ──────────────────────────────────────────────
# The image exports XDG_CONFIG_HOME=/opt/config, so with no --config or
# GOLEM_CONFIG_DIR Golem selects /opt/config/golem. /opt/config is baked
# root-owned 0755 and /opt/config/golem is NOT baked (its config.yaml can hold
# cluster credentials, so it must never be world-writable): the root entrypoint
# creates it on first use, and a non-root user cannot, so Golem falls back to
# ~/.config/golem with a warning.
#
# Each run gets a throwaway HOME, and a config dir the run created is removed,
# so the build-time self-check leaves nothing behind in the image.
IMAGE_XDG_CONFIG_HOME=/opt/config
IMAGE_CONFIG_PARENT_OWNER_MODE="0 755"
GOLEM_CONFIG_SUBDIR=golem
GOLEM_CONFIG_FILE=config.yaml

# current_uid and owner_mode are separate functions so the integration tests
# can stand in for root and for a root-owned directory.
current_uid() { id -u; }
owner_mode() { stat -c '%u %a' "$1"; }

# dir_writable reports whether a file can be created in dir.
dir_writable() {
  local probe
  probe="$(mktemp "$1/.smoke-probe.XXXXXX" 2>/dev/null)" || return 1
  rm -f "$probe"
}

# run_default_golem runs golem with no config-dir override and HOME set to $1.
# Only a command that writes the config creates its directory, so this is
# `config edit` with an editor that changes nothing. The GitHub tokens are
# dropped so that the command's auto-update check cannot reach a release.
run_default_golem() {
  (
    unset GOLEM_CONFIG_DIR GH_TOKEN GITHUB_TOKEN
    HOME="$1" EDITOR=true gol --skip-preflight config edit </dev/null 2>&1
  )
}

check_config_parent() {
  local got
  got="$(owner_mode "$1" 2>/dev/null || echo missing)"
  if [ "$got" = "$IMAGE_CONFIG_PARENT_OWNER_MODE" ]; then
    ok "$1 is root-owned, mode 755"
  else
    fail "$1 is '$got' (uid mode), want '$IMAGE_CONFIG_PARENT_OWNER_MODE': bake it root-owned 0755"
  fi
}

# assert_root_config_dir: as root, the image dir is selected and writable, and
# the HOME fallback is untouched.
assert_root_config_dir() {
  local image_dir="$1" fallback="$2"
  if [ -f "$image_dir/$GOLEM_CONFIG_FILE" ] && dir_writable "$image_dir"; then
    ok "root: golem selected $image_dir and it is writable"
  else
    fail "root: golem did not create a writable $image_dir/$GOLEM_CONFIG_FILE"
  fi
  if [ -e "$fallback" ]; then
    fail "root: golem fell back to $fallback instead of $image_dir"
  fi
}

# assert_nonroot_config_dir: as a non-root user, the root-owned parent stops
# Golem creating the image dir, so it falls back to ~/.config/golem.
assert_nonroot_config_dir() {
  local image_dir="$1" fallback="$2"
  if [ -f "$fallback/$GOLEM_CONFIG_FILE" ]; then
    ok "uid $(current_uid): golem fell back to ~/.config/golem"
  else
    fail "uid $(current_uid): golem did not fall back to ~/.config/golem ($fallback)"
  fi
  if [ -e "$image_dir" ]; then
    fail "uid $(current_uid): golem created $image_dir as a non-root user"
  fi
}

check_default_config_dir() {
  echo "[8/10] default config directory (no --config)"
  local xdg="${XDG_CONFIG_HOME:-}"
  if [ "$xdg" != "$IMAGE_XDG_CONFIG_HOME" ]; then
    fail "XDG_CONFIG_HOME is '$xdg', want '$IMAGE_XDG_CONFIG_HOME'"
    return 0
  fi
  check_config_parent "$xdg"

  local image_dir="$xdg/$GOLEM_CONFIG_SUBDIR" home out
  if [ -e "$image_dir" ]; then
    fail "$image_dir exists in the image: it must never be baked (its config.yaml can hold credentials)"
    return 0
  fi
  home="$(mktemp -d)"
  if out="$(run_default_golem "$home")"; then
    if [ "$(current_uid)" -eq 0 ]; then
      assert_root_config_dir "$image_dir" "$home/.config/$GOLEM_CONFIG_SUBDIR"
    else
      assert_nonroot_config_dir "$image_dir" "$home/.config/$GOLEM_CONFIG_SUBDIR"
    fi
  else
    fail "golem failed with its default config dir:"
    printf '%s\n' "$out" | sed 's/^/      /' >&2
  fi
  rm -rf "$home"
  # busybox rm fails with ENOTDIR when the parent is not a directory
  if [ -d "$image_dir" ]; then
    rm -rf "$image_dir"
  fi
}

# ── 9. aqua shims are quiet ──────────────────────────────────────────────────
# /opt/aqua is root-owned and only a+rX, so a non-root user's aqua shim could not
# write its "last used" timestamp and printed `WRN update the last used datetime
# ... permission denied` to stderr on every run. The Dockerfile sets
# AQUA_DISABLE_TRACKING=true; this proves it holds for the invoking user, because
# a warning there breaks any caller capturing `2>&1` (e.g. a test comparing jq's
# output). jq is aqua-pinned, so it goes through a shim like every baked tool.
# The same warning also came from aqua rewriting its registry cache, so every
# baked public command is resolved with `aqua which` too: that lookup is what each
# shim run performs first. Only stderr is captured: stdout is not under test.
check_aqua_quiet() {
  echo "[9/10] aqua-pinned tools print nothing to stderr"
  local err cmd
  if ! err="$(jq --version 2>&1 >/dev/null)"; then
    fail "jq --version failed as uid $(current_uid): ${err:-no output}"
  elif [ -n "$err" ]; then
    fail "jq --version wrote to stderr as uid $(current_uid) (AQUA_DISABLE_TRACKING unset or aqua < v2.63.0?):"
    printf '%s\n' "$err" | sed 's/^/      /' >&2
  else
    ok "jq --version: stderr is empty as uid $(current_uid)"
  fi
  [ "${#MANDATORY_PUBLIC_CMDS[@]}" -gt 0 ] || load_mandatory_cmds
  for cmd in "${MANDATORY_PUBLIC_CMDS[@]}" "${OPTIONAL_PUBLIC_CMDS[@]}"; do
    if ! err="$(aqua which "$cmd" 2>&1 >/dev/null)"; then
      fail "aqua which $cmd failed as uid $(current_uid): ${err:-no output}"
    elif [ -n "$err" ]; then
      fail "aqua which $cmd wrote to stderr as uid $(current_uid) (AQUA_DISABLE_TRACKING unset, or the registry cache is not warm: a manifest entry using a registry alias instead of the canonical package name makes aqua rewrite it):"
      printf '%s\n' "$err" | sed 's/^/      /' >&2
    else
      ok "aqua which $cmd: stderr is empty as uid $(current_uid)"
    fi
  done
}

# ── 10. CI script tools ──────────────────────────────────────────────────────
# Repo taskfile targets run by `gol build projects` rely on ssh-keygen and GNU
# coreutils, and CI installs nothing at runtime. BusyBox `timeout` rejects GNU options such as
# --kill-after, so the check proves GNU timeout is what resolves, not merely that
# some `timeout` exists. The Dockerfile asserts the same at build time.
check_ssh_keygen() {
  local dir
  if ! command -v ssh-keygen >/dev/null 2>&1; then
    fail "ssh-keygen: not on PATH"
    return 0
  fi
  dir="$(mktemp -d)"
  if ssh-keygen -q -t ed25519 -N '' -f "$dir/k" >/dev/null 2>&1 && [ -s "$dir/k.pub" ]; then
    ok "ssh-keygen generated an ed25519 key"
  else
    fail "ssh-keygen: could not generate an ed25519 key"
  fi
  rm -rf "$dir"
}

check_gnu_timeout() {
  local version
  if ! command -v timeout >/dev/null 2>&1; then
    fail "timeout: not on PATH"
    return 0
  fi
  if timeout --kill-after=1 1 true >/dev/null 2>&1; then
    ok "timeout --kill-after is accepted"
  else
    fail "timeout --kill-after=1 1 true failed: BusyBox timeout instead of GNU coreutils?"
  fi
  version="$(timeout --version 2>&1 || true)"
  case "$version" in
    *GNU*) ok "timeout is GNU coreutils" ;;
    *) fail "timeout is not GNU coreutils (--version: ${version:-no output})" ;;
  esac
}

check_toolchain_parity() {
  echo "[10/10] ssh-keygen and GNU coreutils"
  check_ssh_keygen
  check_gnu_timeout
}

# ── semgrep ──────────────────────────────────────────────────────────────────
# semgrep creates its log directory on every run, --version included, and fails
# as a non-root user unless the image points it somewhere writable. A directory
# this check created is removed, so the build-time run does not bake it into the
# image owned by the build uid.
check_semgrep() {
  echo "semgrep runs as the invoking user"
  local log="${SEMGREP_LOG_FILE:-}" created="" out
  [ -z "$log" ] || [ -e "${log%/*}" ] || created="${log%/*}"
  if out="$(semgrep --version 2>&1)"; then
    ok "semgrep --version passed as uid $(current_uid)"
  else
    fail "semgrep --version failed as uid $(current_uid):"
    printf '%s\n' "$out" | sed 's/^/      /' >&2
  fi
  [ -z "$created" ] || rm -rf "$created"
}

main() {
  if [ "$CONFIG_DIR_ONLY" = true ]; then
    echo "== golem-runner smoke test (default config directory only) =="
    check_default_config_dir
    report
    return
  fi
  if [ "$BUILD_MODE" = true ]; then
    echo "== golem-runner smoke test (build-time self-check) =="
  else
    echo "== golem-runner smoke test =="
  fi
  echo "image mode: $(image_mode)"
  setup_golem_config
  check_non_root
  check_aqua
  check_manifest
  check_public_tools
  check_optional_tools
  check_mintaka
  check_offline_and_golem
  check_golem_preflight
  check_default_config_dir
  check_aqua_quiet
  check_toolchain_parity
  check_semgrep
  report
}

report() {
  echo
  if [ "$failures" -eq 0 ]; then
    echo "SMOKE TEST PASSED"
    return 0
  fi
  echo "SMOKE TEST FAILED: $failures problem(s) — the runner image is broken or out of date; rebuild it." >&2
  return 1
}

# Sourcing (rather than executing) this file defines the checks without running
# them, which is how the integration tests drive individual checks.
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  main
fi
