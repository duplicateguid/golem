+++
title = "Java"
description = "Maven projects: type detection, Spotless formatting and extra Maven arguments."
icon = "local_cafe"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 120
+++

Build a Java/Maven project using a containerized Maven build. Project type is automatically detected based on the `<packaging>` element in `pom.xml`. Use `--type` to override inference.

## What the build does

For both executable and library types, the Maven goal is `package`. The main benefit of type detection is convention-based defaults and messaging. Spotless code formatting runs locally when `M2_HOME` is set.

## Passing `--env`

`--env KEY=VALUE` (repeatable) forwards an extra `-e KEY=VALUE` to the build container, applied after Golem's own `-e` flags so a caller-supplied value wins. Repeat the flag for each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits `KEY` from the host environment.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Java project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for build output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for Maven builds |
| `--build-args` | string | | Additional Maven arguments |
| `--container-mount-dir` | string | *(built-in default)* | Mount directory inside container |
| `--type` | string | *(auto-detected)* | Project type: `executable` or `library` |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) passes `-DskipTests` to Maven.

## Examples

```bash
gol build java myapp
gol build java myapp --type library
gol build java --project-dir ./projects/myapp --project-name myapp
gol build java myapp --env MAVEN_OPTS=-Xmx2g

gol build java myapp --env MAVEN_OPTS=-Xmx2g -- -DskipITs
```

### Build a Java Project

```bash
gol build java myapp
```

### Build a Java Library Without Tests

```bash
gol build java mylib --type library --skip-validation
```
