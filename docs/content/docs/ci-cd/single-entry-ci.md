+++
title = "Single-Entry CI Contract"
description = "The thin generated ci.yaml, the orion-workflows CI meta-workflow it calls, the Renovate prerequisite, and how to eject or migrate."
icon = "conveyor_belt"
date = "2026-08-19T00:00:00+00:00"
lastmod = "2026-08-19T00:00:00+00:00"
draft = false
toc = true
weight = 405
+++

## Overview

`gol generate ci` emits a **thin** `.github/workflows/ci.yaml`. The
repository owns its triggers and a single job; everything else — detection,
sequencing, leaf pinning and per-job permissions — lives in the
**orion-workflows CI meta-workflow**, `golem-ci.yaml`.

The payoff is that org-wide CI improvements reach every repository through the
floating `4-latest` tag of `orion-workflows`, instead of a `gol generate` re-run and
a pull request in every consumer.

## The Generated File

This is the complete file Golem writes:

```yaml
# golem:keep ci-schema=2 — golem will not overwrite this file
name: ci (golem)
on:
  push:
    branches:
      - master
    paths-ignore:
      - 'docs/**'
      - '*.md'
  pull_request:
    paths-ignore:
      - 'docs/**'
      - '*.md'

jobs:
  ci:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-ci.yaml@4-latest
    secrets: inherit
    permissions:
      actions: write
      contents: write
      pages: write
      id-token: write
    with:
      # The runner image tag is the version contract: it carries the CLI
      # together with the aqua-pinned toolchain and the baked private
      # `mintaka`, all version-matched.
      runner-image-tag: 1-latest
```

`runner-image-tag` is required in practice: the meta-workflow's own default
need not match the CLI that generated the file.

That is the entire CI surface a consumer repository carries.

## Who Owns What

| Concern | Owner | Where it lives |
|---------|-------|----------------|
| `on:` triggers (branches, path filters) | **The repository** | `.github/workflows/ci.yaml` |
| Meta-workflow major tag (the `uses:` tag) | **The repository** (Renovate proposes major bumps) | `.github/workflows/ci.yaml` |
| Permission ceiling (union block) | **The repository** | `.github/workflows/ci.yaml` |
| Secret propagation (`secrets: inherit`) | **The repository** | `.github/workflows/ci.yaml` |
| Repo-shape detection | orion-workflows | `golem-ci.yaml` detect job |
| Job sequencing and `if:` gates | orion-workflows | `golem-ci.yaml` |
| Leaf workflow pins | orion-workflows | `golem-ci.yaml` |
| Per-job least-privilege `permissions:` | orion-workflows | each job in `golem-ci.yaml` |
| Registry overrides | The repository's Golem config | read at runtime by `gol ci detect` |

Triggers stay per-repo because branch names and path filters are a repository
decision. Everything downstream of the single `uses:` is org-owned so it can be
improved centrally.

## The `ci-schema=2` Marker

The first line of the generated file is a marker, not a comment:

```yaml
# golem:keep ci-schema=2 — golem will not overwrite this file
```

It carries two independent facts:

- **`golem:keep`** — the file is user-owned. `gol generate` will not
  overwrite it and `gol update` excludes it from drift detection. Edit the
  triggers freely; nothing regenerates over them.
