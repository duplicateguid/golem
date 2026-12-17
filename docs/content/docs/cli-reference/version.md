+++
title = "gol version"
description = "Display the Golem CLI tool version information."
icon = "info"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-02-26T00:00:00+00:00"
draft = false
toc = true
weight = 270
+++

## Synopsis

```bash
gol version [flags]
```

## Description

Displays version information about the Golem CLI tool itself, including the build version, git commit, build date, and Go runtime version.

> **Note:** This shows the **CLI tool version**. To display the computed **project version** (from `version.yaml`), use [`gol repo-version`](../repo-version/) (a passthrough to the `semver` plugin).

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output version information as JSON |

## Examples

### Display Version

```bash
gol version
```

Output:

```
1.0.0
```

### JSON Output

```bash
gol version --json
```

Output:

```json
{
  "version": "1.0.0",
  "commit": "3b51683d",
  "build_date": "2026-02-13T10:30:00Z",
  "go_version": "go1.25.3",
  "os": "linux",
  "arch": "amd64"
}
```

## Build Metadata and Provenance

The Go builder injects `cmd.Version`, `cmd.GitCommit`, and `cmd.BuildDate`
using `-ldflags -X`. Both the bootstrap binary used by `task build-cli`
and the current-source CI builder use this contract. The standard commit
metadata is the first **eight hexadecimal characters** of `HEAD`, independently
of the `semver` plugin's version coordinate. Plain `gol version` prints only that
coordinate, including bare `1.0.0` for a stable release.

For compatibility with older custom linker invocations, `cmd.Commit` remains
supported when `cmd.GitCommit` is empty or `unknown`. A populated `GitCommit`
takes precedence; `version --json` and fang's `--version` use the same value
(fang abbreviates it to seven characters for human-readable display only).
An un-stamped development build can still report `commit: "unknown"`.

Before attributing local validation to a commit, run `task verify-artifact`.
It requires **jq**, an executable artifact, a clean working tree, and a
successful `version --json` response containing a hexadecimal `commit` of at
least eight characters that prefixes the full `HEAD` hash. Stable and
prerelease builds follow the same check. Missing, unknown, malformed or
mismatched metadata fails; a matching `.h<sha>` version suffix cannot rescue it.
This compares the binary's self-report with the current tree, not a signed
attestation of its sources or the tree's state at build time.

## See Also

- [`gol repo-version`](../repo-version/) — Compute the project's semantic version (forwards to the `semver` plugin)
