+++
title = "gol publish"
description = "Publish container images to registries."
icon = "publish"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 245
+++

## Synopsis

```bash
gol publish [command] [flags]
```

## Description

Publish container images to registries. `gol publish` with no subcommand and
[`gol publish images`](#gol-publish-images) publish the same thing: the built container images.

Golem does not publish Helm charts or project artifacts. Use a task or CI step
in your own repository for those, for example `helm push` for a packaged chart.
## Flags

These flags apply to `gol publish` and are inherited by subcommands:

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--registry` | string | `""` | Target registry URL (mutually exclusive with `--cluster`) |
| `--cluster` | string | `""` | Target cluster name from `<config-dir>/config.yaml` (see [configuration directory selection](../../configuration/config-yaml/#file-location); mutually exclusive with `--registry`) |
| `--user` | string | `""` | Registry username (overrides `CI_ARTIFACTORY_USR` env var) |
| `--token` | string | `""` | Registry token/password (overrides `CI_ARTIFACTORY_PAT` env var) |
| `--plan` / `--dry-run` | bool | `false` | Preview whether the publish-images step runs built-in or an overriding task, without executing. On `publish images` the preview flag is `--plan` only, since `--dry-run` is reserved for the floating-tag preview |

### Registry Resolution

The target registry for container image pushes is resolved in this order:

1. `--registry <url>` — an explicit registry (mutually exclusive with `--cluster`).
2. `--cluster <name>` — all registries defined for the named cluster in `config.yaml`.
3. `registries.push` in [`config.yaml`](../../configuration/config-yaml/#build--publish-registries) — used when neither flag is given. It has no default.

If none of the three is set, the command fails with
`no push registry configured: set registries.push in config.yaml, or pass --registry or --cluster`.

Provide credentials via flags or environment variables:

| Source | Flag | Env Var |
|--------|------|---------|
| Username | `--user` | `CI_ARTIFACTORY_USR` |
| Password/Token | `--token` | `CI_ARTIFACTORY_PAT` |

### Previewing publish steps

`gol publish` runs one built-in step, **publish-images** (`builder.PushAll`).
A user-owned Taskfile task of the same name overrides it when one is defined.
`--plan` (alias `--dry-run`) previews whether the step runs built-in or an
overriding task, without executing. An overriding row shows the exact
`task <name> VAR=…` invocation the run uses (for example
`REGISTRY_ARG='--registry reg.example.com'`) and the taskfile that defines it:

```bash
gol publish --plan           # preview: built-in step or task
gol publish images --plan    # preview only the publish-images step
```

An overriding task receives the resolved `--registry` / `--cluster` value, and
`CI_ARTIFACTORY_USR` / `CI_ARTIFACTORY_PAT` are inherited from the environment.

To take ownership of a step, use the [`gol eject`](../eject/) subcommands.

## Subcommands

### `gol publish images`

Push all built container images to the target registry. Images are tagged with:
- **Release builds**: semver tag + `<major>-latest` + `<major>.<minor>-latest`
- **Prerelease builds**: semver tag + `latest-dev` + `<major>-latest-dev` + `<major>.<minor>-latest-dev`

```bash
gol publish images --registry docker.example.com
gol publish images --cluster staging
gol publish images --registry docker.example.com team/base/go
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--container-dir` | string | `./containers` | Path to the container directory |
| `--refresh-floating-tags` | bool | `false` | After pushing, force-refresh floating tags in Artifactory (registry-side delete + re-PUT of the target manifest) to bust stale tag→digest mappings. Supersedes the legacy local `docker rmi` workaround. |
| `--artifactory-url` | string | `""` | Artifactory base URL for floating-tag refresh (overrides `floating-tags.artifactory-url` config) |
| `--repo-key` | string | `""` | Artifactory repository key for floating-tag refresh (overrides channel-derived config) |
| `--tag-pattern` | string | `""` | Regular expression matching floating tags (overrides `floating-tags.tag-pattern` config) |
| `--target-tag` | string | `""` | Immutable source tag to re-point floating tags at (defaults to the resolved version, i.e. `mintaka repo-version`) |
| `--dry-run` | bool | `false` | Print the planned delete + re-PUT operations without mutating the registry |
| `--fail-fast` | bool | `false` | Abort on the first refresh failure instead of continuing and collecting all results |

> **Floating-tag staleness:** Artifactory may keep serving an old manifest
> digest for a floating tag (e.g. `2-latest`) even after a newer image is
> pushed. `--refresh-floating-tags` fixes this registry-side: after pushing,
> each floating tag is deleted and the immutable target manifest is re-PUT by
> reference (a sub-second, manifest-only operation), then the resulting digest
> is verified (fail-closed). When enabled, the legacy local `docker rmi -f`
> cache-bust is skipped so the two strategies do not stack. Default OFF —
> opt in per consumer repo. The Artifactory base URL and repository key are
> taken from the flags above or the `floating-tags.*` config keys; nothing is
> hardcoded.

> **Note:** If a `Dockerfile.aliases` file exists alongside a Dockerfile, each alias is also pushed to the registry with the same full set of tags (semver, release/prerelease, partial-version). See [gol build images](../build/#dockerfile-aliases) for the file format.

> **Parallel pushes:** Images are pushed concurrently rather than one at a
> time — pushing is network-bound and images have no inter-image push
> ordering. Concurrency is bounded at the logical CPU count, capped at 4, so
> registries are not overwhelmed; push time therefore falls to roughly
> `ceil(N / bound)` batches rather than *N* sequential pushes. Fail-fast
> behaviour is unchanged: the first failure stops any further image from
> starting, pushes already in flight are allowed to settle, and that first
> failure is reported. The images the failure stopped from starting are named
> in the summary, so a failed publish says which images were never pushed. In
> an interactive terminal a progress block shows each
> image's status in place; in CI the status lines are appended.

> **Unique push references:** Every image name and every `Dockerfile.aliases`
> entry across the container directory must be unique. Two images resolving to
> the same registry reference would race to tag and push it, so `gol publish
> images` rejects the duplicate up front instead of pushing ambiguous content.
> For the same reason, no registry-qualified destination may name another
> image's local source: with `--registry acme`, images `api` and `acme/api`
> are rejected, because pushing `api` would retag `acme/api:<version>` while
> `acme/api` is still being tagged from it. References are compared in the
> fully-qualified form Docker resolves them to, so `--registry docker.io/acme`
> (or `index.docker.io/acme`) clashes in the same way, and aliases `shared`
> and `library/shared` under `--registry docker.io` collide. A leading
> component counts as a registry host only if it contains `.` or `:` or is
> `localhost`, as in Docker. An image whose destination
> resolves to its own source (`--registry docker.io` for image `acme/api`)
> is allowed, unless pre-push removal is enabled, since that would delete the
> source before tagging.

> **Verbose mode:** Although the floating-tag refresh runs natively (no shell-out
> to `docker`/`curl`), running `gol publish images -v --refresh-floating-tags`
> prints the equivalent `curl` command for every registry operation — the
> catalog/manifest/tags lookups and the per-tag `DELETE` + re-`PUT` actions.
> Credentials are shown as a placeholder (`$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT`),
> never the real secret. Combine with `--dry-run` to preview the exact commands
> without mutating the registry.

## Examples

### Publish to a Registry

```bash
gol publish --registry docker.example.com --user ci-user --token $TOKEN
```

### Publish Using Cluster Config

```bash
gol publish --cluster staging
```

## See Also

- [`gol build`](../build/) — Build artifacts before publishing
- [`gol deploy`](../deploy/) — Build, push, and deploy in one step
- [Cluster Configuration](../../configuration/cluster-config/) — Configure cluster registries
