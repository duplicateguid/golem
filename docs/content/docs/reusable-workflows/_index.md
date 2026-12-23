+++
title = "Reusable Workflows and Actions"
description = "What other repositories can call from the Golem repository, which piece to pick, and how Zizmor checks it."
icon = "account_tree"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 420
+++

`duplicateguid/golem` is more than the `gol` CLI. It also serves the GitHub
Actions CI that other repositories run: nine reusable workflows and four
composite actions, versioned and released together with the CLI.

## How the pieces fit

```
ci.yaml in your repository
└── golem-ci.yaml                     uses setup-golem, golem-version
    ├── golem-build-projects.yaml     uses setup-golem
    ├── golem-build-docker.yaml       uses setup-golem
    ├── golem-build-helm.yaml         uses setup-golem
    ├── golem-publish-helm.yaml
    ├── golem-publish-release.yaml    uses golem-release
    └── golem-docs.yaml

golem-pr-check.yaml                   uses golem-pr-check; a job you add yourself
golem-stats.yaml                      a job you add yourself; runs in the golem-runner image
```

`golem-ci.yaml` is the entry point. It looks at what your repository contains and
runs only the stages it needs. Each stage is a workflow you can also call on its
own, and the stages are built from three of the actions.

## Which one to use

| You want | Use |
|----------|-----|
| The whole pipeline, kept up to date for you | [`golem-ci.yaml`](workflows/#the-workflows), written by `gol generate ci`. Start here. |
| The same pipeline with your own jobs or order | [`gol eject ci`](../ci-cd/single-entry-ci/#gol-eject-ci), which calls each stage separately |
| One stage in a workflow you already have | [A single `golem-*.yaml`](workflows/#calling-a-leaf-directly) |
| Only `gol` on the runner | [`setup-golem`](actions/#setup-golem) |
| Only the version number | [`golem-version`](actions/#golem-version), after `setup-golem` |
| Only a GitHub release with files attached | [`golem-release`](actions/#golem-release) |
| Build times and a picture of them in your README | [`golem-stats.yaml`](workflows/#build-stats-in-the-readme) |
| Checked commit messages and version bumps in pull requests | [`golem-pr-check.yaml`](workflows/#pull-request-checks) |
| Only a Hugo site on GitHub Pages | `golem-docs.yaml`, which needs no `gol` |

## Calling them

A workflow is called as a job, an action as a step:

```yaml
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
```

```yaml
steps:
  - uses: duplicateguid/golem/.github/actions/setup-golem@v1
    with:
      github-token: ${{ secrets.GOLEM_TOKEN || github.token }}
```

- **`@v1` moves** to every 1.x release. To stay on one version, use a release tag
  or a commit instead. See the [tag policy](workflows/#tag-policy).
- **The `permissions:` block is a ceiling.** Each job inside takes only what it
  needs. See [Permissions](workflows/#permissions).
- **You do not need to set `GOLEM_TOKEN`.** The Golem repositories are public, so
  the run's own token is enough. See [Common inputs and secret](workflows/#common-inputs-and-secret).

The other workflows in `.github/workflows/` (without the `golem-` prefix) build
Golem itself and are not meant to be called from elsewhere. They are described in
[Golem's Own CI](../ci-cd/golem-own-ci/).

## Pages

- [Reusable Workflows](workflows/): inputs, permissions, artifacts and the tag policy
- [Composite Actions](actions/): inputs and outputs of `setup-golem`,
  `golem-version`, `golem-release` and `golem-pr-check`
- [Zizmor](zizmor/): the security check on all of the above, and how to use it in
  a repository that calls them
