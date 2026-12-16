+++
title = "golem-publish-release (workflow)"
description = "Reusable workflow that creates a GitHub Release with build artifacts and SBOMs."
icon = "article"
date = "2026-05-08T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 54
+++

A reusable GitHub Actions workflow that creates a GitHub Release using the Golem `release-action`. It collects project build artifacts and SBOMs from earlier pipeline stages and attaches them to the release.

## Inputs

This workflow has **no inputs**.

## Secrets

The calling workflow must pass secrets with `secrets: inherit`. The workflow uses the automatic `GITHUB_TOKEN` provided by GitHub Actions (via `github.token`).

## Permissions

The calling workflow (or job) must grant:

```yaml
permissions:
  contents: write
```

> **Note:** `contents: write` is required because the workflow creates a tag and a GitHub Release.

## Usage

> **Note:** Consumer repositories do not need to create this file manually — `gol generate all` generates the thin caller workflow automatically. The example below shows what the generated file looks like for reference.

```yaml
# golem:keep — golem will not overwrite this file
name: Publish Release

on:
  workflow_call:

jobs:
  release:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-publish-release.yaml@92d34f6b0ab7238f1a46be3838bc46139e3ca6cc # 1.6.1
    secrets: inherit
    permissions:
      contents: write
```

This thin caller is invoked from the `ci.yaml` orchestrator, which handles versioning and chains the build-projects job before this one.

## How It Works

The workflow runs a single **create_release** job:

1. **Checkout** — checks out the repository first, before any artifact downloads. The workflow performs its own checkout with `fetch-depth: 0` and then invokes [`release-action`](../release-action/) with `checkout: "false"`, rather than letting the action check out on its behalf. This ordering is deliberate: `actions/checkout` defaults to `clean: true`, which wipes the entire workspace, so any artifacts downloaded *before* a checkout would be silently destroyed. See the [workspace-ordering constraint](../release-action/#workspace-ordering-constraint) on the `release-action` page for the full explanation.
2. **Collect artifacts** — Downloads the `version-info`, `build-projects`, `sbom-repo`, and `sbom-images` artifacts (the latter three with `continue-on-error: true` so the release proceeds even if some artifacts are unavailable), then loads `VERSION_TAG` and `IS_RELEASE` from `version-info`.
3. **Create release** — Invokes the `release-action` composite action, passing the version tag, release flag, artifact file globs, and the GitHub token, with `checkout: "false"`. The action creates a GitHub Release (or pre-release) with an auto-generated changelog, attaching all collected files.

The workflow also exposes a `skipped` output — `'true'` when release creation was skipped
because the version tag already existed — so the caller can decide whether to move the
floating major tag.

> **`release-action` is SHA-pinned here.** The leaf calls
> `duplicateguid/orion-actions/actions/release-action@212ede89… # 2.1.1`, not a floating tag.
> Pin freshness is owned by Renovate,
> rather than by leaving the reference floating.

> **⚠ This leaf's `release-action` pin predates the empty-release guard.**
> `release-action`'s asset-verification step — added after
> an incident in which thirteen consecutive
> releases shipped with no assets attached — exists upstream from `orion-actions` **2.2.0**.
> This leaf, at `orion-workflows` **1.6.1**, still pins `release-action@212ede89` (2.1.1),
> which predates it. Repositories that consume this leaf therefore still publish an
> asset-less release silently when the `files` globs match nothing.
>
> Because `fail_on_no_assets` defaults to `'true'`, **bumping the leaf's pin alone
> activates the guard** — no input change is required. The pin bump belongs in `orion-workflows`.
>
> **This does not affect Golem**, which does not consume this leaf: it calls
> `release-action` directly at `2b4ae1d3` (2.3.2), which has the guard. The distinction
> matters — *"the fix landed upstream"* and *"the fix is live on the path releases actually
> take"* are different questions.
