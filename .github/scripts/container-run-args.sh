#!/usr/bin/env bash
# Usage: container-run-args.sh <repo root>
#
# Prints the host-dependent `docker run` flags the integration:run task passes
# to both of its containers.
#
# Engine detection mirrors builder.detectRootlessPodman: anything whose
# `docker --version` does not start with "Docker version " is asked whether it
# is rootless. Matching "podman " instead misses Podman installed as a `docker`
# symlink, which names itself after argv[0] ("docker version X").
set -u

root="${1:?usage: container-run-args.sh <repo root>}"

# `go test -race` outgrows Podman's default limit of 2048 pids
# ("newosproc errno 11"). Docker sets no limit by default.
args="--pids-limit=-1"

# Rootless Podman maps the host user to container uid 0, so under --user the
# mounts look foreign-owned: git reports "dubious ownership" and /app is not
# writable. Docker and rootful Podman have no such mode.
version="$(docker --version 2>/dev/null)" || version=""
case "$version" in
  "Docker version "* | "") ;;
  *)
    rootless="$(docker info --format '{{.Host.Security.Rootless}}' 2>/dev/null)" || rootless=""
    [ "$rootless" = true ] && args="$args --userns=keep-id"
    ;;
esac

# A worktree's .git is a file naming a directory inside the main checkout,
# which git can only follow if that is mounted as well.
git_dir="$(git -C "$root" rev-parse --path-format=absolute --git-dir 2>/dev/null)" || git_dir=""
common_dir="$(git -C "$root" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || common_dir=""
if [ "$git_dir" != "$common_dir" ]; then
  args="$args --mount \"type=bind,src=$common_dir,dst=$common_dir,readonly\""
fi
printf '%s' "$args"
