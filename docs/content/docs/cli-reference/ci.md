+++
title = "ci"
description = "Machine-readable CI helpers. gol ci detect prints the repository shape consumed by the golem-ci.yaml reusable workflow."
icon = "conveyor_belt"
date = "2026-08-19T00:00:00+00:00"
lastmod = "2026-08-19T00:00:00+00:00"
draft = false
toc = true
weight = 205
+++

The `ci` command group exposes repository facts in machine-readable form so
external CI workflows can plan jobs without re-implementing Golem' detection
logic.

## `ci detect`

Prints the **repo shape** — a machine-readable summary of what the current
repository contains (projects, containers, charts) and how those artifacts
relate. The detect job of Golem's reusable `golem-ci.yaml` workflow consumes this output
**verbatim**, so the key names, ordering and value shapes are a **stable CI API
surface**.

`ci detect` reuses the same detection logic that drives `ci.yaml` generation:
`has-*` flags come from the presence of `projects/`, `images/` and
`helm-charts/` directories (or the ones
[`.golem.yaml`](../../configuration/golem-yaml/) names), `docker-needs-projects` reflects the `golem.depends-on`
labels on container Dockerfiles, and the registry fields mirror the configured
docker remotes.

The command is lightweight: it skips the auto-update check and the toolchain
preflight so it stays fast and dependency-free inside CI.

### Output fields

| Key | Type | Description |
|-----|------|-------------|
| `has-projects` | bool | A non-empty `projects/` directory exists. |
| `has-containers` | bool | A non-empty `images/` directory exists. |
| `has-charts` | bool | A non-empty `helm-charts/` directory exists. |
| `docker-needs-projects` | bool | At least one container depends on a project (via `LABEL golem.depends-on`). |
| `prerelease-registry` | string | Prerelease registry override, or empty when the default registry is used. |
| `release-registry` | string | Release registry override, or empty when the default registry is used. |
| `helm-charts-dir` | string | The directory the charts are in: `helm-charts` unless `.golem.yaml` moves it. |

Booleans render as `true`/`false` in both output modes and the field ordering
is deterministic.

### JSON output (default)

```bash
gol ci detect
```

```json
{"has-projects":true,"has-containers":false,"has-charts":true,"docker-needs-projects":false,"prerelease-registry":"","release-registry":"","helm-charts-dir":"helm-charts"}
```

### GitHub Actions output

The `--github-output` flag emits `key=value` lines suitable for appending to
`$GITHUB_OUTPUT`:

```bash
gol ci detect --github-output >> "$GITHUB_OUTPUT"
```

```text
has-projects=true
has-containers=false
has-charts=true
docker-needs-projects=false
prerelease-registry=
release-registry=
helm-charts-dir=helm-charts
```

### Flags

| Flag | Description |
|------|-------------|
| `--github-output` | Emit deterministic `key=value` lines suitable for appending to `$GITHUB_OUTPUT` instead of JSON. |

## See also

- [Single-Entry CI Contract](../../ci-cd/single-entry-ci/) — the thin `ci.yaml` and the `golem-ci.yaml` workflow that consumes this output.
