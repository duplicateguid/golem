+++
title = "sonar-override"
description = "Override a GitHub App-owned status check when the PR author explicitly requests it."
icon = "verified"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 70
+++

The `sonar-override` action overrides a GitHub App-owned status check — typically a
SonarQube quality gate — on a pull request, **but only when the PR author explicitly
requests it** by putting the `override-text` string in the PR body. It no-ops
otherwise, so it is a deliberate, per-PR, human-requested escape hatch, **not** a
blanket bypass.

> **Renamed from `override-check`.** This action was called `override-check` while it
> was vendored in Golem. `orion-actions` renamed it to `sonar-override` **and renamed
> every input** (`APP_ID` → `app-id`, `PRIVATE_KEY` → `private-key`, `PR_NUMBER` →
> `pr-number`, `OVERRIDE_TEXT` → `override-text`, `CHECKNAME` → `check-name`). It also
> **removed** `GITHUB_REPOSITORY` and `IS_TEST`. A caller copied from the old page will
> fail — no input name carried over.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `check-name` | Name of the check run to override (e.g. the SonarQube quality-gate check). | ✅ | — |
| `override-text` | **Authorization gate.** The action is a no-op unless the PR body contains this exact string. | ✅ | — |
| `pr-number` | Pull request number. The PR body is read from this PR *and* the target commit is derived from the same PR's `head.sha`. | ✅ | — |
| `app-id` | GitHub App ID used to mint the installation token that overrides the check. | ✅ | — |
| `private-key` | GitHub App private key (PEM) paired with `app-id`. | ✅ | — |
| `conclusion` | Conclusion to set on the check run (e.g. `success`, `neutral`, `skipped`). | ❌ | `success` |
| `title` | Check-run output title set on override. | ❌ | `Check manually passed` |
| `summary` | Optional check-run output summary set on override. | ❌ | `''` |

There is deliberately **no `head-sha` input**: the commit is derived from the same PR
whose body authorized the override, so the authorization and the check it overrides can
never refer to different objects.

## Outputs

| Name | Description |
|------|-------------|
| `check-run-id` | ID of the check run that was overridden (empty when none matched or no override was requested). |
| `overridden` | `'true'` when a matching check run was overridden, otherwise `'false'`. |

## Behavior

- Mints a short-lived installation token with a pinned `actions/create-github-app-token`.
- Reads the PR body and head SHA for `pr-number`.
- **No-ops** (exits successfully) when the PR body does not contain `override-text`.
- Lists check runs for the PR head SHA and selects the one whose name equals `check-name`.
- Patches that check run to `status=completed` with the requested `conclusion`, `title`, and `summary`.

The rewrite dropped the original's runtime `npm install @octokit/*` and its bespoke
App-auth in favour of pinned `actions/create-github-app-token` +
`actions/github-script`; there is no vendored Node script and no install step at run time.

## Orchestration

> **Available upstream, not yet wired into the org floor.** The composite is published
> at `orion-actions@v2`, but the call site in
> `orion-workflows/.github/workflows/orion-static-checks.yml` is still commented out
> until the org floor adopts it. The surrounding
> plumbing (custom-property fetch and the summary matrix) is already in place, so
> enabling it is a one-block change against the contract below.

When enabled, the leaf workflow runs this action directly — gated on the consuming
repository's `enable_sonar_check` custom property — and **not** through the
`static-checks` umbrella. The umbrella is deliberately report-only and
`GITHUB_TOKEN`-only; this action mutates a check run and needs App credentials, so it
stays at the leaf call site.

`check-name` is required with **no default** on purpose: the action force-marks a
quality gate green, so the call site must name its target out loud. A default could
silently mis-target a renamed or reused check run.

## Reference

```yaml
uses: duplicateguid/orion-actions/actions/pr-checks/sonar-override@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
with:
  check-name: "SonarQube Code Analysis"
  override-text: "override#sonar_checks"   # REQUIRED — authorization gate
  pr-number: ${{ github.event.pull_request.number }}
  conclusion: success
  app-id: ${{ secrets.SONAR_APP_ID }}
  private-key: ${{ secrets.SONAR_APP_PRIVATE_KEY }}
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it. The `@master` branch can be used for development/testing.
