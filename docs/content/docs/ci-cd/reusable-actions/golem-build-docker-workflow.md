+++
title = "golem-build-docker (workflow)"
description = "Reusable workflow that builds Docker images and pushes them to Artifactory."
icon = "article"
date = "2026-05-08T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 51
+++

A reusable GitHub Actions workflow that builds Docker images for every container project in a Golem-managed repository. On pull requests it validates the Dockerfiles; on pushes to `master` it also pushes images to the appropriate Artifactory Docker registry and generates image-level SBOMs.

## Inputs

| Name                   | Description                                      | Required | Default                                  |
|------------------------|--------------------------------------------------|----------|------------------------------------------|
| `prerelease-registry`  | Docker registry URL for prerelease images        | ❌       | _(set by the workflow)_ |
| `release-registry`     | Docker registry URL for release images           | ❌       | _(set by the workflow)_ |
| `artifactory-url`      | Artifactory base URL used for the floating-tag refresh | ❌ | _(set by the workflow)_ |
| `runner-image-tag` | Tag of the `golem-runner` image this job runs in. See [Runner image and the CLI](#runner-image-and-the-cli). | ❌ | `4-latest` |
| `golem-version` | Ignored. Use `runner-image-tag`. | ❌ | `latest` |

On `master` pushes the workflow runs `gol publish images --refresh-floating-tags`,
which deletes and re-PUTs each floating tag (`latest`, `<major>-latest`, …) after
the push so Artifactory cannot keep serving a stale `tag → digest` mapping. The
Artifactory repo key is derived from the chosen registry's first DNS label (e.g.
`release.registry.example.com` → `release`); override the
base URL via `artifactory-url` if your Artifactory lives elsewhere.

## Secrets

The calling workflow must pass secrets with `secrets: inherit`. The workflow uses:

| Secret / Variable           | Purpose                                              |
|-----------------------------|------------------------------------------------------|
| `ADMIN_TASK_APP_ID`         | GitHub App ID used to generate an installation token |
| `ADMIN_TASK_APP_PRIVATE_KEY`| Private key for the GitHub App                       |
| `CI_ARTIFACTORY_USR` *(variable)* | Artifactory username for Docker login          |
| `CI_ARTIFACTORY_PAT`       | Artifactory access token for Docker login            |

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
name: build docker

on:
  workflow_call:

jobs:
  build:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-build-docker.yaml@92d34f6b0ab7238f1a46be3838bc46139e3ca6cc # 1.6.1
    secrets: inherit
    # with:
    #   prerelease-registry: "prerelease.registry.example.com"
    #   release-registry: "release.registry.example.com"
```

This thin caller is invoked from the `ci.yaml` orchestrator, which handles versioning via the `golem-version` action and chains the build-projects job before this one.

## How It Works

The workflow runs a single **build** job, inside the `golem-runner` container:

1. **Input warning** — warns if the ignored `golem-version` input was set.
2. **Checkout & version** — checks out the caller's repository and loads the `version-info` artifact into the environment.
3. **Trust the checkout directory** — marks the workspace as a git safe directory.
4. **Download project artifacts** — downloads the `build-projects` artifact (if available) so pre-built binaries can be copied into images.
5. **Build (PR / non-master)** — runs `gol build images` to validate Dockerfiles without pushing.
6. **Build & push (master)** — on pushes to `master`, builds and publishes to the prerelease or release registry depending on `IS_RELEASE`.
7. **SBOM generation** *(master only)* — generates image-level SBOMs with `gol build sbom --images`.
8. **Artifact upload** *(master only)* — uploads the image SBOMs as the `sbom-images` artifact.

There is **no toolchain-setup step**: Task, the Golem CLI and Syft are all baked into the
runner image at pinned versions. Installing them at run time — for example via
`golem-install` or `anchore/sbom-action/download-syft` — would prepend a different, unpinned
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
