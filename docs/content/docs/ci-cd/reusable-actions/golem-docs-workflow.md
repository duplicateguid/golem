+++
title = "golem-docs (workflow)"
description = "Reusable workflow that builds a Hugo docs site and deploys it to GitHub Pages."
icon = "article"
date = "2026-04-28T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 40
+++

A reusable GitHub Actions workflow that builds a Hugo docs site and, by default, deploys it to GitHub Pages. It installs Hugo Extended and Dart Sass, builds the site with minification enabled, and deploys the output to Pages.

## Inputs

| Name           | Description                                          | Required | Default   |
|----------------|------------------------------------------------------|----------|-----------|
| `hugo-version` | Hugo version to install (e.g. `0.163.0`)             | ❌       | `0.163.0` |
| `docs-path`    | Path to the docs directory relative to repo root     | ❌       | `docs`    |
| `deploy`       | Publish the built site to GitHub Pages               | ❌       | `true`    |

> `hugo-version` is **optional**, not required — earlier revisions of this page said
> otherwise. Omit it to get the default.

### Build-only mode (`deploy: false`)

Set `deploy: false` to validate the Hugo build **without** publishing — the intended mode
for a `pull_request` check. The deploy job is skipped, the GitHub Pages API is never
called, the Pages concurrency group is never joined, and the calling job needs no
permission beyond `contents: read`.

The site is still built with the same flags and still packaged with
`upload-pages-artifact`, so a build that produces no output fails the check rather than
passing silently.

## Permissions

For the default `deploy: true`, the calling workflow (or job) must grant:

```yaml
permissions:
  contents: read
  pages: write
  id-token: write
```

With `deploy: false`, `contents: read` alone is sufficient.

## Usage

Add a workflow file to your repository (e.g. `.github/workflows/documentation.yaml`):

```yaml
name: Deploy docs site to Pages

on:
  push:
    paths:
      - "docs/**"
    branches:
      - master
  workflow_dispatch:

jobs:
  docs:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-docs.yaml@57779a2c7578f384460aee1989a4389152d9f855 # 2.2.1
    secrets: inherit
    with:
      hugo-version: "0.163.0"   # optional, defaults to "0.163.0"
      # docs-path: "docs"       # optional, defaults to "docs"
    permissions:
      contents: read
      pages: write
      id-token: write
```

> **Secrets (`2.x`).** Both modes mint a GitHub App token from `ADMIN_TASK_APP_ID` and
> `ADMIN_TASK_APP_PRIVATE_KEY` to install the Alnitak plugin, so every direct caller must pass
> `secrets: inherit` (or both secrets by name), even with `deploy: false`. Pull requests from forks
> and Dependabot do not receive these secrets and fail at the token mint.

## How It Works

The reusable workflow runs two jobs:

1. **build** — Installs the docs toolchain (Hugo Extended and Dart Sass), checks out the caller's repository, configures GitHub Pages, optionally installs Node.js dependencies, builds the docs site, and uploads the result as a Pages artifact.
2. **deploy** — Deploys the uploaded artifact to the `github-pages` environment. **Skipped entirely when `deploy` is `false`.**

### Build Details

- Uses **Hugo Extended** (required for Sass/SCSS support)
- Installs **Dart Sass** via snap
- Runs `npm ci` if a `package-lock.json` or `npm-shrinkwrap.json` is present
- Builds with `--gc --minify` and sets `HUGO_ENVIRONMENT=production`
- Timezone is set to `America/Toronto`

### Pull-request validation

To validate docs on pull requests without publishing, call the same workflow with
`deploy: false`:

```yaml
on:
  pull_request:
    paths:
      - "docs/**"

jobs:
  docs:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-docs.yaml@57779a2c7578f384460aee1989a4389152d9f855 # 2.2.1
    secrets: inherit
    with:
      deploy: false
    permissions:
      contents: read
```
