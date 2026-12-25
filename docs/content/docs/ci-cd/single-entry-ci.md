+++
title = "Single-Entry CI Contract"
description = "The thin generated ci.yaml, the golem-ci.yaml workflow it calls, ejection, and how CI generated against the old shared repositories is moved."
icon = "conveyor_belt"
date = "2026-08-19T00:00:00+00:00"
lastmod = "2026-12-25T00:00:00+00:00"
draft = false
toc = true
weight = 405
+++

## Overview

`gol generate ci` writes a **thin** `.github/workflows/ci.yaml`. The repository
owns its triggers and one job; detection, sequencing and per-job permissions
live in `golem-ci.yaml`, a reusable workflow in the `duplicateguid/golem`
repository (see [Reusable Workflows](../../reusable-workflows/workflows/)).

Fixes to the pipeline reach every repository through the floating `v1` tag,
without a `gol generate` run and a pull request in each one.

## The Generated File

This is the file Golem writes (the default branch is read from
`origin/HEAD` when the file is generated, `main` when there is none):

```yaml
# golem:keep ci-schema=4 — golem will not overwrite this file
name: ci (golem)
# No paths filter: a run that never starts never reports the "ci / CI result"
# check. The workflow below skips the build for documentation-only changes.
on:
  push:
    branches:
      - main
  pull_request:

jobs:
  ci:
    uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1
    secrets:
      GOLEM_TOKEN: ${{ secrets.GOLEM_TOKEN }}
    permissions:
      actions: write
      contents: write
      packages: write
      pages: write
      id-token: write
    with:
      # The release line of gol every job installs: 1-latest, 1.2-latest or an
      # exact version.
      golem-version: 1-latest
```

