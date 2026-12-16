+++
title = "golem-version"
description = "Install Golem and compute the next version tag for a repository."
icon = "tag"
date = "2026-04-28T00:00:00+00:00"
lastmod = "2026-09-24T00:00:00+00:00"
draft = false
toc = true
weight = 20
+++

A composite GitHub Action that installs the `gol` CLI and runs `gol repo-version` to produce version information for the current repository.

If a `version-info` artifact already exists in the workflow run (e.g. from a previous job), the action loads the cached values instead of downloading Golem again.

## Inputs

| Name               | Description                                                                                              | Required | Default               |
|--------------------|----------------------------------------------------------------------------------------------------------|----------|-----------------------|
| `github-token`     | GitHub token for accessing the Golem repo                                                               | ❌       | `${{ github.token }}` |
| `golem-version`   | Golem version selector passed to [`golem-install`](../golem-install/#version-selectors) (e.g. `1-latest`, `1.2-latest`, `1.2.1`) | ❌       | `4-latest`            |
| `prerelease-name`  | Force a prerelease identifier (e.g. `alpha`). Ignored if `version.yaml` already has a `name` field.     | ❌       | `""`                  |

> The action's default selector is `4-latest`, so set `golem-version` explicitly,
> for example `golem-version: "1-latest"`.

## Outputs

| Name          | Description                                                                                                                              |
|---------------|------------------------------------------------------------------------------------------------------------------------------------------|
| `version_tag` | The computed version tag from `gol repo-version`                                                                                      |
| `is_release`  | `true` if on the default branch and the version is a clean semver (no prerelease suffix), `false` otherwise |

> **This `is_release` is re-derived, not mintaka's.** The action runs `gol repo-version`
> without `--json` and computes `is_release` in shell from the branch name and the tag's shape. It
> does not read mintaka's `is_release` field, so the two can disagree, for example on a release cut
> from a non-default branch. Golem's own pipeline does not use this action: `build_golem.yml`
> reads `is_release` from `gol repo-version --json` and rejects a non-boolean value, and
> `publish_release.yml` refuses to publish if that value disagrees with the release path.

### Environment Variables

The action sets the following variables in `GITHUB_ENV` for downstream steps:

| Variable      | Description                                |
|---------------|--------------------------------------------|
| `VERSION_TAG` | The version tag from `gol repo-version` |
| `IS_RELEASE`  | `true` or `false`                          |

### Artifacts

A `version-info` artifact is uploaded containing a `version.env` file with:

```
VERSION_TAG=<version>
IS_RELEASE=<true|false>
```

This artifact can be downloaded in subsequent jobs or workflows. When the action is called again in a later job within the same run it automatically detects this artifact, loads the cached values into `GITHUB_ENV`, and skips the Golem download.

## Usage

### Basic usage

```yaml
steps:
  - name: Checkout
    uses: actions/checkout@v4
    with:
      fetch-depth: 0

  - name: Get Version
    id: version
    uses: duplicateguid/orion-actions/actions/golem-version@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ secrets.CUSTOM_TOKEN }}

  - name: Use version (env vars)
    run: |
      echo "VERSION_TAG=$VERSION_TAG"
      echo "IS_RELEASE=$IS_RELEASE"

  - name: Use version (step outputs)
    run: |
      echo "version_tag=${{ steps.version.outputs.version_tag }}"
      echo "is_release=${{ steps.version.outputs.is_release }}"
```

### Multi-job usage (artifact caching)

```yaml
jobs:
  version:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - name: Get Version
        id: version
        uses: duplicateguid/orion-actions/actions/golem-version@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          github-token: ${{ secrets.CUSTOM_TOKEN }}

  build:
    needs: version
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: Get Version (uses cached artifact)
        uses: duplicateguid/orion-actions/actions/golem-version@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
        with:
          github-token: ${{ secrets.CUSTOM_TOKEN }}
      - name: Build
        run: |
          echo "Building $VERSION_TAG"
          echo "Is release: $IS_RELEASE"
```

### Force a prerelease identifier

```yaml
  - name: Get Version
    uses: duplicateguid/orion-actions/actions/golem-version@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ secrets.CUSTOM_TOKEN }}
      prerelease-name: alpha
```

> **Pinning.** Pin `orion-actions` by commit SHA with a version comment, as in the
> examples above. The `@master` branch can be used for development/testing.
