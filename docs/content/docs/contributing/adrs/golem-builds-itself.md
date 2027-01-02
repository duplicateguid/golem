+++
title = 'Golem Builds Itself'
draft = false
icon = "description"
weight = 60
description = 'The Golem CLI is built by a designated bootstrap copy of itself, never by whatever gol happens to be on PATH.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["build", "bootstrap", "self-hosting"]
+++

## Context

Golem builds Go projects, and Golem is a Go project, so the CLI is built with the CLI
(`gol build go golem`). That raises two questions: which copy of `gol` does the building, and how a
release recovers from a bug in its own builder.

A `gol` resolved through `PATH` is shared by every worktree and session on a machine. Any of them
can overwrite it at any moment, so the compiler would be "whatever installed last". A release
pipeline that is always built by the last release cannot pick up a fix to the builder until the
fix has itself been released.

## Decision

### A designated compiler, never `PATH`

This repository's tasks never resolve the compiler through `PATH`. They use a designated path,
`GOLEM_BOOTSTRAP`, which defaults to `${XDG_DATA_HOME:-~/.local/share}/golem/bootstrap/gol`. There is
no fallback: a missing compiler fails with the command that installs it.

`task bootstrap` is the only thing that writes that path. It downloads the latest release of
`BOOTSTRAP_REPO` over HTTPS, also when an older one is installed. When there is no release, it builds the
compiler from the current checkout with the mise-pinned Go, refusing a dirty tree, and stamps it
with the bare `version.yaml` number. It checks that the new binary runs and installs it by atomic
rename (`mv`), so a build already running keeps the copy it opened.

### Two properties, asserted by task kind

`.github/scripts/assert-bootstrap-compiler.sh` takes a mandatory mode:

- `--designated`: the compiler is a named path that exists and runs. The plugin build tasks
  require this.
- `--released`: the compiler reports a bare `x.y.z`. `build-cli`, the self-hosting build, requires
  this. It checks the shape of a self-report, not provenance.

Which property applies is decided by the kind of task, never by the environment.

### Guards

- `.github/scripts/assert-bootstrap-not-from-path.sh` fails the build if any root task invokes
  `gol` by bare name.
- `build-cli` is `method: none`, so it always runs; `.github/scripts/assert-task-always-runs.sh`
  enforces that.
- `task verify-artifact` ties a built binary to the commit it was built from.
- The Go build image for the CI build and the containerised test tiers is pinned once, in
  `.github/go-build-image/Dockerfile`. The CI build passes it with `--build-image`, so the Go that
  builds the shipped CLI is not whatever the bootstrap has compiled in. A local `task build-cli`
  builds with `--local`, using the host Go toolchain.

### In CI

The release build first compiles a throwaway bootstrap from the commit under test, with plain
`go build` inside the pinned Go build image (`--entrypoint go`, no `-ldflags`), and drives the real
build with it. A fix to the builder therefore takes effect on the commit that lands it. The shipped
binary is still built by `gol build go golem` in the container.

The CI plugin jobs follow the same rule: they run after the CLI build and are driven by the CLI
built from the commit under test, which the `setup-golem` action designates as `GOLEM_BOOTSTRAP`.

## Consequences

- `task bootstrap` runs once per machine, not per worktree. Run it again to move to the latest
  release. Builds never do that themselves, so the compiler cannot change between two commands of one
  verification, and a build needs no network for it. When the lookup fails, an installed compiler
  stays, with a warning.
- No version is pinned, so nothing depends on an old release that the
  [clean-up of old versions](../../golem-own-ci/#old-versions) deletes.
- Without a release, the local bootstrap is built from the current source, so `--released` is met by
  its version string alone and does not break the self-hosting circularity.
- The bootstrap download is not checksum-verified.
- `task dev` and `task replace-cli` still install a `gol` on `PATH` for interactive use, but no
  build reads that copy.
- The `PATH` guard governs only this repository's taskfile. Generated taskfiles call `gol` by name
  by design.

## Alternatives considered

- **Assert what `PATH` holds before building.** Rejected: another session can swap the binary
  between the check and the build.
- **A copy per worktree.** Rejected: N compilers that drift apart.
- **Build the local bootstrap from the working tree, as CI does.** Rejected for local validation:
  the instrument and the specimen would be the same code.
- **Pin one release.** Rejected: nobody raised the pin, so machines kept building with the release
  they were set up with.
