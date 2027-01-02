+++
title = "Composite Actions"
description = "setup-golem, golem-version, golem-release, golem-pr-check and golem-prune-releases: the composite actions in duplicateguid/golem that the reusable workflows use."
icon = "extension"
date = "2026-12-16T00:00:00+00:00"
lastmod = "2027-01-02T00:00:00+00:00"
draft = false
toc = true
weight = 420
+++

The actions live under `.github/actions/` in `duplicateguid/golem`. A consuming
repository calls them as
`duplicateguid/golem/.github/actions/<name>@v1`; Golem's own workflows call
them as `$/.github/actions/<name>`, so they run at the commit under test. The
shell behind each action sits next to its `action.yml`.

## `setup-golem`

Puts `gol` on `PATH`, sets `GOLEM_BOOTSTRAP` to its absolute path (the
taskfile builds with the binary it names), and optionally installs plugins and
the toolchain.

| Input | Default | Meaning |
|-------|---------|---------|
| `source` | `release` | `release`: download `gol` from a release of `duplicateguid/golem`. `artifact`: take it from the artifact `artifact-name` uploaded earlier in the run. |
| `version` | `1-latest` | Release mode only. `<major>-latest`, `<major>.<minor>-latest` or an exact `X.Y.Z`; a leading `v` is accepted. A `gol` already on `PATH` is used as it is. |
| `artifact-name` | `golem` | Artifact mode only. |
| `plugins` | `semver` | Whitespace-separated plugin names installed with `gol plugin install <name>`. Empty installs none. |
| `toolchain` | `none` | `tools`: install the `tools` plugin and run `gol tools install`, installing aqua first when it is absent. Later steps get `AQUA_GLOBAL_CONFIG`, `AQUA_POLICY_CONFIG` and aqua's `bin` directory on `PATH`. `none`: the caller provides the toolchain. |
| `plugin-sync` | `auto` | Whether to run `gol plugin sync` after the plugins are installed, so the versions pinned in the repository's `.golem/plugins.lock` are the ones that run. `auto`: when the lock exists, so check the repository out first. `always`: every time; a missing lock fails the step. `never`: not at all. |
| `github-token` | `github.token` | Token for the release and plugin downloads, exported as `GH_TOKEN`. The default is enough, because the Golem repositories are public. |

Outputs: `golem-path` (absolute path of `gol`) and `golem-version` (the
`.version` from `gol version --json`).

The reusable workflows call it with `toolchain: tools`. Golem's own CI calls it
in artifact mode with `toolchain: none` and installs its toolchain with its own
aqua steps.

## `golem-version`

Computes the repository version with `gol repo-version --json`. `gol` must
already be on `PATH` (run `setup-golem` first); otherwise the step fails and
names `setup-golem`.

| Input | Default | Meaning |
|-------|---------|---------|
| `prerelease-name` | `""` | Passed as `--prerelease-name`. |
| `artifact-name` | `version-info` | Name of the artifact holding `version.env`. Empty skips the upload. |

Outputs: `version_tag`, `base_version`, `is_release`.

It writes `version.env` with `VERSION_TAG`, `BASE_VERSION` and `IS_RELEASE`,
exports the same three to later steps, and uploads the file. The reusable
workflows download `version-info` instead of computing the version again, so
every job in a run builds the same version.

## `golem-release`

Creates a GitHub release for `version_tag`, with notes generated from git
history, and attaches `files`. It checks nothing out and downloads no
artifacts: the caller checks out with history and stages the files first. The
checkout must be able to read `origin`, because the tag check fails closed.

| Input | Default | Meaning |
|-------|---------|---------|
| `version_tag` | required | Tag of the release, for example `1.2.0` or `1.2.0-alpha.3.h1a2b3c4`. |
| `is_release` | `"false"` | `'true'` for a full release, in which case `version_tag` must be `X.Y.Z` or `vX.Y.Z`; anything else creates a prerelease. |
| `files` | `""` | Newline-separated globs of files to attach. |
| `fail_on_no_assets` | `"true"` | Fail when `files` is not empty but matched nothing. Any other value only warns. |
| `token` | required | Token with `contents: write`, normally `github.token`. |
| `draft` | `"false"` | Create the release as a draft. |
| `replace_prerelease` | `"true"` | Delete the other prereleases of the same base version first, so only the newest one remains. |

Outputs: `release_url` (empty when skipped), `skipped` (`'true'` when the tag
already existed and nothing was created) and `asset_count`.

The job needs `contents: write`.

## `golem-pr-check`

Checks the title, the commits and the version of a pull request, as
[`golem-pr-check.yaml`](../reusable-workflows/#pull-request-checks) describes. It needs a
`pull_request` event and a checkout that has the root `version.yaml`, but no `gol`.

| Input | Default | Meaning |
|-------|---------|---------|
| `version` | `"true"` | Check that `version.yaml` was raised above the base branch. |
| `commits` | `"true"` | Check the first line of every commit. |
| `github-token` | `github.token` | Token that can read the repository's contents and pull requests. |

The job needs `contents: read` and `pull-requests: read`.

## `golem-prune-releases`

Deletes old GitHub releases, as [`golem-prune.yaml`](../reusable-workflows/#deleting-old-versions)
describes. It needs no checkout and no `gol`.

| Input | Default | Meaning |
|-------|---------|---------|
| `keep` | `"20"` | How many of the newest releases stay. |
| `delete` | `"false"` | `"true"` deletes; `"false"` only lists what would be deleted. |
| `token` | required | Token with `contents: write`. |

The job needs `contents: write`.
