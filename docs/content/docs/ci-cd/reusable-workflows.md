+++
title = "Reusable Workflows"
description = "The reusable workflows a consuming repository calls from duplicateguid/golem: inputs, permissions, artifacts and the @v1 tag policy."
icon = "account_tree"
date = "2026-12-16T00:00:00+00:00"
lastmod = "2027-01-02T00:00:00+00:00"
draft = false
toc = true
weight = 410
+++

Golem serves its consumer CI from its own repository. A consuming repository
calls:

```text
duplicateguid/golem/.github/workflows/golem-<name>.yaml@v1
```

and the workflows call the [composite actions](../actions/) from the same
repository at the same tag. Golem's own CI uses the same actions and runs
`golem-ci.yaml` against itself (see [Golem's own CI](../../contributing/golem-own-ci/)).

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
[`golem-runner` image](../../contributing/ci-runner-image/) is still built and published for
local and self-hosted use, but it is no longer part of the consumer contract.

`setup-golem` also installs the `semver` plugin, which computes the version, from
`duplicateguid/golem-plugins`. The workflows do not override that.

## Common inputs and secret

`golem-docs.yaml`, `golem-stats.yaml`, `golem-pr-check.yaml` and `golem-prune.yaml` take only `runs-on` of
these. The others accept all:

| Input | Default | Meaning |
|-------|---------|---------|
| `golem-version` | `1-latest` | Release line of `gol` to install: `<major>-latest`, `<major>.<minor>-latest` or an exact `X.Y.Z`. |
| `golem-source` | `release` | `release` downloads `gol`; `artifact` takes it from this run's `golem` artifact (used by Golem's own smoke run). |
| `runs-on` | `ubuntu-latest` | Runner label for every job. |

The one secret is optional:

| Secret | Purpose |
|--------|---------|
| `GOLEM_TOKEN` | Read access to the `duplicateguid/golem` releases and to the plugin releases `setup-golem` installs. Not needed while those repositories are public, as they are now: without it the run's `github.token` is used. |

To set it, pass it by name:

```yaml
    secrets:
      GOLEM_TOKEN: ${{ secrets.GOLEM_TOKEN }}
```

`secrets: inherit` also works, but hands the workflow every secret of your
repository. Do not name a secret in a call to `golem-docs.yaml`, `golem-stats.yaml`,
`golem-pr-check.yaml` or `golem-prune.yaml`: they declare none, and GitHub rejects the call. Image and chart pushes use
the run's own `GITHUB_TOKEN` with `packages: write`; no registry secret is read.

## The workflows

| Workflow | Inputs beyond the common ones | What it does |
|----------|-------------------------------|--------------|
| `golem-ci.yaml` | `publish` (`true`), `chart-drift-check` (`warn`), `post-build-images-task`, `image-registry`, `chart-registry`, `publish-images-ref`, `release-files`, `mise` (`false`), `docs` (`true`), `docs-path` (`docs`) | The single entry: detects the repository shape and runs the stages below, skips the build for a [docs-only change](../single-entry-ci/#documentation-only-changes) and reports one [`CI result`](../single-entry-ci/#requiring-one-check) check. See [Single-Entry CI](../single-entry-ci/). |
| `golem-build-projects.yaml` | `mise` (`false`) | Runs `gol build projects` and uploads the `build-projects` artifact. `mise: true` first installs the tools of your `mise.toml`, for builds that run on the runner instead of in a container. |
| `golem-build-docker.yaml` | `has-projects` (`true`), `post-build-images-task`, `image-registry`, `publish-images-ref`, `publish` (`false`) | Builds the images and, when allowed, publishes them with `gol publish images`. |
| `golem-build-helm.yaml` | `has-projects` (`true`), `expect-chart-inputs` (`false`), `chart-drift-check` (`warn`) | Lints and packages the charts and uploads the `charts` artifact. |
| `golem-publish-helm.yaml` | `chart-registry` | Pushes the packaged charts with `helm push` to an OCI registry. |
| `golem-publish-release.yaml` | `has-projects` (`true`), `expect-project-artifacts` (`false`), `release-files` | Creates the GitHub release with [`golem-release`](../actions/#golem-release). Outputs `skipped` and `release_url`. |
| `golem-docs.yaml` | `deploy` (`true`), `docs-path` (`docs`), `hugo-version` (`0.173.2`), `pagefind-version`, `fail-on-warnings` (`false`) | Builds the Hugo site and deploys it to GitHub Pages. See [Docs sites](#docs-sites). Needs no `gol` and takes neither `golem-version` nor `GOLEM_TOKEN`. |
| `golem-stats.yaml` | `stats-branch` (`golem-stats`) | Saves how long the runs of your workflow took, and what a security scan of their SBOMs counted, in a branch, with an SVG for the README. See [Build stats in the README](#build-stats-in-the-readme). |
| `golem-pr-check.yaml` | `version` (`true`), `commits` (`true`) | Checks the title, the commits and the version of a pull request. Needs no `gol`. See [Pull request checks](#pull-request-checks). |
| `golem-prune.yaml` | `keep` (`20`), `delete` (`false`), `releases` (`true`), `images` | Deletes old releases and old image versions, or only lists them. Needs no `gol`. See [Deleting old versions](#deleting-old-versions). |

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

### Docs sites

`golem-ci.yaml` builds the site in `docs-path` in pull requests and deploys it from the
default branch. With `docs: false` its `CI result` check does not cover the docs
build, and the check of the workflow below must not be required, because its `paths`
filter keeps it from reporting on other pull requests. See
[Requiring one check](../single-entry-ci/#requiring-one-check). For anything beyond the defaults, turn that off with `docs: false` and
call `golem-docs.yaml` from a workflow of your own:

```yaml
name: Docs
on:
  pull_request:
    paths: ['docs/**']
  push:
    branches: [main]
    paths: ['docs/**']

jobs:
  docs:
    uses: duplicateguid/golem/.github/workflows/golem-docs.yaml@v1
    permissions:
      contents: read
      pages: write
      id-token: write
    with:
      deploy: ${{ github.event_name != 'pull_request' }}
      hugo-version: 0.172.4
      pagefind-version: 1.6.0
      fail-on-warnings: true
```

- `hugo-version` is the Hugo version to install. Without it the workflow installs
  0.173.2. A site that needs an older Hugo sets `hugo-version` to that version.
  `golem-ci.yaml` does not pass it on, so its callers set `docs: false` and call this
  workflow as above. Hugo 0.170.0 removed LibSass: from there SCSS is compiled with Dart
  Sass 1.83.0, `transpiler: libsass` is an error and CSS may differ. To keep LibSass, set
  `hugo-version` below 0.170.0.
- `pagefind-version` indexes the built site with [Pagefind](https://pagefind.app). The
  site's own layouts must load its search box.
- `fail-on-warnings` turns every Hugo warning into an error.
- The checkout has the full history, so `enableGitInfo` gives each page the date of its
  last commit.

### Pull request checks

`golem-pr-check.yaml` fails a pull request when its title or the first line of one of its
commits does not follow [Conventional Commits](https://www.conventionalcommits.org), or
when it does not raise the root `version.yaml` above the base branch. One run reports
everything that is wrong.

```yaml
on:
  pull_request:
    types: [opened, synchronize, reopened, edited]   # edited: a new title is checked

jobs:
  pull-request:
    uses: duplicateguid/golem/.github/workflows/golem-pr-check.yaml@v1
    permissions:
      contents: read
      pull-requests: read
```

- `version: false` or `commits: false` turns that check off. The title is always checked.
- Merge commits are left out, and only the first 250 commits are checked.
- A base branch without a `version.yaml` passes. One whose `version.yaml` has no `major`,
  `minor` and `patch` fails, so turn the version check on after the pull request that
  converts it.
- To require it in a ruleset, use the name `pull-request / Commits and version`, where
  `pull-request` is the name of your job.

### Build stats in the README

`golem-stats.yaml` adds one line per run to `runs.jsonl` in a branch of your
repository, and draws `stats.svg` from it, in the look of [`gol stats`](../../plugins/stats/):
the builds of the last 30 days, how many passed, how long they typically take, the
latest 40 as bars, the jobs that are slowest or fail most, and every achievement that CI
runs can earn as a badge. A CI run is saved as one command and names neither its `gol`
nor its images, so Full house, Up to date and Fully covered are only in `gol stats` on a
machine. Only the security row and the security achievements need
[security scans](#security-scans-in-the-stats). Add it as the last job, after the jobs to be
timed:

```yaml
jobs:
  ci:
    uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1
    # ... as generated

  stats:
    needs: ci
    if: ${{ !cancelled() }}   # failed runs count too
    uses: duplicateguid/golem/.github/workflows/golem-stats.yaml@v1
    permissions:
      contents: write   # pushes the stats branch
      actions: read     # reads the times of the jobs
```

Then show the picture in your README:

```markdown
![Builds in the last 30 days](https://github.com/<owner>/<repo>/raw/golem-stats/stats.svg)
```

- Runs on the default branch and in pull requests count. The job runs only on the default branch, so a pull request gets no write access. Its runs are added the next time the default branch builds.
- Runs from forks are left out, because a fork can choose the job names that the picture shows.
- The first run also adds the latest 100 earlier ones that GitHub still has.
- The branch is created by the first run. It holds only `runs.jsonl`, `stats.svg` and, after the first [security scan](#security-scans-in-the-stats), `scans.jsonl`, in one commit that each run replaces, and no workflow runs for it unless yours run for every branch.
- **Whoever can read the repository can read the stats.** They hold job names, times, results, run ids and commits, what the [security scans](#security-scans-in-the-stats) counted, and no logs.
- The job runs in the [`golem-runner` image](../../contributing/ci-runner-image/), which has `gol` and the `stats` plugin. The image is public, so the job needs no login for it.
- The time of a run is the time at least one job was running, so the wait before a rerun does not count.

#### Security scans in the stats

The job also scans the SBOMs of the run, from its `sbom-repo` and `sbom-images` artifacts,
with [`gol validate security`](../../cli-reference/validate/#gol-validate-security), and adds
the result to `scans.jsonl` in the same branch. You change nothing in your workflow, and the
job needs no other permission. A run without these artifacts is not scanned.

Two keys in your [`.golem.yaml`](../../configuration/golem-yaml/#ci-stats-detail) say what
becomes of the scans:

```yaml
stats:
  ci:
    detail: full      # what the stats branch keeps: full (default) or summary
    card: summary     # what stats.svg draws: summary (default) or full
```

| `detail` | In `scans.jsonl`, for the repository and each image |
|----------|------------------------------------------------------|
| `full` (default) | Its name, how many packages it has, how many findings by severity, how many have a fix, and each finding: the advisory id (such as a CVE id), its severity, the package name and version, and the version with the fix |
| `summary` | Its name, how many packages it has, how many findings by severity, and how many have a fix |

| `card` | `stats.svg` |
|--------|-------------|
| `summary` (default) | The builds and every achievement that CI runs can earn as a badge. With scans, also one security row (open findings by severity, how many have a fix, and the age of the last scan) and the security achievements |
| `full` | Every section of `gol stats`, `gol stats security` and `gol stats achievements` |

With `card: full` and `detail: summary`, the sections that need findings are left out.

- A missing file or a missing key means the default. A repository that sets nothing therefore has finding ids and package names in `scans.jsonl`, and not in the picture.
- The file is read at the commit of the run. Re-running an old run applies the settings of that commit to the whole of `scans.jsonl`.
- `scans.jsonl` is kept to the latest 500 scans and 50 MB, because GitHub refuses files over 100 MB: the oldest scans are dropped first, as is a scan that is over 50 MB on its own, and the job shows a warning when it drops for size.
- CI scans in an empty directory without a checkout, so the ignore rules of your repository's `.grype.yaml` are not applied: CI counts can include findings that [`gol validate security`](../../cli-reference/validate/#gol-validate-security) leaves out on a developer's machine.
- With `detail: summary`, a save removes the findings from every record in the file, also from those saved before.
- When `.golem.yaml` cannot be read, also after retries, the job shows a warning and does not scan. It saves the times with the default card and leaves the findings saved before in `scans.jsonl`.
- The log of the job does not show what the scan found.
- The scan never fails the job. When it cannot run, the job shows a warning and saves the times.
- It needs a `golem-runner` image with `gol` 1.18.0 and version 1.3.0 of the `stats` plugin. With an older image the job saves only the times, with a warning. An older `gol` elsewhere in your CI or on a developer's machine [stops on the `stats` key](../../configuration/golem-yaml/#ci-stats-detail).

### Deleting old versions

`golem-prune.yaml` keeps the newest 20 releases and the newest 20 versions of each image you
name, and deletes the older ones. Nothing runs it for you: add it as a job after the one that
publishes.

```yaml
jobs:
  ci:
    uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1
    # ... as generated

  prune:
    needs: ci
    uses: duplicateguid/golem/.github/workflows/golem-prune.yaml@v1
    permissions:
      contents: write   # deletes releases
      packages: write   # deletes image versions
    with:
      images: my-app,my-worker   # without ghcr.io/<owner>/; leave out to prune only releases
      # delete: true             # add it once the list in the log is right
```

- **It deletes nothing until you set `delete: true`.** Without it, the log lists what would go.
- **The last version of every major stays**, however old: the highest release, and the image that
  has the `<major>-latest` tag. So after `2.0.0`, the last `1.x` is still there.
- Releases are ordered by version, and only those tagged `X.Y.Z` or `vX.Y.Z` are counted or
  deleted. Git tags, drafts and prereleases are left alone.
- Images are ordered by the date GitHub last updated them. A prerelease image counts as a version.
  The `<major>.<minor>-latest` tag of a deleted image goes with it.
- **A deleted version cannot be downloaded any more**, also by whoever pinned it. GitHub can
  restore a deleted image version for 30 days, but not a release.
- It does nothing outside the default branch. Both permissions must be granted even when you prune
  only one of the two, or GitHub rejects the call.
- The images must give the repository the admin role. They do when its workflows published them.

## Permissions

Every workflow except `golem-docs.yaml` sets `permissions: {}` at the top and gives each job only what it
needs:

| Job | Permissions |
|-----|-------------|
| detect (in `golem-ci.yaml`) | `contents: read`, `actions: write` |
| `CI result` (in `golem-ci.yaml`) | none |
| build projects, build helm | `contents: read`, `actions: write` |
| build docker | `contents: read`, `actions: write`, `packages: write` |
| publish helm | `contents: read`, `actions: read`, `packages: write` |
| publish release | `contents: write`, `actions: read` |
| stats | `contents: write`, `actions: read` |
| pull request check | `contents: read`, `pull-requests: read` |
| prune | `contents: write` (releases), `packages: write` (images) |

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
declares `actions: read` and `contents: read`, and ends with a `CI result` job);
see
[Single-Entry CI](../single-entry-ci/#gol-eject-ci).
