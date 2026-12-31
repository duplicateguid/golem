+++
title = ".NET"
description = "Publish and pack, as each project's build configuration lists them."
icon = "apps"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 130
+++

Build a .NET project using the dotnet-sdk container. The commands to run are determined by the `build-config.yaml` file in the project directory:

- `publish` entries → runs `dotnet publish`
- `pack` entries → runs `dotnet pack`
- both → runs both `publish` and `pack`

## What your project needs

The project directory must contain a `.sln` file and a `build-config.yaml`. If the yaml file is missing, the command fails with a suggested example based on your project structure.

> **Renamed in 1.8.0.** `build-config.yaml` was called `project-build-config.yaml` before Golem 1.8.0. The old name is not read; a project that has only the old file fails with a message asking to rename it. If you pin the build image with `--build-image`, use a `build-dotnet` image of 1.8.0 or newer.

## Passing `--env`

`--env KEY=VALUE` (repeatable) forwards an extra environment variable to the build container as `-e KEY=VALUE`, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the .NET project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for builds |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips the `test` step.

## Examples

```bash
gol build dotnet myapp
gol build dotnet myapp --skip-validation
gol build dotnet --project-dir ./projects/myapp --project-name myapp
gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip

gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip -- --no-restore
```

### Build a .NET Executable

```bash
gol build dotnet myapp
```

### Build a .NET Library (Pack Instead of Publish)

Ensure your `build-config.yaml` has a `pack` entry:

```bash
gol build dotnet mylib
```

### Build .NET Without Tests

```bash
gol build dotnet myapp --skip-validation
```