- **`ci-schema=2`** — the generation of the CI contract on disk. Schema `2` is
  the thin single-entry contract. `gol update workspace` reads this value to
  decide whether the repository is still on a fat CI file and should be
  offered the [migration](#migrating-a-fat-ciyaml).

Do not hand-edit the schema number. It describes what the file *is*, and the
migration path keys off it.

## What the Meta-Workflow Runs

`golem-ci.yaml` starts with a **detect** job that stamps the shared
`version-info` artifact and emits the repository shape via
[`gol ci detect --github-output`](../../cli-reference/ci/). Every later stage
is an `if:`-gate over that output:

| Stage | Runs when |
|-------|-----------|
| `build-projects` | `has-projects` |
| `build-docker` | `has-containers` (waits for `build-projects` when it ran) |
| `build-helm` | `has-charts` (waits for `build-projects` when it ran) |
| `publish-helm` | `build-helm` succeeded, on a `push` to `master` or `develop` |
| `publish-release` | on a `push` to the default branch |
| `docs` | a `docs/` site exists, on a `push` to the default branch |

Each stage `uses:` one of the existing
[reusable leaf workflows](../reusable-actions/) — the leaves remain the single
source of truth and stay independently callable. Registry overrides are read
from the repository's Golem config through `detect` rather than passed in as
workflow inputs, so a consumer never re-declares them in `ci.yaml`.

## Least Privilege Still Applies

The union `permissions:` block in the thin file is a **ceiling**, not a grant
that every job receives. Each job inside the meta-workflow declares its own
narrow block — for example `build-projects` takes `actions: write` plus
`contents: read`, `publish-release` takes `actions: read` plus
`contents: write`, and only the `docs` stage sees `pages: write` and
`id-token: write`.

A permission listed in the consumer's block is therefore available *only* to the
meta-workflow jobs that explicitly ask for it. Narrowing the union block below
what a stage needs makes that stage fail; it does not make the pipeline safer
than the per-job blocks already do.

## Renovate Prerequisite

**Golem does not generate Renovate configuration.** The meta-workflow tag is
inert bytes in a file Golem no longer manages, so nothing in the CLI will ever
move it for you.

The generated file calls the floating `4-latest` tag, the same convention the
generated `documentation.yaml` uses for `golem-docs.yaml`. Every compatible
`orion-workflows` release reaches the repository without a pull request. Only a
breaking major (`5-latest`) needs a change to `ci.yaml`, so consumer repositories
should onboard the organization-level Renovate preset that proposes it. A
repository without it stays on `4-latest` when `5-latest` ships: CI keeps passing,
no drift is reported, and fixes released only on the new major never arrive.

Treat the preset as part of onboarding a repository to Golem CI, alongside the
[org static-checks ruleset](../org-static-checks/).

> **Why the tag floats.** Org CI fixes must reach every repository without a
> pull request per consumer, so the generated file follows the floating major
> tag. A repository that needs a run to be reproducible from the commit alone
> can pin an exact release (for example `@4.1.1`) itself; it then owns moving
> that pin.

## `gol eject ci`

[`gol eject ci`](../../cli-reference/eject/#eject-ci--expand-the-thin-wrapper-into-the-full-inline-orchestration)
replaces the thin wrapper with the **full inline orchestration** — every stage
expanded in place, pinned and scoped with its own `permissions:` block — which
the repository then owns outright.

Reach for it when a repository needs pipeline structure the meta-workflow does
not express: extra jobs wired between stages, bespoke gating, a different
sequencing, or a stage the org contract does not offer.

Know what you are trading:

- **It is one way.** Ejection is a deliberate, in-place replacement, and the
  result is the file you maintain. There is no `unject` command.
- **The result is user-owned and drift-excluded.** The fat file carries its own
  `golem:keep` marker, so `generate` and `update` stop managing it.
- **You stop receiving org CI improvements.** A new meta-workflow release no
  longer reaches you, because there is no longer a meta-workflow call. Improvements
  must be ported by hand.
- **Fixes to the ejected orchestration reach you only on re-eject.** The fat
  file is yours, so a later correction to the orchestration Golem emits — the
  `publish_release` → `build_docker` dependency, for example —
  arrives by re-running `gol eject ci` and reviewing the diff, not by
  `generate` or `update`. `update workspace` reports the file as owned and
  leaves it alone.

To go back, delete the `# golem:keep` line and run
`gol generate ci --update`.

### Ejecting Does Not Weaken the Static-Checks Floor

**The organization static-checks and security-scanning floor is unaffected by
`gol eject ci`.**

That floor is delivered by a GitHub **organization ruleset** that invokes the
static-checks and security-scanning workflows directly on every pull request.
Those workflows are deliberately **not** composed inside `golem-ci.yaml` —
keeping them out of the build meta-workflow is precisely what makes them
survive ejection, since a repository cannot opt out of the floor by taking
ownership of its build pipeline.

Ejecting changes the **build and publish orchestration only**. See
[Organization Static Checks](../org-static-checks/) for what the floor runs and
how repositories are enrolled.

## Migrating a Fat `ci.yaml`

A fat `ci.yaml` inlines the stages and calls each leaf workflow itself. One
stamped `ci-schema=1` is recognised as such.

[`gol update workspace`](../../cli-reference/update/#fat--thin-ci-migration)
detects it and **offers** the fat→thin migration. The migration:

- is **opt-in** — the run only rewrites `ci.yaml` on an explicit accept, and
  declining leaves the file untouched;
- is **one way** — the replacement is the thin contract, and returning to an
  inline pipeline afterwards means running `gol eject ci`;
- **writes nothing in CI** — `update workspace` is report-only when it detects a
  CI environment, so the migration is always a local, reviewed change.

After accepting, review the resulting diff before committing:

1. Confirm the `on:` triggers still match the branches and path filters the repo
   relied on — the thin template ships defaults, and any bespoke trigger from
   the fat file must be re-applied.
2. Confirm the union `permissions:` block covers the stages the repository
   actually runs.
3. Confirm the Renovate preset is onboarded, so a new `orion-workflows` major is
   proposed when it ships.

Repositories that intentionally maintain a customized pipeline should decline
the migration and keep their file. Changing its keep marker line to any other
`# golem:keep` line, for example
`# golem:keep ci-ejected — you own this file`, makes that ownership explicit
and stops the offer recurring.

## See Also

- [`gol generate`](../../cli-reference/generate/) — what `generate ci` emits
- [`gol ci detect`](../../cli-reference/ci/) — the repo-shape contract the meta-workflow consumes
- [`gol eject`](../../cli-reference/eject/) — taking ownership of managed artifacts
- [`gol update`](../../cli-reference/update/) — drift detection and the fat→thin migration
- [Reusable Actions & Workflows](../reusable-actions/) — the leaf workflows the meta-workflow calls
- [Organization Static Checks](../org-static-checks/) — the ruleset-delivered checks floor
