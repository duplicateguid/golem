+++
title = 'Versioning Is Delegated to the semver Plugin'
draft = false
icon = "description"
weight = 80
description = 'Golem computes no repository version; it consumes the validated output of the semver plugin.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["versioning", "plugins"]
+++

## Context

A repository's version is derived from its `version.yaml` and its git tags.
That logic is needed by more than this CLI: generated taskfiles, scripts and
other tools all need the same answer, and the logic has its own release
cadence and its own tests. Copies of it in each consumer would drift.

Golem still needs the version for its own work. Publishing in particular has to
know whether a build is a release or a prerelease, and a wrong answer pushes
the wrong floating tags.

## Decision

- **Golem computes no repository version.** The `semver` plugin, `golem-semver`
  (`duplicateguid/golem-plugins`, released on its own version line with tags
  `projects/golem-semver/v<version>`), owns version
  resolution from `version.yaml` and git tags, together with its own
  conflict-resolution and bump commands. It is a plugin rather than a core
  package so that it can be used and released without Golem's release line.
- **Golem consumes the plugin's `repo-version --json` as a subprocess**
  (`internal/semverplugin`). The installed plugin's binary is run directly from
  the plugin directory, never looked up on `PATH`. The payload is validated
  before it is used. `is_release` is decoded as a pointer, so a missing field is
  an error rather than silently meaning "prerelease". `IsRelease` selects
  release versus prerelease publishing (see
  [Publishing Is Images Only](../publishing-is-images-only/)).
- **`gol repo-version` is a transparent pass-through.** Golem removes its own
  global flags and forwards every other argument verbatim, streams stderr live,
  propagates the plugin's exit code, and on a failure prints one trailing line
  naming golem-semver as its source. With `--json`, stdout is buffered and
  validated with the same rules as above before anything is printed, so a
  malformed payload never reaches a consumer.
- **The preflight requires the plugin.** A command that resolves a version stops
  with an install hint when no usable plugin is installed. The CLI is built
  against one plugin major (`semverplugin.CompatibleMajor`), read from the
  installed manifest: a different major warns locally and fails in CI.

## Consequences

- One implementation of version logic instead of copies in scripts, and a
  contract validated at the point where Golem produces it protects every
  consumer of `gol repo-version --json`, including consumers outside this
  repository that cannot be enumerated.
- Every resolution costs a subprocess.
- A machine or pipeline needs the plugin before it can version anything,
  including when it builds another plugin from source. golem-semver's own build
  hook therefore calls the Go toolchain directly rather than `gol build`.
- A new plugin major needs a Golem change: `CompatibleMajor` must be raised and
  the JSON contract re-checked.
