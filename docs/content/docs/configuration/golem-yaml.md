+++
title = ".golem.yaml Reference"
description = "Tell Golem where a repository keeps its projects, images and Helm charts when the directories are not the default ones."
icon = "folder_managed"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 325
+++

A repository that uses other directory names than `projects/`, `images/` and
`helm-charts/` says so in a `.golem.yaml` file at its root. A repository that uses
the default names needs no file. Requires `gol` 1.3.0.

```yaml
dirs:
  projects: apps
  images: docker
  helm-charts: deploy/charts
```

## Schema

| Property | Type | Default | Description |
|----------|------|---------|-------------|
| `dirs.projects` | string | `projects` | Directory holding one subdirectory per project |
| `dirs.images` | string | `images` | Directory searched for Dockerfiles |
| `dirs.helm-charts` | string | `helm-charts` | Directory holding one subdirectory per Helm chart |

Set only the ones that differ. Each is a path relative to the repository root and
may be nested. It may hold letters, digits, `-`, `_`, `.` and `/`.

## What follows the file

- Every `gol` command that reads the repository: `build`, `validate`, `test`,
  `deploy`, `publish`, `generate`, `eject`, `update workspace` and `ci detect`.
- The files `gol generate` writes, such as `taskfile.yml` and
  `sonar-project.properties`. Run `gol update workspace` after changing the file.
- Golem's [reusable workflows](../../reusable-workflows/), with no extra input.

An explicit `--container-dir` or `--project-dir` still wins over the file.

These do not change:

- Build outputs stay in `artifacts/projects/` and `artifacts/charts/`.
- `chart-overrides/` and `docs/` cannot be moved with this file.
- Plugins and other tools that look for `helm-charts/` by name do not read it.
- A `--helm-image` older than 1.3.0 only looks in `helm-charts/`.

## Errors

A mistake in the file stops the command, because ignoring it would skip builds and
still pass. That covers:

- a key that is not in the table above;
- a directory that is set but does not exist;
- a path outside the repository, or in `artifacts/`, `.git/`, `.github/` or `.golem/`;
- two directories that are the same, or one inside the other;
- a file named `.golem` or `.golem.yml`.

The file cannot be called `.golem`, because `.golem/` is the directory that holds a
repository's [plugin declaration and lock](../../plugins/workspace/).
