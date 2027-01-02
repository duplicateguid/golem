+++
title = "Golem's Own CI"
description = "The workflows that build, check and release Golem itself, the pull-request checks, and how images, the golem-common chart and releases are published."
icon = "build_circle"
date = "2026-12-16T00:00:00+00:00"
lastmod = "2027-01-02T00:00:00+00:00"
draft = false
toc = true
weight = 200
+++

Golem's own workflows live in `.github/workflows/` next to the
[reusable workflows](../../ci-cd/reusable-workflows/) it offers consumers, and use the
same [composite actions](../../ci-cd/actions/) at the commit under test
(`$/.github/actions/<name>`). Everything that only Golem needs sits on top of
them. The release branch is `main`.

## Workflows

| Workflow | Runs on | What it does |
|----------|---------|--------------|
| `ci.yaml` | push to `main`, pull requests, manual dispatch | The pipeline. A [docs-only change](#docs-only-changes-and-the-required-check) skips the build and publish jobs. A `gate` job decides whether this run publishes (push or dispatch on `main` only); `assert_main_pr_is_ga_shaped` refuses a pull request to `main` whose `version.yaml` carries a prerelease `name:`. Then the jobs below. |
| `build_golem.yml` | called by `ci.yaml` | Builds `gol` from source, computes the version with `golem-version`, and uploads the `golem` artifact. |
| `integration_tests.yml` | called by `ci.yaml` | Integration and golden tests against that build (`setup-golem` in artifact mode). |
| `build_plugin.yaml` | called by `ci.yaml`, once per core-track plugin | Builds a plugin archive with the `gol` from this run. |
| `build_docker.yml` | called by `ci.yaml` | Builds the images and, on a publishing run, pushes them to `ghcr.io/duplicateguid/golem`. |
| `publish_chart.yml` | called by `ci.yaml` on a publishing run | Publishes `helm-charts/golem-common`. |
| `publish_release.yml` | called by `ci.yaml` on a publishing run | Creates the GitHub release and moves the `v<major>` tag. |
| `golem-prune.yaml` | called by `ci.yaml` on a publishing run, after the release | [Deletes old releases and images](#old-versions), or only lists them. |
| `golem-stats.yaml` | called by `ci.yaml` on a publishing run, also after a failure | Saves the times of the runs on `main` and in pull requests, and the security scans of `main`, in the `golem-stats` branch, for the picture in the README. |
| `image-refresh.yml` | Mondays, manual dispatch | Opens the pull request that [releases the images anew](#the-weekly-image-refresh), with the newest Blood and Chainguard bases. |
| `documentation.yaml` | push to `main` under `docs/`, manual dispatch | Builds and deploys this site by calling `golem-docs.yaml`. |
| `consumer-smoke.yml` | pull requests and pushes to `main` that touch `golem-*.yaml` or an action | Runs `golem-ci.yaml` against this repository the way a consumer would, with `golem-source: artifact` and `publish: false`, and asserts the conclusion of each of its jobs. |
| `consumer-smoke-docs.yml` | pull requests to `main` that touch `docs/` or a root `*.md` file | On a docs-only one, runs `golem-ci.yaml` with the released `gol` and asserts that the build stages are skipped, the docs are validated and `CI result` passes. |
| `pr-conventions.yml` | every pull request | The `version.yaml` bump check and the conventional title check. |
| `security-scanning.yml` | every pull request | Semgrep and Trivy. |
| `zizmor.yml` | every pull request | Zizmor on the workflows and actions. |
| `docs-link-check.yml` | called by `ci.yaml` on every pull request and manual dispatch | Builds the site under `/golem/`, checks every internal link and anchor and that every home page feature box has a link, and runs the docs-agreement tests (`tests/integration/docsagreement`). |

### Docs-only changes and the required check

`ci.yaml` has no paths filter, so it reports on every pull request. Its `gate`
job classifies the change with the same
[rule as `golem-ci.yaml`](../../ci-cd/single-entry-ci/#documentation-only-changes) and
plans the jobs. On a docs-only run the build, test, image, chart, release and
stats jobs are skipped; the docs link check still runs on a pull request. It
also runs on a manual dispatch, which is never docs-only.

The last job, **`CI result`**, passes only when `gate` succeeded and every
planned job succeeded. It is the check of `ci.yaml` to require in the ruleset on
`main`. Require it only once `ci.yaml` without the paths filter is on `main`.
Never require the checks of `consumer-smoke.yml` or `consumer-smoke-docs.yml`:
both have a paths filter, so most pull requests never report them.

## The `GOLEM_TOKEN` secret

The build installs the `semver` plugin from `duplicateguid/golem-plugins`. That
repository is public, so the run's `github.token` can read it and no secret is
needed. If it is ever private again, add an Actions secret named `GOLEM_TOKEN`
with read access to it: without one, `gol plugin install` fails with "not found"
and names `GOLEM_TOKEN` as the fix.

## Build images that cannot be pulled

The build images under `images/` are published only by a release from
`main`, so a run before the first release, or one that cannot read the package,
has nothing to pull. A job that needs one pulls it and, when that fails, builds
it from `images/<name>` under the same reference and puts a warning
annotation on the run (`.github/scripts/ensure-build-image.sh`). Only a
`<major>-latest` tag under `ghcr.io/duplicateguid/golem/` is built, and
`golem-runner` never is.

There are two exceptions, which always build from source (`--from-source`) and
attach no warning: `golem-build-helm.yaml`, when it runs on Golem itself, so that
`gol` and the Helm image are from the same commit, and the Python, pnpm and Blood
e2e jobs in `integration_tests.yml`, so that they test the images of the commit.

This holds on every event, publishing runs included: a run that carries the
warning built and tested with an image made from that commit, not with a
published one. The plugin builds hand the image to their Taskfiles in
`GOLEM_BUILD_GO_ARGS`.

Before that pull, the jobs in `build_golem.yml` and `build_plugin.yaml`, and the
`integration` job of `integration_tests.yml`, log in to `ghcr.io` with the run's
`github.token` (`.github/scripts/ghcr-login.sh`, token on stdin), so the packages
can stay private. Those jobs declare `packages: read`, and a called workflow cannot hold
a permission its caller did not grant, so every caller (`ci.yaml`,
`consumer-smoke.yml`) must grant `packages: read` on the calling job or the run
fails at startup. The login never fails a job: with no token, a fork's or
Dependabot's restricted token, or a registry error it leaves a warning and the
image is built from source as above.

`golem-build-helm.yaml` does not log in: it is also called by the ejected
`ci.yaml` and by the `build-helm` job of `golem-ci.yaml`, neither of which
grants a `packages` permission, so asking for one would fail those runs. (The
thin `ci.yaml` grants `packages: write` to `golem-ci.yaml`.) In Golem's own run
it builds the Helm image from source while the package is private.
`golem-build-projects.yaml` is the other first-party pull with no login:
`gol build projects` pulls its build images without one.

## Pull-request checks

### `pr-conventions.yml`

Both checks block the pull request:

- **`version.yaml` bump.** The head `version.yaml` must be newer than the base
  branch's under SemVer precedence. The check is skipped when every changed path
  is under `docs/` or a root `*.md` file (the same set for which `ci.yaml` skips
  its build); any
  doubt runs it. The shell is in `.github/scripts/version-yaml-*.sh` and needs no
  `gol`.
- **Conventional title.** The pull request title must be a conventional commit
  header (`.github/scripts/check-pr-title.sh`).

A summary job posts the outcome as one comment on the pull request.

### `security-scanning.yml`

- **Semgrep** runs the official image, pinned by digest, with public rulesets.
- **Trivy** scans the file system. It is downloaded at a pinned version and its
  archive's sha256 is checked; no third-party Trivy action is used.

Both are **advisory**: findings are reported in the pull request comment and
the job log and do not fail the run. No SARIF is uploaded.

### `zizmor.yml`

Zizmor checks the workflows and actions. A finding **fails** the run. See
[Zizmor](../zizmor/) for how it is set up, how to run it
locally and what to do about a finding.

## Publishing

A publishing run is a push to `main`, or a manual dispatch on `main`.

### Images

`build_docker.yml` builds every image under `images/` and pushes it to
`ghcr.io/duplicateguid/golem/<image>` with its exact version and the floating
tags, using the run's `GITHUB_TOKEN` with `packages: write`. Only the publishing
call is granted `packages: write`. On pull requests it builds with a `pr<N>`
prerelease name and pushes nothing.

Before it publishes anything, and in pull requests too, it tests what it built.
`.github/scripts/smoke-test-images.sh` runs `images/<image>/tests/smoke.sh` on
each image, and `images/_shared/tests/blood-args.test.sh` tests how the Blood
image chooses its compiler. A failure publishes no image. A new image needs an
executable `tests/smoke.sh`; `golem-runner` has its own verify step instead.

### The `golem-common` chart

`publish_chart.yml` packages `helm-charts/golem-common` and pushes it to
`oci://ghcr.io/duplicateguid/golem/charts`. The version is the chart's own
`Chart.yaml` `version:`, not Golem's. A version already in the registry is
skipped; any answer other than a clear "not found" fails the job
(`.github/scripts/publish-chart.sh`).

Consumer charts depend on it like this:

```yaml
dependencies:
  - name: golem-common
    version: 0.1.0
    repository: oci://ghcr.io/duplicateguid/golem/charts
```

See [`helm-charts/golem-common`](https://github.com/duplicateguid/golem/blob/main/helm-charts/golem-common/README.md)
for the templates it defines.

### Releases

`publish_release.yml` refuses to run for anything but `refs/heads/main`. It
also refuses a `version.yaml` that carries a `name:` field, and a build whose
`is_release` is false, so **every publish from `main` is a full release**;
prereleases are never published from it. The version tag must be a plain
`MAJOR.MINOR.PATCH`. It creates the release with `golem-release`. The release carries `gol`, `gol.exe`, the
archives of the core-track plugins the plugin manager's index lists (`golem-plugin-<name>-linux-amd64.tar.gz`) and the
SBOMs; it fails if any of them is missing. On a full release it then moves the
floating major tag (`v1`) to the release commit. Consumers' `@v1` references
follow that tag.

**Build provenance depends on visibility.** GitHub offers artifact
attestations on a personal account's repository only when it is public. The
release step reads the repository's visibility from the event. While
`duplicateguid/golem` is public, as it is now, the attestation is required. While
it was private, up to 1.5.0, the step skipped the attestation, and those releases
stay without one. See
[`gol update`](../../cli-reference/update/#integrity-verification) for how the
CLI handles an unattested release.

### Old versions

After each release, the `prune_versions` job calls
[`golem-prune.yaml`](../../ci-cd/reusable-workflows/#deleting-old-versions), which keeps the newest 20
releases, the newest 20 versions of every image, and the last one of each major. It runs after the
release, so its failure turns the run red but holds nothing back.

It **only lists what it would delete** until the repository variable `PRUNE_OLD_VERSIONS`
(**Settings > Secrets and variables > Actions > Variables**) is `true`. Remove the variable to stop
deleting. A new image must be added to the job's `images`; a test compares them with `images/`.

## The weekly image refresh

Every Monday, `image-refresh.yml` opens a pull request titled `chore: refresh the build images`,
followed by `and move Blood to X.Y.Z` when it does, from the branch `chore/image-refresh`. It raises `patch` in `version.yaml` by one, and moves
`BLOOD_RELEASE` and `BLOOD_SHA256` in `images/build-blood/Dockerfile` to the newest
[Blood](../../languages/blood/) release, if there is a newer one with a Linux x86-64 archive that
passes `gh release verify-asset`. It turns on rebase auto-merge, so the pull request merges once the
required checks pass, and the merge publishes every image on the newest bases, as every merge to
`main` does. The release happens also when Blood has not changed. If Blood cannot be looked up or
verified, the run fails and opens nothing.

- **A pull request still open a week later is replaced** by the next run, and so is one that fell
  behind `main`, which the ruleset does not merge. To replace it sooner, run the workflow by hand.
- **To hold the refresh back, disable the workflow.** Turning off auto-merge on the pull request does
  not hold it: the next run replaces it and turns auto-merge on again.
- **A run can end red after it made its pull request.** That happens when the previous refresh pull
  request was still open, or when the version on `main` has no release tag: its release failed or
  has not finished. So a run started by hand before `main`'s release has finished ends red.

### The GitHub App

Events made with a workflow's own token start no other workflows, so the required checks would never
run on such a pull request. A GitHub App makes the branch and the pull request instead. Set it up
once:

1. Create a GitHub App (your account's **Settings > Developer settings > GitHub Apps**) with no webhook and two
   repository permissions: **Contents** and **Pull requests**, both read and write.
2. Install it on this repository only.
3. Generate a private key for it.
4. Store two repository secrets (the repository's **Settings > Secrets and variables > Actions**):
   `IMAGE_REFRESH_APP_ID`, the App's client ID, and `IMAGE_REFRESH_APP_PRIVATE_KEY`, the whole
   `.pem` file.
5. Keep **Allow auto-merge** and **Allow rebase merging** on.

Until then the run fails and names the missing secrets; other builds are not affected. The App's token
is made in a job that does not run downloaded code: a separate, read-only job handles the Blood
release.

## Base images

Every image takes its Chainguard bases by tag, without a digest, so any build that publishes takes
the newest ones, and a new language version can arrive without a commit. Each release's image SBOMs
list what an image holds. [Builds Run in Containers](../adrs/builds-run-in-containers/#base-images-and-the-weekly-rebuild)
has the reasons.

**To reproduce a CI failure that a moved base caused**, pull the base first, for example
`podman pull cgr.dev/chainguard/go:latest-dev` (or `docker pull`), and then run `gol build images`.
A local build reuses the base that is already in your image store.

### Holding back a base image

Add the digest of a good base after the tag, in the `ARG` or `FROM` line of the image's Dockerfile:

```dockerfile
ARG GO_IMAGE=cgr.dev/chainguard/go:latest-dev@sha256:<digest>
```

The log of the last good build shows the digest it used after each base's name. Several images can
share a base, so search all of `images/` for it. Remove the digest once upstream has fixed the base:
nothing moves it for you.

### A new Python minor version

`golem-helm-build` and `golem-runner` install semgrep with pip from a hash-pinned `semgrep.lock`,
resolved for one Python minor version. When `cgr.dev/chainguard/python:latest-dev` moves to a new one,
regenerate both lock files with the command in each Dockerfile, with the new `--python-version`. If
semgrep's dependencies have no wheels for that version yet, hold the base back until they do.
`build-python` installs hash-pinned tools too, and can need the same.

## Proving the consumer surface

`consumer-smoke.yml` builds `gol` with `build_golem.yml` and calls
`golem-ci.yaml` from this commit with `golem-source: artifact` and
`publish: false`, so a change to the reusable workflows is exercised before it
is released. Its `assert_stages` job reads the conclusion of each job of the
run (`.github/scripts/assert-job-conclusions.sh`): the build stages and
`CI result` succeed, and the publishing stages are skipped.

A docs-only change cannot be forced, because `golem-ci.yaml` takes no input that
skips builds. `consumer-smoke-docs.yml` therefore proves it on each real
docs-only pull request. Its `scope` job stops any pull request that changes
more. A failed or cancelled stage is not staged on GitHub either, as it would
turn the run red; the integration tests run the `CI result` script for both.

Inside `golem-ci.yaml` the other workflows and the actions are referenced as
`$/…`, which GitHub resolves to the commit `golem-ci.yaml` itself comes from, so
the smoke run exercises a changed action too.

## Not yet wired in

- `task -d helm-charts/golem-common test`, the chart's own tests, is not run by any
  workflow.
- Nothing proposes new versions of pins, except that the
  [weekly refresh](#the-weekly-image-refresh) moves the Blood release of `build-blood`. The others are
  raised by hand, including the Semgrep image digest and the Trivy version and sha256 in
  `security-scanning.yml`, and the zizmor pair in `zizmor.yml`, each version
  with its sha256.
- The aqua version `setup-golem` installs is a literal in its `action.yml`. A
  guard test holds it equal to `toolchain/aqua-version.txt`, so a bump of that
  file needs the action raised in the same pull request.
