+++
title = "version-yml"
description = "Auto-detect the versioning strategy and enforce semantic version.yaml bumps."
icon = "tag"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 30
+++

The `version-yml` action enforces semantic `version.yaml` bumps for clean releases. It
installs the Golem CLI and uses `gol repo-version --json` to distinguish releases from
prereleases.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `GITHUB_TOKEN` | GitHub token used to read the base ref `version.yaml` and install Golem. | ✅ | — |

## Outputs

This action declares no outputs.

## Behavior

- Installs Golem via the `golem-install` action.
- **Auto-detects the versioning strategy**, mirroring what mintaka does: a `version.yaml`
  in the checkout selects the `file` strategy; its absence selects `conventional`. Callers
  never configure this explicitly.
- **`file` strategy** — enforces a semantic bump:
  - Runs `gol repo-version --json` and reads `.is_release` and `.base_version`.
  - When `.is_release` is not `true`, treats the checkout as a prerelease and skips the
    bump requirement.
  - Fetches `version.yaml` from the PR base ref via `gh api`; if absent there, treats the
    file as new and passes.
  - Fails when the head base version is unchanged or lower than the base-ref version.
- **`conventional` strategy** — report-only. Conventional-commit enforcement is owned by
  the [`conventional-title`](../conventional-title/) check and the future mintaka CLI, so
  this action does not fail on it.

## Token requirement

`version-yml` self-installs the Golem CLI from the **internal** `duplicateguid/golem`
repository, which the default `GITHUB_TOKEN` cannot read cross-repo — its `/releases` API
returns `404`. Callers must mint a narrowly-scoped GitHub App token with read access to
`gol` and pass that instead. The org floor's leaf workflow does exactly this, gated on
the same custom property as the check, so the App secrets are only needed when the check
is enabled.

## Orchestration

The Orion floor's leaf workflow invokes this action **directly** as a step, gated on the
consuming repository's `enable_version_yaml_check` custom property and run with
`continue-on-error: true`.

The [`static-checks`](../static-checks/) umbrella also wraps this check under the same
property, but the Orion leaf does not use that umbrella — see its page for details.

## Reference

```yaml
- name: Generate GitHub App token (golem read)
  id: generate-token
  uses: actions/create-github-app-token@bcd2ba49218906704ab6c1aa796996da409d3eb1 # v3
  with:
    app-id: ${{ secrets.ADMIN_TASK_APP_ID }}
    private-key: ${{ secrets.ADMIN_TASK_APP_PRIVATE_KEY }}
    owner: duplicateguid
    repositories: golem

- name: Enforce version.yaml update
  uses: duplicateguid/orion-actions/actions/pr-checks/version-yml@2b4ae1d3e5dd2da60a57583a58653ba3492dacfb # 2.3.2
  with:
    GITHUB_TOKEN: ${{ steps.generate-token.outputs.token }}
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it.
