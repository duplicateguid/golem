+++
title = "CI/CD Integration"
description = "Run Golem in GitHub Actions with the generated ci.yaml, or call its reusable workflows and actions from your own."
icon = "sync"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2027-01-02T00:00:00+00:00"
draft = false
toc = true
weight = 400
+++

Golem gives your repository a GitHub Actions pipeline. It is one short `ci.yaml` that calls the
reusable workflows in `duplicateguid/golem` at the floating `v1` tag, so improvements reach you
without regenerating anything.

1. **Run `gol generate ci`.** On GitHub it writes a thin `ci.yaml` that calls
   `golem-ci.yaml@v1`. `gol generate all` also writes a docs site, which CI then tries to publish; see
   [step 4 of the GitHub Actions guide](../guides/setting-up-github-actions/#4-decide-about-docs).
2. **Push.** Each job installs `gol` from a release and runs the stages your
   repository's shape needs.

## Which piece to use

| You want | Use |
|----------|-----|
| The whole pipeline, kept up to date for you | [`golem-ci.yaml`](reusable-workflows/#the-workflows), written by `gol generate ci`. Start here. |
| The same pipeline with your own jobs or order | [`gol eject ci`](single-entry-ci/#gol-eject-ci), which calls each stage separately |
| One stage in a workflow you already have | [A single `golem-*.yaml`](reusable-workflows/#calling-a-leaf-directly) |
| Only `gol` on the runner | [`setup-golem`](actions/#setup-golem) |
| Only the version number | [`golem-version`](actions/#golem-version), after `setup-golem` |
| Only a GitHub release with files attached | [`golem-release`](actions/#golem-release) |
| Build times and a picture of them in your README | [`golem-stats.yaml`](reusable-workflows/#build-stats-in-the-readme) |
| Checked commit messages and version bumps in pull requests | [`golem-pr-check.yaml`](reusable-workflows/#pull-request-checks) |
| Old releases and images deleted after each release | [`golem-prune.yaml`](reusable-workflows/#deleting-old-versions) |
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
  or a commit instead. See the [tag policy](reusable-workflows/#tag-policy).
- **The `permissions:` block is a ceiling.** Each job inside takes only what it
  needs. See [Permissions](reusable-workflows/#permissions).
- **You do not need to set `GOLEM_TOKEN`.** The Golem repositories are public, so
  the run's own token is enough. See [Common inputs and secret](reusable-workflows/#common-inputs-and-secret).

The other workflows in `.github/workflows/` (without the `golem-` prefix) build
Golem itself and are not meant to be called from elsewhere. They are described in
[Golem's Own CI](../contributing/golem-own-ci/).

## Pages

- [Single-Entry CI Contract](single-entry-ci/): the generated `ci.yaml`, what it
  runs, ejection, and moving CI generated against the old shared repositories
- [Reusable Workflows](reusable-workflows/): inputs, permissions, artifacts and the tag policy
- [Composite Actions](actions/): inputs and outputs of `setup-golem`,
  `golem-version`, `golem-release`, `golem-pr-check` and `golem-prune-releases`
- [Mandatory tool preflight](mandatory-tool-preflight/): the tools a command needs, and
  their supported versions
- [Installing the Toolchain](../getting-started/installation/#installing-the-toolchain): install those tools
- [aqua onboarding](aqua-onboarding/): which aqua version Golem installs, and tools that are not found
- [Zizmor](zizmor/): check your own repository's workflows

## Other CI systems

Nothing in the CLI depends on GitHub Actions. On any CI system with Docker,
install `gol`, run `gol repo-version` for the version, then the `gol build`,
`gol validate` and `gol publish` commands. With `CI=true` the
[tool preflight](mandatory-tool-preflight/) fails instead of warning.

Credentials for publishing go in with `--user` and `--token`, or the
`CI_ARTIFACTORY_USR` and `CI_ARTIFACTORY_PAT` environment variables (see
[`gol publish`](../cli-reference/publish/)).

## Artifacts

Golem writes build outputs to the `artifacts/` directory:

```
artifacts/
├── charts/      # Helm chart packages (.tgz)
├── sboms/       # Software Bill of Materials
├── sarif/       # Security scan results (SARIF format)
│   └── security/
└── projects/    # Project output
    └── <name>/  # such as a Go binary
```

Collect these after the pipeline runs.

The repository SBOM in `artifacts/sboms/` describes the checked-out source and the current build
output. Linked worktrees and build output left by earlier runs, which matters on a runner that
keeps its workspace, are [skipped](../cli-reference/build/#what-a-repository-scan-skips). Add
files to `artifacts/projects/` after `gol build`, not before it, or they can be skipped as stale.
