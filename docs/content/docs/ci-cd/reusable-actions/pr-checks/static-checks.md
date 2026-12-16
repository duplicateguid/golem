+++
title = "static-checks"
description = "Run the Orion PR static-check leaf checks from one umbrella composite action."
icon = "checklist"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 10
+++

The `static-checks` action is the umbrella composite for the Orion PR static-check suite.
It reads the consuming repository's GitHub custom properties, runs the enabled leaf checks
with `continue-on-error`, and exposes failure flags for the summary job.

It is **report-only and `GITHUB_TOKEN`-only**. The mutating
[`sonar-override`](../sonar-override/) check is invoked directly by the leaf workflow and
never through this umbrella — which is why the App credentials the old vendored version
took are gone.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `GITHUB_TOKEN` | GitHub token used by the individual checks. | ✅ | — |
| `GITHUB_REPOSITORY` | The repository being checked (owner/name). | ✅ | — |
| `PR_NUMBER` | The pull request number being checked. | ✅ | — |

> **Removed inputs.** The vendored version also took `SONAR_APP_ID` and
> `SONAR_APP_PRIVATE_KEY`. Both are gone: the Sonar override moved to the leaf call site,
> so the umbrella no longer handles App credentials at all.

## Outputs

| Name | Description |
|------|-------------|
| `version_failed` | `true` when the `version.yaml` check failed. |
| `pr_title_failed` | `true` when the conventional PR title check failed. |

> **Removed outputs.** `enable_azdo_workitem_check`, `changelog_failed`,
> `container_failed` and `sonar_failed` no longer exist. The first three belonged to
> checks that were dropped; `sonar_failed` is produced by the leaf workflow's own
> `sonar-override` step, not by this umbrella.

## Behavior

- Calls `gh api repos/$REPOSITORY` and writes `.custom_properties` to `custom_properties.json`.
- Exposes each custom property as a step output for gating.
- Checks out only `version.yaml` with sparse checkout (`persist-credentials: false`).
- Runs enabled leaf checks with `continue-on-error: true`, so it reports all failures
  instead of stopping at the first.
- Runs [`version-yml`](../version-yml/) when `enable_version_yaml_check == 'true'`.
- Runs [`conventional-title`](../conventional-title/) when
  `enable_conventional_pr_title_check == 'true'`.

## Orchestration

> **Published at `@v2`, but not used by the Orion floor.** The
> `orion-static-checks.yml` leaf workflow does **not** call this umbrella. It invokes
> [`version-yml`](../version-yml/) and [`conventional-title`](../conventional-title/)
> directly as steps, and the `version_failed` / `pr_title_failed` values its summary job
> consumes are that workflow's own job outputs, computed from `steps.*.outcome` — not this
> composite's outputs. Verified against `orion-workflows` at `1.6.1`, in which
> `pr-checks/static-checks` appears nowhere.

The umbrella remains available for callers that want a single step instead of wiring each
leaf check themselves. When used, it orchestrates its leaf checks based on
`enable_version_yaml_check` and `enable_conventional_pr_title_check` only.

## Reference

```yaml
uses: duplicateguid/orion-actions/actions/pr-checks/static-checks@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
with:
  GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
  GITHUB_REPOSITORY: ${{ github.repository }}
  PR_NUMBER: ${{ github.event.pull_request.number }}
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it. The `@master` branch can be used for development/testing.
