+++
title = "summary"
description = "Post or remove the static-checks sticky PR summary comment."
icon = "description"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 20
+++

The `summary` action builds the user-facing static-checks result message. It posts a
sticky PR comment when any check failed and deletes that comment when all checks pass.

> This is the **static-checks** summary. The security floor has no equivalent composite —
> its summary is built inline in `orion-security-scanning.yml` under a different sticky
> header. See [Security Scanning Actions](../../security/).

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `GITHUB_TOKEN` | GitHub token used to manage the sticky PR comment. | ✅ | — |
| `any_failed` | `true` when any static-checks job reported a failure (post vs delete). | ✅ | — |
| `version_failed` | `true` when the `version.yaml` check failed. | ❌ | `'false'` |
| `pr_title_failed` | `true` when the conventional PR title check failed. | ❌ | `'false'` |
| `sonar_failed` | `true` when the `sonar-override` step failed. | ❌ | `'false'` |

> **Removed inputs.** `container_failed`, `workitem_failed` and `changelog_failed` are
> gone along with the checks that produced them.

## Outputs

This action declares no outputs.

## Behavior

- When `any_failed == 'true'`, builds a summary from the `*_failed` inputs.
- Posts the sticky PR comment with header `Static Checks Summary` and `recreate: true`.
- When `any_failed != 'true'`, deletes the sticky comment with that same header.

## Orchestration

Called by the ruleset-invoked leaf workflow in a separate `summary` job that `needs` the
static-checks job and runs with `if: always()`, so the comment is managed even when a
check failed. The `*_failed` values it consumes are that workflow's own job outputs,
computed from `steps.*.outcome` — the Orion leaf does not use the
[`static-checks`](../static-checks/) umbrella.

`sonar_failed` is wired from the leaf workflow's own `sonar-override` step, not from the
umbrella. That step is currently commented out until the org floor adopts it, so `sonar_failed` is not passed
today and defaults to `'false'`.

## Reference

```yaml
uses: duplicateguid/orion-actions/actions/pr-checks/summary@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
with:
  GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
  any_failed: ${{ needs.static-checks.outputs.any_failed }}
  version_failed: ${{ needs.static-checks.outputs.version_failed }}
  pr_title_failed: ${{ needs.static-checks.outputs.pr_title_failed }}
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it.
