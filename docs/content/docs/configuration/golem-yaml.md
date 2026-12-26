+++
title = ".golem.yaml Reference"
description = "Tell Golem where a repository keeps its projects, images and Helm charts, which paths security scans skip, and what CI keeps and draws of the build stats."
icon = "folder_managed"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-26T00:00:00+00:00"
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
| `scan.exclude` | list of strings | empty | Paths that security scans skip. See [Scan exclusions](#scan-exclusions) |
| `stats.ci.detail` | string | `full` | What the CI variant keeps of security scans on the stats branch: `full` or `summary`. See [CI stats detail](#ci-stats-detail) |
| `stats.ci.card` | string | `summary` | What the CI variant draws on its card: `summary` or `full`. See [CI stats detail](#ci-stats-detail) |

Set only the `dirs` that differ. Each is a path relative to the repository root and
may be nested. It may hold letters, digits, `-`, `_`, `.` and `/`.

## Scan exclusions

```yaml
scan:
  exclude:
    - third_party/samples
    - artifacts/charts
```

The repository SBOM and the folder scan of `gol validate security` skip these paths, in
addition to [what they skip anyway](../../cli-reference/build/#what-a-repository-scan-skips).
Requires `gol` 1.13.0; an older `gol` rejects the `scan` key.

The user [`config.yaml`](../config-yaml/#scan-exclusions) has a `scan.exclude` list too
(`gol` 1.16.0). The two lists add up: neither can put back a path that the other, or Golem
itself, skips. They differ in reach:

| List | Applies to |
|------|------------|
| `.golem.yaml` | This repository, for everyone who scans it, CI included |
| `config.yaml` | Every repository scanned where that file is used. An entry you add does not apply in CI or on other machines |

The pnpm store `<project>/.pnpm-store` needs no entry when
[Golem can tell it only caches the installed packages](../../cli-reference/build/#the-pnpm-store).
A store in the project under another name, set with `gol build pnpm --store-dir`, does:

```yaml
scan:
  exclude:
    - projects/web/.store
```

An exclusion applies when the repository SBOM is built and when the folder is scanned, to both
the published SBOM and its [scan SBOM](../../cli-reference/build/#the-scan-sbom).

Each entry is one file or folder, relative to the repository root, with `/` separators. A folder
is skipped with everything in it. Entries are literal paths, not patterns: `*` and `?` are
rejected, and `[` or `{` are ordinary characters in a name. A path that does not exist is
ignored.

Move any `exclude:` entries of `.syft.yaml` or `.grype.yaml` here: the paths Golem passes to
those tools replace their lists. Exclusions have no effect when the repository path contains
`[`, `{` or `\`.

## CI stats detail

```yaml
stats:
  ci:
    detail: full      # what the stats branch keeps: full (default) or summary
    card: summary     # what stats.svg draws: summary (default) or full
```

The two keys are independent. A missing file or a missing key means the default.
A key with an empty value counts as missing. `summary` gives a smaller file for
`detail`, and a shorter picture for `card`.

| `stats.ci.detail` | `scans.jsonl` on the stats branch |
|-------------------|-----------------------------------|
| `full` (default) | Counts by severity, how many findings have a fix, package counts, and each finding with its id and package |
| `summary` | The counts only. Findings are removed, also from records saved before |

| `stats.ci.card` | `stats.svg` |
|-----------------|-------------|
| `summary` (default) | The short card, with the builds and every achievement that CI runs can earn as a badge. With scans, also one security row (open findings by severity, how many have a fix, and the age of the last scan) and the security achievements |
| `full` | Every section of `gol stats`, `gol stats security` and `gol stats achievements` |

With `card: full` and `detail: summary`, the sections that need findings are left out.

The [`golem-stats.yaml` workflow](../../reusable-workflows/workflows/#security-scans-in-the-stats)
runs the scans and saves them.

Requires `gol` 1.18.0. An older `gol` stops on the unknown `stats` key, so update every `gol`
that reads the repository, on developer machines and in CI, before you add it.

## What follows the file

- Every `gol` command that reads the repository: `build`, `validate`, `test`,
  `deploy`, `publish`, `generate`, `eject`, `update workspace` and `ci detect`.
- The files `gol generate` writes, such as `taskfile.yml`. Run `gol update workspace` after changing the file.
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
- a `scan.exclude` entry that is empty, absolute (a drive letter included), the repository root,
  outside the repository, or not in its shortest form (`a//b`, `a/../b`);
- a `scan.exclude` entry that holds `*`, `?`, `\` or a control character;
- a `stats.ci.detail` or `stats.ci.card` other than `summary` or `full`;
- a directory that is set but does not exist;
- a path outside the repository, or in `artifacts/`, `.git/`, `.github/` or `.golem/`;
- two directories that are the same, or one inside the other;
- a file named `.golem` or `.golem.yml`.

The file cannot be called `.golem`, because `.golem/` is the directory that holds a
repository's [plugin declaration and lock](../../plugins/workspace/).
