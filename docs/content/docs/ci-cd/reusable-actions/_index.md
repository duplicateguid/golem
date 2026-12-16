+++
title = "Reusable Actions & Workflows"
description = "Composite GitHub Actions and reusable workflows consumed by Golem."
icon = "recycling"
date = "2026-04-28T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 420
+++

Golem documents and consumes composite GitHub Actions and reusable workflows that live in
the `duplicateguid/orion-actions` and `duplicateguid/orion-workflows` repositories and can be
used directly within the `duplicateguid` organisation.

## Actions

| Action | Purpose |
|--------|---------|
| [`golem-install`](golem-install/) | Download and install the Golem CLI binary onto a runner |
| [`golem-version`](golem-version/) | Install Golem and run `gol repo-version` to compute a version tag |
| [`release-action`](release-action/) | Create a GitHub Release with auto-generated changelog and artifact upload |

## PR Check Actions

Composite actions that implement the organization PR static checks and security scans,
consumed via an Orion-scoped org ruleset (see
[Organization Static Checks](../org-static-checks/)).

| Group | Purpose |
|-------|---------|
| [PR Static Checks](pr-checks/) | `version.yaml`, conventional PR title and the SonarQube override |
| [Security Scanning Actions](security/) | Semgrep SAST plus Syft SBOM generation and Grype vulnerability scanning |

## Reusable Workflows

| Workflow | Purpose |
|----------|---------|
| [`golem-ci`](../single-entry-ci/) | **Meta-workflow** — the single entry point a generated `ci.yaml` calls. Detects the repo shape and `if:`-gates the leaves below |
| [`golem-docs`](golem-docs-workflow/) | Build a Hugo docs site and optionally deploy it to GitHub Pages |
| [`golem-build-projects`](golem-build-projects-workflow/) | Build all projects and generate a repo-level SBOM |
| [`golem-build-docker`](golem-build-docker-workflow/) | Build Docker images and push them to Artifactory |
| [`golem-build-helm`](golem-build-helm-workflow/) | Validate and package Helm charts |
| [`golem-publish-helm`](golem-publish-helm-workflow/) | Publish packaged Helm charts to Artifactory |
| [`golem-publish-release`](golem-publish-release-workflow/) | Create a GitHub Release with artifacts and SBOMs |

The leaves remain the single source of truth for what each stage does and stay
independently callable — `golem-ci` composes them, it does not replace them.

## Reference Format

Actions live in `duplicateguid/orion-actions` under `actions/<name>/`. Pin them by **commit
SHA**, and let the comment name the **immutable release** that SHA is — not a floating
tag:

```yaml
uses: duplicateguid/orion-actions/actions/<name>@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
```

The reusable CI/CD workflows live in `duplicateguid/orion-workflows` under
`.github/workflows/` and are called with:

```yaml
uses: duplicateguid/orion-workflows/.github/workflows/golem-<name>.yaml@92d34f6b0ab7238f1a46be3838bc46139e3ca6cc # 1.6.1
```

> **Comment the release, not the major.** `@v2` is a moving tag: it pointed at `212ede89`
> (2.1.1), later at `955e6c83` (2.2.1), and now at `2b4ae1d3` (2.3.2). A `# v2` comment beside a SHA therefore
> stops describing what it is pinned to the moment the tag moves, and starts naming a
> different commit — so write `# 2.1.1`. Whether a given feature is available depends on
> the SHA, never on the comment.

> **The two repositories version independently.** `orion-actions` is on the `v2` line
> while `orion-workflows` is on `4.x`, which Golem generated CI follows through the
> floating `4-latest` tag. That independence is the accepted design — never
> rewrite a reference to one so it "matches" the other, and never derive one pin from the
> other.

> **Tag notation differs between the two repos.** `orion-workflows` precise tags are bare
> semver (`2.0.0`, never `v2.0.0`) and its floating major is `4-latest` (`generate ci`
> emits `@4-latest`); `orion-actions` floating majors are v-prefixed (`v2`).
> A `@v1.0.0` reference resolves to nothing in `orion-workflows`.

> **Note:** `@master` can be used in the Orion repositories for development/testing.

> **Tip:** Consumer repositories don't need to create caller workflows by hand — `Golem
> generate all` generates the thin callers automatically.
