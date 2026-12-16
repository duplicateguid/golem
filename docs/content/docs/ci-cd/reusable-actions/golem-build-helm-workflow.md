+++
title = "golem-build-helm (workflow)"
description = "Reusable workflow that validates and packages Helm charts."
icon = "article"
date = "2026-05-08T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 52
+++

A reusable GitHub Actions workflow that validates and packages every Helm chart in a Golem-managed repository using `gol build charts`. The packaged `.tgz` archives are uploaded as artifacts for the publish-helm workflow.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `runner-image-tag` | Tag of the `golem-runner` image this job runs in. See [Runner image and the CLI](#runner-image-and-the-cli). | ❌ | `4-latest` |
| `golem-version` | Ignored. Use `runner-image-tag`. | ❌ | `latest` |

## Secrets

The calling workflow must pass secrets with `secrets: inherit`. The workflow uses:

| Secret / Variable           | Purpose                                              |
|-----------------------------|------------------------------------------------------|
| `ADMIN_TASK_APP_ID`         | GitHub App ID used to generate an installation token |
| `ADMIN_TASK_APP_PRIVATE_KEY`| Private key for the GitHub App                       |

## Permissions

The calling workflow (or job) must grant:

```yaml
permissions:
  contents: read
```

## Usage

> **Note:** Consumer repositories do not need to create this file manually — `gol generate all` generates the thin caller workflow automatically. The example below shows what the generated file looks like for reference.

```yaml
# golem:keep — golem will not overwrite this file
name: build helm

on:
  workflow_call:

jobs:
  build:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-build-helm.yaml@92d34f6b0ab7238f1a46be3838bc46139e3ca6cc # 1.6.1
    secrets: inherit
```

This thin caller is invoked from the `ci.yaml` orchestrator, which handles versioning via the `golem-version` action in a separate `set_version` job.

## How It Works

The workflow runs a single **build** job, inside the `golem-runner` container:

1. **Input warning** — warns if the ignored `golem-version` input was set.
2. **Checkout & version** — checks out the caller's repository and loads the `version-info` artifact into the environment.
3. **Resolve daemon-visible workspace** — derives the host path of the workspace so that nested Docker bind mounts resolve for the daemon rather than pointing at a container-only mount point.
4. **Build charts** — runs `gol build charts` from the daemon-visible path to lint, validate, and package every Helm chart in the repo's Golem configuration.
5. **Artifact upload** — uploads the packaged chart archives as the `charts` artifact for `golem-publish-helm`.

There is **no toolchain-setup step**: Task and the Golem CLI are baked into the runner
image at pinned versions. Installing them at run time would prepend a different, unpinned
binary to `PATH`, which fails the mandatory-tool gate whenever it falls outside the
supported version range.

## Runner image and the CLI

This job runs **inside** the `golem-runner:<runner-image-tag>`
container. That image bakes the Golem CLI and the pinned mandatory toolchain
(installed with aqua from the [toolchain manifest](/docs/ci-cd/aqua-manifest/)) — so **the
image, not `golem-version`, decides which CLI runs** and whether the mandatory-tool gate
can pass at all.

Golem publishes floating tags of the form `<major>-latest`, with a `-dev` suffix for
pre-release lines. Pass `runner-image-tag: 1-latest`, as Golem's generated CI does: the
workflow's own default is `4-latest`.

`golem-version` is **ignored**: there is nothing for it to install, and setting it to a
non-default value emits a warning. Selecting a CLI independently of its image is exactly what
this model exists to stop: the CLI enforces a mandatory-tool gate against the toolchain
baked into the image, and a CLI whose supported version ranges do not match its image fails
that gate.
