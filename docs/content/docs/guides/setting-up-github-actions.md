+++
title = "Setting up GitHub Actions"
description = "From a repository that builds on your machine to a pipeline that publishes its images and charts."
icon = "conveyor_belt"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 150
+++

**What you end up with:** every pull request is built and checked, and every push to `main` also
publishes your images and charts to GitHub's registry and creates a GitHub release.

## What you need first

- A repository on GitHub that [`gol build`](../../cli-reference/build/) builds on your machine.
- A `version.yaml` in its root, with a `name` such as `dev`, so that the first push to `main` publishes a
  prerelease and not a full release. See [Making a release](../making-a-release/).
- No secret and no token. The run's own token is enough to
  [download Golem](../../ci-cd/single-entry-ci/#secrets) and to publish.

## 1. See what CI will build

```bash
gol ci detect
```

```json
{"has-projects":true,"has-containers":true,"has-charts":true,"docker-needs-projects":true,"prerelease-registry":"","release-registry":"","helm-charts-dir":"helm-charts"}
```

CI runs the same command and leaves out the stages that have nothing to build. If something of yours
shows `false`, it is not where Golem looks: see
[Repository Layout](../../getting-started/repository-layout/).

## 2. Generate the workflow

```bash
gol generate ci
```

```text
  Generating ci.yaml orchestrator workflow
  ✓ Created /home/you/hello/.github/workflows/ci.yaml
```

The file is short, and it is yours: Golem does not overwrite it.
[The generated file](../../ci-cd/single-entry-ci/#the-generated-file) shows all of it. Check that the
branch under `push:` is your default branch.

## 3. Choose where images and charts go

Without a setting, an image from `images/api` goes to `ghcr.io/<owner>/api`. The name does not hold the
repository, so two repositories of the same owner that both have an image `api` would use the same
place. To keep them apart, add the last two lines under `with:` in `ci.yaml`, in lower case:

```yaml
    with:
      golem-version: 1-latest
      image-registry: ghcr.io/<owner>/<repo>
      chart-registry: oci://ghcr.io/<owner>/<repo>/charts
```

CI can publish images only [to `ghcr.io/<owner>`](../../ci-cd/reusable-workflows/#publishing-images)
or a path below it.

This does not change your own machine, and `registries.push` in your `config.yaml` does not reach CI. For
`gol publish images` on your machine, pass `--registry` or
[set `registries.push`](../../cli-reference/publish/#registry-resolution).

## 4. Decide about `docs/`

CI treats a `docs/` directory as a Hugo site: it builds the site in pull requests and deploys it to GitHub
Pages from `main`. `gol generate all` creates such a site, so you may have one without having asked for it.

| Your `docs/` | Do this |
|--------------|---------|
| Missing | Nothing |
| A Hugo site you want published | In the repository's **Settings**, under **Pages**, set the source to **GitHub Actions** before the first push to `main` |
| Anything else | Add `docs: false` under `with:` |

## 5. Open a pull request

Commit `ci.yaml` on a branch, push it and open a pull request. These are the checks of
[a pull request in network-atlas](https://github.com/duplicateguid/network-atlas/actions/runs/52862894558),
a repository with one project, no images, no charts and `docs: false`:

```text
ci / detect                  pass      15s
ci / build-projects / build  pass      4m14s
ci / build-docker            skipping  0
ci / build-helm              skipping  0
ci / publish-helm            skipping  0
ci / publish-release         skipping  0
ci / docs                    skipping  0
ci / docs-validate           skipping  0
ci / CI result               pass      3s
```

A skipped stage is one that your repository or this event does not need. A pull request publishes nothing.

## 6. Merge it

The push to `main` runs the same stages, then publishes:

| Stage | Publishes |
|-------|-----------|
| `build-docker` | The images, [with these tags](../../cli-reference/publish/#gol-publish-images) |
| `publish-helm` | The charts, under the version of the run |
| `publish-release` | A GitHub release with the project output and the SBOMs. See [Making a release](../making-a-release/) |

## 7. Require the check

Add `ci / CI result` to a ruleset for `main`, so that a pull request cannot be merged while it fails. It is
the only check to require: [Requiring one check](../../ci-cd/single-entry-ci/#set-it-up-in-this-order)
has the steps.

## Check it

```bash
gh run list --branch main --limit 1
gh release list --limit 1
docker pull ghcr.io/<owner>/<repo>/<image>:latest-dev
```

`latest-dev` is the tag of a prerelease. A release has `<major>-latest` instead.

{{< callout type="info" >}}
The commands in steps 1 and 2 were run for this guide. The checks in step 5 are from the linked run. The
image and chart stages, step 3 and the `docker pull` are described from the workflows and were not run for it.
The rows on a denied push and on private packages in [What goes wrong](#what-goes-wrong) describe GitHub's behaviour and were not tried.
{{< /callout >}}

## What goes wrong

| What you see | Why, and what to do |
|--------------|---------------------|
| `GitHub Pages is not enabled for <owner>/<repo>` | You have a `docs/` directory. See [step 4](#4-decide-about-docs) |
| `image-registry must be a ghcr.io/<owner> path` | CI publishes images only to GitHub's registry. For another one, publish from a job of your own |
| The push of an image is denied | A package of that name may belong to another repository. Use a path with the repository in it, as in [step 3](#3-choose-where-images-and-charts-go) |
| You cannot pull the image without logging in | GitHub makes a new package private. Change it in [the package's settings](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility) |
| The run is green but nothing was built | The change was [documentation only](../../ci-cd/single-entry-ci/#documentation-only-changes) |
| The run is green but there is no new release | The version was released before. See [Making a release](../making-a-release/#what-goes-wrong) |

## Reference

- [CI/CD Integration](../../ci-cd/): which workflow or action to use for what
- [Reusable Workflows](../../ci-cd/reusable-workflows/): every input and permission
- [`gol eject ci`](../../ci-cd/single-entry-ci/#gol-eject-ci): when you need jobs between the stages
