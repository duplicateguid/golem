+++
title = "conventional-title"
description = "Validate PR titles against the Conventional Commits pattern."
icon = "rule"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 50
+++

The `conventional-title` action validates a pull-request title against the Conventional
Commits pattern. It reads the title from the Actions event payload and makes no GitHub API
round trip.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `title` | PR title to validate. | ❌ | `${{ github.event.pull_request.title }}` |
| `GITHUB_TOKEN` | **Unused.** Retained for backward compatibility with existing callers. | ❌ | `''` |

> **Corrected.** The vendored version documented `GITHUB_TOKEN` as a **required PAT**. It
> is neither required nor used — the action reads the title from the event payload. It is
> optional and ignored, kept only so existing callers keep working.

The `title` input exists so the action is invocable with fixture data: in production it
defaults to the PR title so behaviour is unchanged, while an end-to-end self-test can pass
a fixture title and exercise the check deterministically without a real `pull_request`
event.

## Outputs

This action declares no outputs.

## Behavior

- Requires the title to match
  `^(feat|fix|docs|style|refactor|perf|test|chore|build|ci|revert|wip)(\(.+\))?!?:\ .+`.
- Allows an optional scope and an optional breaking-change `!`.
- Fails with exit code `2` when the title does not match.
- On failure, runs a follow-up step that echoes `PR title check failed.`

## Orchestration

The Orion floor's leaf workflow invokes this action **directly** as a step, gated on the
consuming repository's `enable_conventional_pr_title_check` custom property and run with
`continue-on-error: true`.

The [`static-checks`](../static-checks/) umbrella also wraps this check under the same
property, but the Orion leaf does not use that umbrella — see its page for details.

## Reference

```yaml
uses: duplicateguid/orion-actions/actions/pr-checks/conventional-title@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
with:
  GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

Or, to validate a specific title (test/fixture use):

```yaml
uses: duplicateguid/orion-actions/actions/pr-checks/conventional-title@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
with:
  title: "feat(scope): add the thing"
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it.
