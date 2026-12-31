+++
title = "Making a release"
description = "Turn the version in version.yaml into a published release, and start the next one."
icon = "new_releases"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 160
+++

**What you end up with:** a GitHub release with its tag, notes and files, and images and charts with the same
version.

A release is a change to `version.yaml` that reaches `main`. You create no tag: CI does.

## What you need first

- CI that publishes, from [Setting up GitHub Actions](../setting-up-github-actions/).
- The `semver` plugin: `gol plugin install semver`.

## 1. Know what the next push would publish

```bash
gol repo-version
```

```text
0.1.0-dev.1.h6af4e8a
```

The suffix is there because `version.yaml` has a `name`:

```yaml
major: 0
minor: 1
patch: 0
name: dev
```

With a `name`, each push to `main` publishes a prerelease, and CI deletes the previous prerelease of
`0.1.0` from GitHub, so only the newest is listed. [Versioning](../../configuration/versioning/#how-it-works)
explains the parts of the suffix.

## 2. Take the name out

On a branch, delete the `name` line and check the result:

```bash
gol repo-version
```

```text
0.1.0
```

If tools expect tags like `v0.1.0`, add
[`tagPrefix: v`](../../configuration/versioning/#how-it-works).

## 3. Merge it into `main`

Commit the change, open a pull request and merge it. CI builds everything under the new version, publishes
the images and charts, and creates the release last. This is `publish-release` in
[the run that released network-atlas v0.4.1](https://github.com/duplicateguid/network-atlas/actions/runs/52863613733):

```text
Tag v0.4.1 does not exist; proceeding with the release.
Looking for prereleases matching 'v0.4.1-*' other than 'v0.4.1'.
Removed 0 superseded prerelease(s) for v0.4.1.
Created release v0.4.1: https://github.com/duplicateguid/network-atlas/releases/tag/v0.4.1
```

## 4. Start the next version

Raise the version in the next pull request. Do not leave the released one in place:

```yaml
major: 0
minor: 2
patch: 0
name: dev
```

You can also work without prereleases, as network-atlas does: leave `name` out for good and raise the
version in every pull request. Each merge is then a release. The
[pull request check](../../ci-cd/reusable-workflows/#pull-request-checks) fails a pull request that forgot.

## Check it

```bash
gh release view v0.4.1 --repo duplicateguid/network-atlas
```

```text
title:	v0.4.1
tag:	v0.4.1
draft:	false
prerelease:	false
author:	github-actions[bot]
url:	https://github.com/duplicateguid/network-atlas/releases/tag/v0.4.1
asset:	network-atlas
asset:	network-atlas-v0.4.1-sbom.spdx.json
--
## What's Changed

- fix(ui): repair Suggest again, bulk accept and dialogs (#52)
```

(Some lines are left out.) The notes are the first lines of the commits since the previous release, so write
them for the people who read releases. The files are everything the projects wrote to `artifacts/projects/`,
except test results, and the SBOMs. To attach only some of them, as network-atlas does, set `release-files` in
`ci.yaml`:

```yaml
    with:
      release-files: |
        artifacts/projects/hello/hello
        artifacts/projects/hello/hello.exe
```

{{< callout type="info" >}}
Steps 1 and 2 were run for this guide. The rest is taken from the linked run and its release, which has no
images or charts.
{{< /callout >}}

## What goes wrong

| What you see | Why, and what to do |
|--------------|---------------------|
| `Tag 0.1.0 already exists; skipping release creation.`, in a green run | `version.yaml` was not raised. The run creates no release, but **it still pushes the images and charts again under the released version**. Raise the version in every pull request that changes code |
| No release, and no such warning | A build stage failed, or the change was [documentation only](../../ci-cd/single-entry-ci/#documentation-only-changes) |
| `release-files pattern '...' matched no file` | The pattern is relative to the repository root, and binaries are in `artifacts/projects/<name>/` |
| A release came out by mistake | Do not reuse its version, because others may have downloaded it. Raise the version and release again |

## Reference

- [Versioning](../../configuration/versioning/) and [`version.yaml`](../../configuration/version-yaml/)
- [`golem-release`](../../ci-cd/actions/#golem-release): the action that creates the release
- [Image tags](../../cli-reference/publish/#gol-publish-images) of releases and prereleases
