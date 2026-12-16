+++
title = "golem-publish-helm (workflow)"
description = "Reusable workflow that publishes packaged Helm charts to Artifactory."
icon = "article"
date = "2026-05-08T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 53
+++

A reusable GitHub Actions workflow that publishes pre-packaged Helm chart `.tgz` archives to JFrog Artifactory. It picks the prerelease or release repository based on the `IS_RELEASE` flag set during versioning.

## Inputs

| Name                          | Description                                           | Required | Default                   |
|-------------------------------|-------------------------------------------------------|----------|---------------------------|
| `artifactory-repo-prerelease` | Artifactory repository name for prerelease charts     | ❌       | `helm-prerelease-local`   |
| `artifactory-repo-release`    | Artifactory repository name for release charts        | ❌       | `helm-release-local`      |

## Secrets

The calling workflow must pass secrets with `secrets: inherit`. The workflow uses:

| Secret / Variable           | Purpose                                              |
|-----------------------------|------------------------------------------------------|
| `CI_ARTIFACTORY_PAT`       | Artifactory access token for uploading charts        |
| `ARTIFACTORY_URL` *(variable)* | Base URL of the Artifactory instance              |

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
name: Publish Helm

on:
  workflow_call:

jobs:
  publish:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-publish-helm.yaml@92d34f6b0ab7238f1a46be3838bc46139e3ca6cc # 1.6.1
    secrets: inherit
    # with:
    #   artifactory-repo-prerelease: "helm-prerelease-local"
    #   artifactory-repo-release: "helm-release-local"
```

This thin caller is invoked from the `ci.yaml` orchestrator, which handles versioning and chains the build-helm job before this one.

## How It Works

The workflow runs a single **publish** job:

1. **Load version** — Downloads the `version-info` artifact and loads the version environment variables (including `IS_RELEASE`).
2. **Download charts** — Downloads the `charts` artifact produced by the `golem-build-helm` workflow.
3. **JFrog CLI setup** — Installs and configures the JFrog CLI.
4. **Build upload spec** — Generates a JSON file-spec that maps `artifacts/charts/*.tgz` to either the prerelease or release Artifactory repository, depending on whether this is a release build.
5. **Upload** — Uses `jf rt u` to upload the chart packages to Artifactory.