`golem-version` selects the `gol` release every job installs with
[`setup-golem`](../../reusable-workflows/actions/#setup-golem). The optional `GOLEM_TOKEN` is the
only secret passed: the jobs need it only if they cannot download Golem
without it (see [Secrets](#secrets)).

## Who Owns What

| Concern | Owner | Where it lives |
|---------|-------|----------------|
| `on:` triggers (branches, path filters) | **The repository** | `ci.yaml` |
| The `uses:` tag and the `golem-version` line | **The repository** | `ci.yaml` |
| Permission ceiling | **The repository** | `ci.yaml` |
| Secret propagation (`GOLEM_TOKEN` only) | **The repository** | `ci.yaml` |
| Repository shape detection | Golem | `golem-ci.yaml` detect job |
| Job sequencing and `if:` gates | Golem | `golem-ci.yaml` |
| Per-job least-privilege `permissions:` | Golem | each reusable workflow |
| Image registry | The repository's Golem config, else the `image-registry` input | read at run time by `gol ci detect` |
| Chart registry | The `chart-registry` input | `ci.yaml` |

## The `ci-schema` Marker

The first line of the generated file is a marker, not a comment. It carries two
facts:

- **`golem:keep`**: the file belongs to the repository. `gol generate` does not
  overwrite it and `gol update` leaves it out of drift detection.
- **`ci-schema=4`**: the shape of the CI file. `1` is the fat file with every
  stage inline; `2` is the first thin file, which called the old shared
  workflows with a `runner-image-tag` input; `3` is the thin file with a
  `paths-ignore` for documentation; `4` is the current thin file, which has no
  paths filter.
  `gol update workspace` reads it to decide what to offer (see
  [Moving older CI](#moving-older-ci)).

Do not edit the number by hand.

## What `golem-ci.yaml` Runs

A **detect** job checks out the repository, installs `gol`, computes the
version with [`golem-version`](../../reusable-workflows/actions/#golem-version) (which uploads the
`version-info` artifact) and reports the repository shape with
[`gol ci detect --github-output`](../../cli-reference/ci/). Every later stage is
gated on that output and on whether the change is
[documentation only](#documentation-only-changes):

| Job | Runs when |
|-----|-----------|
| `build-projects` | `has-projects`, not a docs-only change |
| `build-docker` | `has-containers`, not a docs-only change, after `build-projects` when it ran and did not fail |
| `build-helm` | `has-charts`, not a docs-only change, after `build-projects` when it ran and did not fail |
| `publish-helm` | `publish`, not a docs-only change, `build-helm` succeeded and no other build failed, on a push to the default branch |
| `publish-release` | `publish`, not a docs-only change, no build stage failed, on a push to the default branch |
| `docs` | `docs`, `publish`, a docs site exists, on a push to the default branch |
| `docs-validate` | `docs`, a docs site exists, on a pull request |
| `CI result` | always (see [Requiring one check](#requiring-one-check)) |

`publish` and `docs` are inputs of `golem-ci.yaml`, both `true` by default. A
docs site exists when the `docs-path` directory does.

The default branch is read from the event
(`github.event.repository.default_branch`); no branch name is written into the
workflow. Images are published by `build-docker` itself, under the rules in
[Publishing images](../../reusable-workflows/workflows/#publishing-images).

### Where images and charts go

Unless the repository says otherwise, images go to `ghcr.io/<owner>` and charts
to `oci://ghcr.io/<owner>/charts`, pushed with the run's own token. For images,
a registry reported by `gol ci detect` (from the repository's Golem config)
takes precedence over the `image-registry` input. Charts go only where the
`chart-registry` input says; the Golem config is not read for them. Images can be published only to a
`ghcr.io/<owner>` path; any other registry fails the publish.

## Documentation-only changes

A change is **docs-only** when it changes at least one file and every changed
path is under `docs/` or is a `*.md` file in the repository root. A rename
counts both its old and its new path. A docs-only run skips the build and publish
jobs; `docs` and `docs-validate` still run by the rules above.

The run must also be one of these:

- **A pull request that targets the default branch.** A pull request into any
  other branch always builds.
- **A push that is not forced**, on top of a commit for which **the same
  workflow already has a successful push run** on that branch. So a docs-only
  push builds after a run that failed, was cancelled, is still running or never
  happened.

{{< alert context="warning" >}}
A docs-only push made while the previous commit has no successful run yet, one
that is still running or that failed, runs the full pipeline, publishing
included. The version has not changed, so images and charts may be pushed again
under the same version.
{{< /alert >}}

To avoid this when the previous run is only still running, you can give pushes a
concurrency group that does not cancel, so that each run starts after the one
before it. Add it to the top level of your `ci.yaml`; Golem does not generate it:

```yaml
concurrency:
  # One group per branch for pushes; every other run has a group of its own.
  group: ci-${{ github.event_name == 'push' && github.ref || github.run_id }}
  cancel-in-progress: false
```

GitHub keeps one waiting run per group and cancels an older waiting one, so a
docs-only push that replaces a waiting run still builds.

Any other event, and any case the job cannot decide, builds.

{{< alert context="warning" >}}
If your build reads `docs/` or a root `*.md` file (a README copied into an image
or a package, say), a change to only those files does not build.
`golem-ci.yaml` has no input to turn this off. Run [`gol eject ci`](#gol-eject-ci)
and delete the `Classify docs-only change` step, after which every change builds.
This affects you if your `ci.yaml` has no paths filter for those files.
{{< /alert >}}

## Requiring one check

The last job, `CI result`, reports on every run. It passes only when `detect`
succeeded and each job that should have run succeeded, and it fails when one of
them failed or the run was cancelled. It is the one check to require:

| Your `ci.yaml` | Check to require |
|----------------|------------------|
| Calls `golem-ci.yaml` from a job named `ci`, as generated | `ci / CI result` |
| Written by [`gol eject ci`](#gol-eject-ci) | `CI result` |

The stage jobs differ between repositories and a skipped required check counts as
passed, so do not require them one by one. Rulesets refer to the check by name:
if you rename the calling job, change the ruleset too. A job you add to your own
`ci.yaml` beside `ci` is not part of `ci / CI result`.

What it does not cover:

- With `docs: false`, it does not include a docs build. A workflow of your own
  that calls `golem-docs.yaml` reports its own check; do not require that check
  while the workflow has a paths filter.
- An ejected `ci.yaml` has no docs job, so a docs-only pull request passes
  `CI result` without the docs being checked.

### Set it up, in this order

**Change the trigger first, require the check second.** A pull request that a
paths filter skips never reports the check, so a ruleset that requires it holds
the pull request back forever.

1. Remove any `paths` or `paths-ignore` under `on.push` and `on.pull_request` in
   `ci.yaml`, with [`gol update workspace`](../../cli-reference/update/#the-paths-filter-of-an-older-ciyaml)
   or by hand, and merge that into the default branch. The check needs Golem
   1.15.0 or later on the `v1` tag.
2. Open or update a pull request and confirm that the check appears. A pull
   request that was already open reports it after its next commit.
3. In the repository on GitHub, open **Settings**, then **Rules** and
   **Rulesets**, and create a branch ruleset (or edit yours):
   - set **Enforcement status** to **Active**;
   - add the default branch to **Target branches**;
   - turn on **Require status checks to pass**, add `ci / CI result` (or
     `CI result`) and save.

To use auto-merge, also turn on **Allow auto-merge** in the general settings.

## Secrets

You need no secret. `duplicateguid/golem` and `duplicateguid/golem-plugins` are
public, so `setup-golem` downloads their releases with the run's `github.token`.

The generated file still passes the optional `GOLEM_TOKEN`, which is empty when
you have not set it. Set it only for a private fork of those repositories: a
token with read access to them.

## Least Privilege Still Applies

The `permissions:` block in the thin file is a **ceiling**. Each job in the
reusable workflows declares its own narrow block (see
[Permissions](../../reusable-workflows/workflows/#permissions)), so a permission in the
ceiling reaches only the jobs that ask for it. Narrowing the ceiling below what
a stage needs makes that stage fail.

## Keeping the Tag Current

**Golem does not generate Renovate configuration**, and `ci.yaml` is not
managed after it is written. The `v1` tag floats, so every 1.x release reaches
the repository without a change. Only a new major (`v2`) needs an edit to
`ci.yaml`, together with whatever that release's notes say changed.

Pinning the workflow to an exact release or commit also fixes the workflows and
actions it uses, which come from the same commit. It does **not** by itself make
a run reproducible: `golem-version` still selects a floating `gol` line unless
you set it to an exact version. You then own moving the pin.

## `gol eject ci`

[`gol eject ci`](../../cli-reference/eject/#eject-ci--expand-the-thin-wrapper-into-the-full-inline-orchestration)
replaces the thin file with the **full inline orchestration**: a `set_version`
job on the runner (checkout, `setup-golem`, `golem-version`, the docs-only
classification), one job per stage, each calling its `golem-<stage>.yaml@v1`
workflow with its own `permissions:`, and a `CI result` job. There is no docs
job. The repository then owns the file. A job you add must be listed in the
`needs` and `RESULTS` of `ci_result`, or its failure does not count.

Reach for it when the pipeline needs structure `golem-ci.yaml` does not offer:
extra jobs between stages, different gating or sequencing.

- **It is one way.** There is no `unject` command.
- **The result is yours and excluded from drift.** Its keep marker carries
  `ci-ejected`, so `generate` and `update` stop managing it and the
  [fat file migration](#moving-older-ci) never offers to replace it.
- **Changes to `golem-ci.yaml` no longer reach you.** The individual stage
  workflows still float on `v1`; changes to how they are wired together must
  be ported by hand, or picked up by running `gol eject ci` again and reviewing
  the diff.

To go back, delete the `# golem:keep` line and run `gol generate ci --update`.

## Moving Older CI

`gol update workspace` moves CI that was generated against the old shared
repositories. Two cases are handled differently. It also offers to remove the
[paths filter Golem generated](../../cli-reference/update/#the-paths-filter-of-an-older-ciyaml)
from a thin file of schema 2 or 3.

**A thin `ci.yaml` of schema 2**, and a generated `documentation.yaml` or
ejected `ci.yaml`, is edited **line by line**, so your triggers and inputs
stay. The move:

- points each call at `duplicateguid/golem/.github/workflows/golem-<stage>.yaml@v1`
  and the version action at `duplicateguid/golem/.github/actions/golem-version@v1`;
- replaces the old install action with `setup-golem@v1` when it passes no
  inputs besides `github-token` and `version`;
- turns `runner-image-tag` into `golem-version` and moves the previous runner
  series to `1-latest`;
- removes the runner-image `container:` from an ejected `set_version` job and
  installs `gol` with `setup-golem` instead;
- adds `packages: write` where a called workflow needs it; any other missing
  grant blocks the move and is listed;
- rewrites the generated publish gates that tested `refs/heads/master` to test
  the default branch, when `origin/HEAD` names `master` as the default;
  otherwise it leaves them and notes each one.

A workflow is moved **as a whole or not at all**. When any call in it cannot be
moved (a pinned or edited call, an input or secret the new workflow does not
declare, a stage that no longer exists), nothing in it is changed and each
reason is listed. Calls to stages the new contract does not have, Sonar and
other dropped inputs, and anything naming the old shared repositories in a file
Golem did not generate are listed, not rewritten.

**A fat `ci.yaml` of schema 1** is offered a suggested change that replaces it
with the current thin file. Declining leaves it untouched and the offer comes
back on the next run. If the fat file called repository-local workflows, the
thin file no longer runs them; the offer names them. Move the steps they carried
into the `build-projects` task in `taskfile.yml`, which `gol build projects`
runs in CI. See [`gol update`](../../cli-reference/update/#fat--thin-ci-migration).

### After moving: check where you publish

{{< alert context="warning" >}}
The move does not change your registries, but the place images and charts go by
default has changed. With no registry in the repository's Golem config and no
`image-registry` input, images now go to `ghcr.io/<owner>`; with no
`chart-registry` input, charts go to `oci://ghcr.io/<owner>/charts` whatever
the Golem config says. A `prerelease-registry` or
`release-registry` input is turned into `image-registry` only when it is a
`ghcr.io/<owner>` path; any other registry blocks the move of that workflow,
because the image workflow publishes only to ghcr. A configured registry
outside ghcr makes the image publish fail.
{{< /alert >}}

Before the first push to the default branch after the move:

1. Confirm the `on:` triggers still name the branch you publish from.
2. Confirm where images and charts will go, as above, and that the consuming
   repository's packages on ghcr are where you expect.
3. Review the diff with `git` and read the listed items.

Any workflow under `.github/` that still names an old shared repository after
the run is reported in a one-line hint that links to this page.

## See Also

- [Reusable Workflows](../../reusable-workflows/workflows/): inputs, permissions and the tag policy
- [Composite Actions](../../reusable-workflows/actions/): `setup-golem`, `golem-version`, `golem-release`
- [`gol ci detect`](../../cli-reference/ci/): the repository shape the detect job reads
- [`gol eject`](../../cli-reference/eject/): taking ownership of managed files
- [`gol update`](../../cli-reference/update/): drift detection and the CI migrations
