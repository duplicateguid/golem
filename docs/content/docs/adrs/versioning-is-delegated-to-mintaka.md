+++
title = 'Versioning Is Delegated to mintaka'
draft = false
icon = "description"
weight = 80
description = 'Golem computes no repository version; it consumes the validated output of the external mintaka CLI.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["versioning", "mintaka"]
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

- **Golem computes no repository version.** The external `mintaka` CLI
  (`duplicateguid/mintaka`, a private repository) owns version resolution from
  `version.yaml` and git tags, together with its own conflict-resolution and
  bump commands.
- **Golem consumes `mintaka repo-version --json` as a subprocess**
  (`internal/mintaka`). The payload is validated before it is used.
  `is_release` is decoded as a pointer, so a missing field is an error rather
  than silently meaning "prerelease". `IsRelease` selects release versus
  prerelease publishing (see
  [Publishing Is Images Only](../publishing-is-images-only/)).
- **`gol repo-version` is a transparent pass-through.** Golem removes its own
  global flags and forwards every other argument verbatim, streams stderr live,
  propagates mintaka's exit code, and on a failure prints one trailing line
  naming mintaka as its source. With `--json`, stdout is buffered and validated
  with the same rules as above before anything is printed, so a malformed
  payload never reaches a consumer.
- **mintaka is a required tool.** Its minimum version is recorded in
  `internal/preflight/toolreq`, and the CLI is built against one mintaka major
  (`mintaka.CompatibleMajor`). A different major warns locally and fails in CI
  (see
  [Core Checks Required Tools and Never Installs Them](../required-tools-are-checked-not-installed/)).

## Consequences

- One implementation of version logic instead of copies in scripts, and a
  contract validated at the point where Golem produces it protects every
  consumer of `gol repo-version --json`, including consumers outside this
  repository that cannot be enumerated.
- Every resolution costs a subprocess.
- Consumers that call `mintaka` directly, such as the `SEMVER` variable in
  generated taskfiles, bypass Golem's `--json` validation.
- A new mintaka major needs a Golem change: `CompatibleMajor` must be raised
  and the JSON contract re-checked.
