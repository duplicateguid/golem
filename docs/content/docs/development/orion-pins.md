+++
title = "Orion version pins"
description = "How the Orion pins inside Golem are tracked by Renovate, and how to register a new one."
icon = "push_pin"
date = "2026-09-30T00:00:00+00:00"
lastmod = "2026-09-30T00:00:00+00:00"
draft = false
toc = true
weight = 530
+++

Golem generates CI that references the Orion repositories (`duplicateguid/orion-actions`
and `duplicateguid/orion-workflows`). The refs it emits are Go constants in
`projects/golem/internal/generators/ci_orchestrator_generator.go`. Nothing moved
them except a person noticing. `ReusableActionsVersion` stayed at `v1` for days after
`orion-actions` moved to 2.x.

Renovate now treats each of these constants as a dependency. When the upstream line
moves, the bump arrives as an ordinary pull request.

## What is tracked, and how

| Constant | Upstream | Kind of pin | Renovate proposes |
|----------|----------|-------------|-------------------|
| `ReusableActionsVersion` | `orion-actions` | floating major tag (`v2`) | the next major tag (`v3`) |
| `ReusableWorkflowsVersion` | `orion-workflows` | floating major tag (`4-latest`) | the next major tag (`5-latest`) |

The mechanism has two parts:

- **An annotation on the constant.** The line directly above the constant names the
  datasource, the upstream repository and the versioning scheme:

  ```go
  // renovate: datasource=github-tags packageName=duplicateguid/orion-actions versioning=regex:^v(?<major>\d+)$
  ReusableActionsVersion = "v2"
  ```

  `regex:^v(?<major>\d+)$` limits candidates to floating major tags such as `v2` and
  `v3`. `ReusableWorkflowsVersion` uses `regex:^(?<major>\d+)-latest$` instead, because
  `orion-workflows` floats a `<major>-latest` tag (`4-latest`, `5-latest`). Precise
  tags like `2.3.2` are never proposed for a floating pin.
- **A custom manager in `.github/renovate.json`.**
  It matches every annotated constant in `internal/generators`. It also gives each pin
  its own pull request, instead of the org-wide "all dependencies" group, so two pins
  are never bumped in lockstep. The org configuration disables major updates, so the
  manager enables them for the two floating pins, where a major is the only move there is.

`ReusableWorkflowsVersion` covers every `orion-workflows` call Golem emits,
including the single-entry `golem-ci.yaml` call in the thin `ci.yaml`. That call
used to carry its own exact-semver pin, `MetaWorkflowVersion`. It was removed
because consumer repositories never received the bumps: the thin `ci.yaml` is
`golem:keep`, so a new pin only reached newly generated repositories.

The templates that interpolate these constants (`ci.yaml.tmpl`, `ci.thin.yaml.tmpl`,
`documentation.yaml.tmpl`) and the ghpages generator hold no literal refs, so they
follow the constants automatically. The `uses: …@<sha> # <tag>` pins in this repo's
own `.github/workflows/` are already covered by Renovate's built-in GitHub Actions
manager.

The integration test `TestOrionPinsAreRenovateTracked` enforces all of this. It fails
when a template or generator emits a literal Orion ref, or when an interpolated
constant has no annotation. It also fails when the custom manager's regex no longer
extracts every annotated constant.

## Registering a new pin

1. Hold the ref in a constant in `internal/generators`, and interpolate it into the
   template. Never write a literal `orion-actions/...@<ref>` or
   `orion-workflows/...@<ref>` into a template.
2. Directly above the constant, add a `// renovate:` annotation with `datasource`,
   `packageName` and, unless the ref is plain semver, `versioning`.
3. If the pin needs its own pull request (it almost always does), add a
   `packageRules` entry for its constant name to `.github/renovate.json`.
4. Run `task integration:local`. `TestOrionPinsAreRenovateTracked` confirms the
   manager picks it up.

A bump to `ReusableWorkflowsVersion` also changes the golden workflows, so the
Renovate pull request needs `task integration:update-golden` before it can merge.

A major bump (for example to `5-latest`) also needs a human follow-up: move
`priorFloatingRef` in `ci_migration.go` to the outgoing floating ref and review the
`gol update` migration, which recognises the previous lines' unedited renders. The
hint for edited or ejected files derives the older lines from the constant itself.

## Pins not covered by this manager

Two other groups of pins are not handled by this
manager, and each has a separate owner. The `semgrep` image and ruleset digest pins live in
`orion-actions`, so their tracking belongs to that repository's Renovate
configuration. The tool pins in `projects/golem-tools/manifest/aqua.yaml` aren't
Orion pins, so they have their own managers in the same `.github/renovate.json`,
together with the runner image's Dockerfile pins and the workflows' syft literals.
[How pins get bumped](../../ci-cd/aqua-manifest/#how-pins-get-bumped) describes
them, and `tests/integration/toolchain_renovate_test.go` guards them.
