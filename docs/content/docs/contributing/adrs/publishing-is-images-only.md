+++
title = 'Publishing Is Images Only'
draft = false
icon = "description"
weight = 90
description = 'The CLI publishes container images with semver and floating tags, and can refresh stale floating tags on the registry.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["publish", "docker", "registry", "floating-tags"]
+++

## Context

Container images are the deliverable of a Golem repository. Consumers pull
them either by an exact semver tag or by a floating tag that follows a major or
minor line. Some registries keep serving a stale tag-to-digest mapping for a
floating tag after a new image is pushed under it, and removing the tag
locally with `docker rmi` does not touch the registry's mapping.

## Decision

- **`gol publish images` is the only publish command.** Bare `gol publish`
  publishes images only and runs a `publish-images` task instead when the
  repository defines one. Nothing in the CLI publishes binaries, charts or
  archives; a repository that needs that uses its own task.
- **Publishing pushes; it does not build.** The images are the ones
  `gol build images` has already built. They go to `--registry`, the registries
  of `--cluster`, or `registries.push` from `config.yaml`. There is no default:
  with none of these, publishing fails. Credentials come from `--user` and
  `--token`, else from `CI_ARTIFACTORY_USR` and `CI_ARTIFACTORY_PAT`; there is
  no configuration key for them.
- **Tags follow the version from the `semver` plugin** (see
  [Versioning Is Delegated to the semver Plugin](../versioning-is-delegated-to-the-semver-plugin/)):
  - a release pushes the semver tag plus `<major>-latest` and
    `<major>.<minor>-latest`;
  - a prerelease pushes the semver tag plus `latest-dev`, `<major>-latest-dev`
    and `<major>.<minor>-latest-dev`.

  Image aliases receive the same set.
- **`--refresh-floating-tags` (opt-in) repairs stale floating tags on the
  registry.** For each image whose Dockerfile is under `--container-dir`, and
  each of its aliases, it captures the immutable target manifest, then for each matching floating tag it DELETEs the tag, re-PUTs the
  manifest by reference with its media type preserved, and verifies the
  returned digest, failing closed on a mismatch. It continues and collects
  errors by default; `--fail-fast` stops at the first. A PUT is retried once.
  `--dry-run` previews, and re-runs are idempotent. The registry base URL, the
  release and prerelease repository keys and the tag pattern come from
  `floating-tags.*` keys or the matching flags; the target tag defaults to the
  resolved version.
- **The two stale-tag strategies never stack.** When refresh is off, the push
  removes stale local tags first (`docker rmi -f`, `PrePushRemove`); when
  refresh is on, that step is skipped.
- A `CacheEvictor` extension point runs after each refreshed tag, for a caching
  layer in front of the registry.

## Consequences

- The native registry client is testable and reuses version resolution,
  configuration and credentials in-process, which a plugin could not.
- Refresh needs DELETE permission and a reachable registry API. Because it is
  fatal when explicitly requested, it stays off by default.
- Whether consumers behind a virtual or caching repository see the refreshed
  digest is not verified; the evictor hook is where a fix would go.
- The default tag pattern (`DefaultFloatingTagPattern`) matches the floating
  tags of every major. A caller publishing more than one major line passes a
  scoped `--tag-pattern`, so one line's refresh does not repoint another's
  tags.
