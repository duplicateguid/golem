+++
title = "golem-install"
description = "Download and install the Golem CLI binary onto a GitHub Actions runner."
icon = "download"
date = "2026-04-28T00:00:00+00:00"
lastmod = "2026-09-24T00:00:00+00:00"
draft = false
toc = true
weight = 10
+++

A composite GitHub Action that downloads and installs the [`gol`](https://github.com/duplicateguid/golem) CLI binary onto the GitHub runner. The binary is cached between runs for faster subsequent installs.

## Inputs

| Name           | Description                                              | Required | Default               |
|----------------|----------------------------------------------------------|----------|-----------------------|
| `github-token` | GitHub token for accessing the Golem repo               | ❌       | `${{ github.token }}` |
| `version`      | Golem version selector (see [Version selectors](#version-selectors)) | ❌ | `4-latest` |

## Version selectors

| `version` | Installs |
|-----------|----------|
| `<major>-latest` (e.g. `1-latest`) | The highest stable release on that major line. |
| `<major>.<minor>-latest` (e.g. `1.2-latest`) | The highest stable patch on that minor line. |
| `<major>.<minor>.<patch>` (e.g. `1.2.1`) | That exact release. Any other tag, such as a prerelease, is also installed exactly. |
| `latest` | The release GitHub marks as Latest, **on any major**. |

A leading `v` is optional on every form. The `-latest` selectors ignore drafts,
prereleases and plugin releases, and compare versions numerically, so `1.10.0`
ranks above `1.9.0`.

The action's default selector is `4-latest`, so set `version` explicitly, for
example `version: "1-latest"`. `latest` crosses majors. A `gol` already on
`PATH`, such as the one baked into `golem-runner`, takes precedence over
`version`.

## Outputs

| Name             | Description                                        |
|------------------|----------------------------------------------------|
| `golem-version` | The resolved Golem release tag that was installed  |

## Features

- **Version pinning** — Install an exact release, or track the newest release on a major or minor line.
- **Caching** — The binary is cached via `actions/cache` so repeated runs with the same version skip the download.
- **Idempotent** — If `gol` is already on `PATH`, the action skips installation entirely and does not check that binary against `version`.
- **PATH integration** — The binary is added to `$GITHUB_PATH`, making `gol` available in all subsequent steps.

## Authentication

> **Important:** The `duplicateguid/golem` repository is private. The default `GITHUB_TOKEN` (`github.token`) is scoped to the _current_ repository and **does not** have access to other repos. You **must** provide a token with `contents: read` permission on `duplicateguid/golem`.

### Recommended: GitHub App Token

Use [`actions/create-github-app-token`](https://github.com/actions/create-github-app-token) to generate a short-lived token with the minimum required permissions:

```yaml
steps:
  - name: Generate GitHub App Token
    id: generate-token
    uses: actions/create-github-app-token@v2
    with:
      app-id: ${{ secrets.ADMIN_TASK_APP_ID }}
      private-key: ${{ secrets.ADMIN_TASK_APP_PRIVATE_KEY }}
      owner: duplicateguid
      repositories: golem

  - name: Install Golem
    uses: duplicateguid/orion-actions/actions/golem-install@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ steps.generate-token.outputs.token }}
```

### Alternative: Personal Access Token (PAT)

```yaml
  - name: Install Golem
    uses: duplicateguid/orion-actions/actions/golem-install@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ secrets.CUSTOM_TOKEN }}
```

## Usage

### Basic

```yaml
steps:
  - name: Checkout
    uses: actions/checkout@v4
    with:
      fetch-depth: 0

  - name: Generate GitHub App Token
    id: generate-token
    uses: actions/create-github-app-token@v2
    with:
      app-id: ${{ secrets.ADMIN_TASK_APP_ID }}
      private-key: ${{ secrets.ADMIN_TASK_APP_PRIVATE_KEY }}
      owner: duplicateguid
      repositories: golem

  - name: Install Golem
    uses: duplicateguid/orion-actions/actions/golem-install@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ steps.generate-token.outputs.token }}
      version: "1-latest"

  - name: Use golem
    run: gol repo-version
```

### Pin to a minor line or an exact version

```yaml
  - name: Install the newest Golem 1.2.x
    uses: duplicateguid/orion-actions/actions/golem-install@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ steps.generate-token.outputs.token }}
      version: "1.2-latest"   # or "1.2.1" for exactly that release
```

### Use with golem-version

The [`golem-version`](../golem-version/) action uses `golem-install` internally — you do not need to call both. However, if you want to pre-install Golem for use across multiple steps, you can call `golem-install` first:

```yaml
  - name: Install Golem
    uses: duplicateguid/orion-actions/actions/golem-install@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
    with:
      github-token: ${{ steps.generate-token.outputs.token }}

  - name: Get Version
    uses: duplicateguid/orion-actions/actions/golem-version@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2

  - name: Custom golem command
    run: gol repo-version --json
```

> **Pinning.** Pin `orion-actions` by commit SHA with a version comment, as in the
> examples above. The `@master` branch can be used for development/testing.
