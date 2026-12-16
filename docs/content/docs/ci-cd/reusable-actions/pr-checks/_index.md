+++
title = "PR Static Checks"
description = "Composite GitHub Actions for the Orion pull-request static checks."
icon = "rule"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 100
+++

The PR static-checks suite is a set of composite GitHub Actions that enforce
pull-request hygiene for consuming repositories. It is consumed through the Orion-scoped
organization ruleset (see [Organization Static Checks](../../org-static-checks/)), where
the `orion-static-checks.yml` leaf workflow runs the enabled leaf checks according to the
repository's GitHub custom properties and `summary` posts the sticky PR comment.

Because these actions run in the **consuming repository's** checkout context, call them
by fully-qualified path and pin by commit SHA:

```yaml
uses: duplicateguid/orion-actions/actions/pr-checks/static-checks@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
```

The `orion-actions` `@master` branch can be used for development/testing.

| Action | Purpose |
|--------|---------|
| [`static-checks`](static-checks/) | Umbrella action that reads custom properties, runs enabled leaf checks, and exposes per-check failure outputs. **Not used by the Orion leaf workflow**, which calls the leaf checks directly. |
| [`summary`](summary/) | Builds, posts, or deletes the `Static Checks Summary` sticky pull-request comment. |
| [`version-yml`](version-yml/) | Auto-detects the versioning strategy and enforces semantic `version.yaml` release bumps. |
| [`conventional-title`](conventional-title/) | Validates the pull-request title against the Conventional Commits pattern. |
| [`sonar-override`](sonar-override/) | Overrides a named GitHub App check run when the PR author explicitly requests it in the PR body. |

## Checks that were dropped

Three checks from the legacy Golem-vendored suite have **no successor** in
`orion-actions` and their documentation pages have been removed:

| Dropped check | Why |
|---------------|-----|
| `changelog` | Retired — the conventional PR title gate plus `version.yaml` enforcement cover the intent. |
| `azdo-workitem` | Retired with the Azure DevOps work-item linkage requirement. |
| `container-precheck` | Tied to the retired Jenkins build path. |

`override-check` was **not** dropped — it was renamed to
[`sonar-override`](sonar-override/), and every one of its inputs was renamed with it.
