+++
title = "Reusable Workflows"
description = "The seven reusable workflows a consuming repository calls from duplicateguid/golem: inputs, permissions, artifacts and the @v1 tag policy."
icon = "account_tree"
date = "2026-12-16T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 406
+++

Golem serves its consumer CI from its own repository. A consuming repository
calls:

```text
duplicateguid/golem/.github/workflows/golem-<name>.yaml@v1
```

and the workflows call the [composite actions](../actions/) from the same
repository at the same tag. Golem's own CI uses the same actions and runs
`golem-ci.yaml` against itself (see [Golem's own CI](../golem-own-ci/)).

## Tag policy

- **`v1`** is the floating major tag. Golem's release workflow moves it to every
  general-availability release on the 1.x line (`git tag -f v1`). Exact release
  tags such as `1.0.0` never move.
- A breaking change to any input, output, secret or required permission is a
  new Golem major and a new tag (`v2`). Adding an optional input is a minor.
- The generated CI writes the tag from the constant `ReusableCIRef`
  (`projects/golem/internal/generators/ci_orchestrator_generator.go`), and
  `gol preflight` reports it as `golem CI ref`.
- Inside these workflows, the actions and the other `golem-*.yaml` files are
  referenced as `$/.github/...`, which resolves to this repository at the called
  workflow's own commit. Pinning a workflow to a commit therefore pins
  everything it uses from this repository. `$/` needs Actions runner 2.336.0 or
  newer; GitHub-hosted runners have it, a self-hosted `runs-on` must be updated.

{{< alert context="warning" >}}
Until the first 1.x release is cut, the `v1` tag does not exist and every `@v1`
reference fails to resolve.
{{< /alert >}}

## Execution model

Every job runs **directly on the runner** named by the `runs-on` input
(default `ubuntu-latest`), not inside a container. Each job that needs `gol`
installs it with [`setup-golem`](../actions/#setup-golem) from a release of
`duplicateguid/golem` (`golem-version`, default `1-latest`). The detect job in
`golem-ci.yaml` installs `gol` only; the stage jobs also install the pinned
toolchain (`toolchain: tools`).

The reason is that `gol build` starts sibling containers that bind-mount the
workspace. Inside a GitHub `container:` job there is no Docker socket and the
workspace path is not the host path. The
[`golem-runner` image](../ci-runner-image/) is still built and published for
local and self-hosted use, but it is no longer part of the consumer contract.

{{< alert context="warning" >}}
`setup-golem` installs the `semver` plugin by default and the workflows do not
override it. That plugin has no release yet, so until it has one every job that
installs `gol` fails at plugin install (see
[`setup-golem`](../actions/#setup-golem)).
{{< /alert >}}

## Common inputs and secret

Every workflow except `golem-docs.yaml` accepts:

| Input | Default | Meaning |
|-------|---------|---------|
| `golem-version` | `1-latest` | Release line of `gol` to install: `<major>-latest`, `<major>.<minor>-latest` or an exact `X.Y.Z`. |
| `golem-source` | `release` | `release` downloads `gol`; `artifact` takes it from this run's `golem` artifact (used by Golem's own smoke run). |
| `runs-on` | `ubuntu-latest` | Runner label for every job. |

The one secret is optional:

| Secret | Purpose |
|--------|---------|
| `GOLEM_TOKEN` | Read access to the `duplicateguid/golem` releases and to the plugin releases `setup-golem` installs. Needed while those repositories are private: a consumer's `GITHUB_TOKEN` cannot read another private repository. Without it the run's `github.token` is used. |

While `duplicateguid/golem` is private, the token is not enough on its own: in `duplicateguid/golem`, **Settings → Actions → General → Access** must be set to allow access from repositories owned by the user, and only repositories with the same owner can call the reusable workflows and actions.

The caller passes it by name:

```yaml
    secrets:
      GOLEM_TOKEN: ${{ secrets.GOLEM_TOKEN }}
```

`secrets: inherit` also works, but hands the workflow every secret of your
repository. Do not name a secret in a call to `golem-docs.yaml`: it declares none,
and GitHub rejects the call. Image and chart pushes use
the run's own `GITHUB_TOKEN` with `packages: write`; no registry secret is read.

## The workflows

| Workflow | Inputs beyond the common ones | What it does |
|----------|-------------------------------|--------------|
| `golem-ci.yaml` | `publish` (`true`), `chart-drift-check` (`warn`), `post-build-images-task`, `image-registry`, `chart-registry`, `publish-images-ref`, `release-files`, `docs-path` (`docs`) | The single entry: detects the repository shape and runs the stages below. See [Single-Entry CI](../single-entry-ci/). |
| `golem-build-projects.yaml` | none | Runs `gol build projects` and uploads the `build-projects` artifact. |
| `golem-build-docker.yaml` | `has-projects` (`true`), `post-build-images-task`, `image-registry`, `publish-images-ref`, `publish` (`false`) | Builds the images and, when allowed, publishes them with `gol publish images`. |
| `golem-build-helm.yaml` | `has-projects` (`true`), `expect-chart-inputs` (`false`), `chart-drift-check` (`warn`) | Lints and packages the charts and uploads the `charts` artifact. |
| `golem-publish-helm.yaml` | `chart-registry` | Pushes the packaged charts with `helm push` to an OCI registry. |
| `golem-publish-release.yaml` | `has-projects` (`true`), `expect-project-artifacts` (`false`), `release-files` | Creates the GitHub release with [`golem-release`](../actions/#golem-release). Outputs `skipped` and `release_url`. |
| `golem-docs.yaml` | `deploy` (`true`), `docs-path` (`docs`), `hugo-version` | Builds the Hugo site and deploys it to GitHub Pages. Needs no `gol` and takes neither `golem-version` nor `GOLEM_TOKEN`. |

Artifact names are part of the contract: `version-info`, `build-projects`,
`chart-inputs`, `charts`, `sbom-repo`, `sbom-images`.

### Publishing images

`golem-build-docker.yaml` publishes only when `publish` is true and the run is
a push (or manual dispatch) on the repository's default branch, or on the exact
ref named by `publish-images-ref`, which may publish only a prerelease version.
It logs in with the run's token and publishes to `image-registry`, which
defaults to `ghcr.io/<owner>`. **Only `ghcr.io/<owner>` paths are accepted**; any
other registry fails the job when it would publish.

### Publishing charts

`golem-publish-helm.yaml` pushes to `chart-registry`, which defaults to
`oci://ghcr.io/<owner>/charts` and must start with `oci://`. `helm` must be on
the runner's `PATH`; it is on GitHub's hosted Ubuntu runners.

## Permissions

Every workflow except `golem-docs.yaml` sets `permissions: {}` at the top and gives each job only what it
needs:

| Job | Permissions |
|-----|-------------|
| detect (in `golem-ci.yaml`) | `contents: read`, `actions: write` |
| build projects, build helm | `contents: read`, `actions: write` |
| build docker | `contents: read`, `actions: write`, `packages: write` |
| publish helm | `contents: read`, `actions: read`, `packages: write` |
| publish release | `contents: write`, `actions: read` |

`golem-docs.yaml` declares no `permissions:` of its own. Its jobs inherit what
the caller grants, so the caller must grant `pages: write` and `id-token: write`
for the deploy to work.

Build projects and build helm ask for no `packages` permission, so a caller that
grants them none keeps working; only build docker and publish helm need
`packages: write`. Golem's own `build_golem.yml`, `build_plugin.yaml` and
`integration_tests.yml` do ask for it, to pull private build images with the
run's token: a caller of those must grant `packages: read` on the calling job.

The caller's grant is a ceiling: `actions: write`, `contents: write`,
`packages: write`, `pages: write`, `id-token: write`. The generated `ci.yaml`
grants exactly that.

## Calling a leaf directly

Each leaf can be called on its own. Pass the version through `version-info`
first: the leaves expect the artifact that `golem-version` uploads.

```yaml
jobs:
  set_version:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      actions: write   # golem-version uploads the version-info artifact
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7
        with:
          persist-credentials: false
          fetch-depth: 0
      - uses: duplicateguid/golem/.github/actions/setup-golem@v1
        with:
          version: 1-latest
          github-token: ${{ secrets.GOLEM_TOKEN || github.token }}
      - uses: duplicateguid/golem/.github/actions/golem-version@v1

  build_projects:
    needs: set_version
    uses: duplicateguid/golem/.github/workflows/golem-build-projects.yaml@v1
    secrets:
      GOLEM_TOKEN: ${{ secrets.GOLEM_TOKEN }}
    permissions:
      contents: read
      actions: write
```

`gol eject ci` writes this layout for every stage (its `set_version` job
inherits the workflow-level `contents: read` instead of declaring its own
block); see
[Single-Entry CI](../single-entry-ci/#gol-eject-ci).
