#!/bin/bash
set -euo pipefail

# ── Privilege-dropping entrypoint for the golem build images ────────────────
#
# Shared by every containers/build-<lang> image; the root taskfile's
# stage-artifacts-build-<lang> tasks copy this file into each build context.
# It detects the UID/GID that owns the mounted build directory, remaps the
# image's nonroot user to match, then drops privileges before exec'ing the
# build command, so files written into the mount belong to the caller.
#
# Configuration (via Dockerfile ENV):
#   ENTRYPOINT_BUILD_CMD  build command to exec (default: /app/build.sh)
#   ENTRYPOINT_WORKDIR    default build directory (default: /home/build)
#   ENTRYPOINT_CACHE_DIRS space-separated cache dirs handed to the build user
#
# The workdir can be overridden at run time with --workdir <path>. The flag is
# left in the argv passed to the build command, whose own parser may use it.
#
# Security notes: this runs as root. Every caller argument reaches the build
# command as exactly one argv element: it is never evaluated here, and on the
# su path it is re-quoted with printf %q. Only a numeric UID/GID read from the
# mount is ever written to /etc/passwd or /etc/group, and only the nonroot
# entry is rewritten; a workdir owned by root keeps the build running as root
# (the rootless-container case, where container root is the calling user).
# A non-root owner with group 0 keeps the build user's own group, so the build
# never gains the root group.

readonly BUILD_USER="nonroot"
readonly BUILD_HOME="/tmp"
readonly WORKDIR_FLAG="--workdir"
readonly NUMERIC_ID='^[0-9]+$'

BUILD_CMD="${ENTRYPOINT_BUILD_CMD:-/app/build.sh}"
BUILD_WORKDIR="${ENTRYPOINT_WORKDIR:-/home/build}"

die() {
    local line
    for line in "$@"; do
        printf '%s\n' "${line}" >&2
    done
    exit 1
}

# resolve_workdir prints the --workdir value when one is given, else the
# configured default.
resolve_workdir() {
    local workdir="${BUILD_WORKDIR}"
    while [ "$#" -gt 0 ]; do
        if [ "$1" = "${WORKDIR_FLAG}" ] && [ "$#" -gt 1 ]; then
            workdir="$2"
            break
        fi
        shift
    done
    printf '%s\n' "${workdir}"
}

# hand_over_cache_dirs gives each existing cache directory to uid:gid.
hand_over_cache_dirs() {
    local uid="$1" gid="$2" cache_dir
    # Word splitting is the documented contract of ENTRYPOINT_CACHE_DIRS.
    # shellcheck disable=SC2086
    for cache_dir in ${ENTRYPOINT_CACHE_DIRS:-}; do
        [ -d "${cache_dir}" ] || continue
        if [ "$(stat -c '%u:%g' "${cache_dir}")" != "${uid}:${gid}" ]; then
            chown "${uid}:${gid}" "${cache_dir}" 2>/dev/null || true
        fi
    done
}

# remap_build_user points the nonroot user and group at uid:gid with a
# writable home, and makes that home writable.
remap_build_user() {
    local uid="$1" gid="$2"
    sed -i "s/^${BUILD_USER}:x:[0-9]*:/${BUILD_USER}:x:${gid}:/" /etc/group 2>/dev/null || true
    sed -i "s|^${BUILD_USER}:x:[0-9]*:[0-9]*:[^:]*:[^:]*:|${BUILD_USER}:x:${uid}:${gid}:${BUILD_USER}:${BUILD_HOME}:|" \
        /etc/passwd 2>/dev/null || true
    # dotnet copies intermediate build output through /tmp.
    chown "${uid}:${gid}" "${BUILD_HOME}" 2>/dev/null || true
}

require_build_user() {
    grep -q "^${BUILD_USER}:" /etc/passwd ||
        die "ERROR: user '${BUILD_USER}' is missing from /etc/passwd; cannot drop privileges."
}

# run_as_root_caller handles the container-started-as-root case.
run_as_root_caller() {
    local uid gid cmd arg
    uid="$(stat -c '%u' "${BUILD_WORKDIR}")"
    gid="$(stat -c '%g' "${BUILD_WORKDIR}")"
    [[ "${uid}" =~ ${NUMERIC_ID} && "${gid}" =~ ${NUMERIC_ID} ]] ||
        die "ERROR: could not read the owner of '${BUILD_WORKDIR}'."

    if [ "${uid}" = "0" ]; then
        export HOME="${BUILD_HOME}" USER=root
        exec "${BUILD_CMD}" "$@"
    fi

    require_build_user
    if [ "${gid}" = "0" ]; then
        gid="$(id -g "${BUILD_USER}")"
    fi

    hand_over_cache_dirs "${uid}" "${gid}"
    remap_build_user "${uid}" "${gid}"

    if command -v su >/dev/null 2>&1; then
        cmd="export USER=${BUILD_USER}; exec $(printf '%q' "${BUILD_CMD}")"
        for arg in "$@"; do
            cmd+=" $(printf '%q' "${arg}")"
        done
        exec su -s /bin/bash "${BUILD_USER}" -c "${cmd}"
    fi

    # No su in the image: build as root rather than not at all.
    export HOME="${BUILD_HOME}" USER=root
    exec "${BUILD_CMD}" "$@"
}

main() {
    BUILD_WORKDIR="$(resolve_workdir "$@")"

    if [ ! -d "${BUILD_WORKDIR}" ]; then
        die "ERROR: Build directory '${BUILD_WORKDIR}' does not exist." \
            "Ensure the source directory is mounted correctly:" \
            "  docker run -v \$(pwd):${BUILD_WORKDIR} <image> ..."
    fi

    if [ "$(id -u)" = "0" ]; then
        run_as_root_caller "$@"
    fi

    # Non-root (the caller passed --user): needs a writable workdir.
    if [ -w "${BUILD_WORKDIR}" ]; then
        export HOME="${BUILD_HOME}"
        export USER="${USER:-$(id -un 2>/dev/null || echo "${BUILD_USER}")}"
        exec "${BUILD_CMD}" "$@"
    fi

    die "ERROR: Build directory '${BUILD_WORKDIR}' is not writable by user '$(id -un 2>/dev/null || id -u)' (UID $(id -u))." \
        "" \
        "When mounting host directories, pass your host UID/GID:" \
        "  docker run --user \$(id -u):\$(id -g) -v \$(pwd):${BUILD_WORKDIR} <image> ..."
}

main "$@"
