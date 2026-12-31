+++
title = 'Core Checks Required Tools and Never Installs Them'
draft = false
icon = "description"
weight = 30
description = 'Core checks the external tools it needs against minimum versions; installing them is left to the developer or the opt-in tools plugin.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["architecture", "preflight", "plugins", "developer-experience"]
+++

## Context

Golem shells out to external tools. A build CLI should not manage developer machines or force
downloads, yet a missing or too-old tool should be reported clearly before it breaks a run.
Checking for an exact version flags newer tools that work fine, and installing tools into a
private root that is prepended to `PATH` shadows newer tools the developer already has.

## Decision

### Core checks, never installs

Core never installs a tool, bootstraps aqua, edits a shell file or exports aqua variables.

`internal/preflight/toolreq` is a compiled-in Go table of the tools core cannot work without:
`task`, `syft` and `grype`. Each entry records the operations that need it, a
**minimum** version, the upstream repository, the tag format and the release-asset pattern. There
is no upper bound: any newer version is accepted. The syft and grype minimums move together.

### Scope and severity

- The check is scoped to the operations the command runs. A command with no declared operations
  is checked against every tool, so the fallback can only over-check.
- Locally, a missing, too-old or unrecognised tool is a warning with one fix hint, and the command
  continues. In CI (`CI=true`, see `preflight.IsCI`) it fails the run.
- `gol preflight --check` gates in every environment.
- The hint has a plugin line, `gol plugin install tools && gol tools install <tool>` (only on
  linux/amd64, where the plugin is published), and a manual `gh release download` line for the
  minimum version's release asset.

### One probe

`gol preflight --json` (schemaVersion 1) is the one probe of the machine; the `tools` plugin reads
it instead of probing again. `gol preflight --list-mandatory` prints
`<binary> <range> <public|private>` per required tool.

### Tools only some commands need

`docker`, `helm`, `kubectl`, `gh` and `hauler` are not checked up front. `internal/toolexec` turns
the failing call into an error naming the tool, the command that needed it and how to get it.
Nothing in Golem installs docker; its hint points at Docker's install documentation.

Versions come from the `semver` plugin, not from a tool on `PATH`. A separate check requires it
for commands that resolve a version, and its major-compatibility rule (a warning locally, a
failure in CI) protects the repo-version JSON contract (see
[Versioning Is Delegated to the semver Plugin](../versioning-is-delegated-to-the-semver-plugin/)).

### The opt-in tools plugin installs

The `tools` plugin (see [Core and Plugin Boundary](../core-and-plugin-boundary/))
installs tools with the developer's own aqua and aqua global config: the first
`AQUA_GLOBAL_CONFIG` entry, else `${XDG_CONFIG_HOME:-~/.config}/aquaproj-aqua/aqua.yaml`. It:

- installs aqua into aqua's standard root only when none exists;
- adds a tool only when it is missing or below the minimum, and raises a pin that is below the
  minimum;
- never downgrades and never installs docker;
- never adds lines to shell startup files: it prints the lines to add;
- writes a `golem` registry file and its policy entry.

The exact pins live in `toolchain/` (`aqua.yaml`, `registry.yaml`, `aqua-policy.yaml`,
`aqua-version.txt`), and the `golem-runner` image is built from them. The tools plugin, released by
`duplicateguid/golem-plugins`, embeds its own copy; nothing keeps the two in step. A repository guard
(`tests/integration/guard_toolchain_manifest_ranges_test.go`) keeps every pin of a core-required
tool at or above core's minimum and keeps the binaries of the manifest's `required` tier equal to
core's table.

## Consequences

- A newer working tool is never flagged, and a developer's own tools are never shadowed.
- Core and the plugin cannot disagree about the machine, because there is one probe.
- aqua already provides the registry, checksum and cosign verification the plugin relies on.
- There are two version sources, core's minimums and the manifest's pins, kept consistent by the
  repository guard and by `gol tools doctor`.
- The plugin edits a file the developer owns. It keeps comments, order and unknown keys, writes
  atomically and keeps a backup.
- The prebuilt `tools` plugin is linux/amd64 only.
