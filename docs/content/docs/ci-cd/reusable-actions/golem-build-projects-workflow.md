+++
title = "golem-build-projects (workflow)"
description = "Reusable workflow that builds all projects in a Golem-managed repository."
icon = "article"
date = "2026-05-08T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 50
+++

A reusable GitHub Actions workflow that builds every project defined in a Golem-managed repository. It runs `gol build projects`, optionally generates an SBOM, triggers a SonarQube scan, and uploads the build artifacts for downstream jobs.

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
| `CI_SONAR_PAT`             | SonarQube authentication token                       |
| `SONAR_URL` *(variable)*   | SonarQube server URL                                 |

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
name: build projects

on:
  workflow_call:

jobs:
  build:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-build-projects.yaml@92d34f6b0ab7238f1a46be3838bc46139e3ca6cc # 1.6.1
    secrets: inherit
```

This thin caller is invoked from the `ci.yaml` orchestrator, which handles versioning via the `golem-version` action in a separate `set_version` job.

## How It Works

The workflow runs a single **build** job, inside the `golem-runner` container:

1. **Input warning** — warns if the ignored `golem-version` input was set.
2. **Checkout & version** — checks out the caller's repository and loads the `version-info` artifact into the environment.
3. **Resolve daemon-visible workspace** — derives the host path of the workspace so that nested Docker bind mounts resolve for the daemon rather than pointing at a container-only mount point.
4. **Build** — runs `gol build projects` from the daemon-visible path.
5. **SBOM generation** *(master only)* — runs `gol build sbom --repo`.
6. **SonarQube scan** — probes for scanner signature-verification support, then runs the analysis; a failure is warned about, not fatal.
7. **Artifact upload** — uploads `build-projects` and, on master when an SBOM exists, `sbom-repo`.

There is **no toolchain-setup step and no "Install Syft" step**: Task, the Golem CLI and
Syft are baked into the runner image at pinned versions (Syft as the mandatory
`anchore/syft` pin). `anchore/sbom-action/download-syft` would prepend its own Syft to
`PATH`, producing SBOMs with a syft other than the pinned one — and failing the
mandatory-tool gate whenever that syft falls outside the supported range. That is the
mismatch this model exists to remove.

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
