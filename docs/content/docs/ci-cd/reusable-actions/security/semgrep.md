+++
title = "Semgrep Security Scan"
description = "Run the Orion Semgrep pull-request security scan with pinned rulesets and a pinned image."
icon = "bug_report"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 10
+++

A composite GitHub Action that runs Semgrep static analysis against the consuming
repository checkout using a pinned Semgrep container image. Rulesets are pulled from GHCR
as ORAS/OCI artifacts (HBI and organisation rulesets) and combined with any per-repo `*semgrep-rules.yaml`
files discovered in the scanned repository. Results are emitted as SARIF.

> **Rewritten upstream.** The Golem-vendored version drove the scan through a vendored
> Taskfile and the a private Semgrep runner image, and took a single
> `GITHUB_TOKEN` input. The `orion-actions` version has neither the Taskfile nor the
> runner image, and takes the inputs below.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `GITHUB_TOKEN` | Token used to authenticate to GHCR (needs `packages: read` to pull the rulesets) and to upload SARIF (needs `security-events: write`). | ✅ | — |
| `hbi_rules_ref` | OCI reference for the HBI Semgrep ruleset. | ❌ | `ghcr.io/duplicateguid/hbi-semgrep-rules:2.2.22` |
| `semgrep_image` | Semgrep container image, pulled from Chainguard (`cgr.dev`). | ❌ | `cgr.dev/<chainguard-org>/semgrep:latest-dev` |
| `chainguard_identity` | Chainguard pull identity assumed via OIDC to authenticate to `cgr.dev`. Required whenever `semgrep_image` is a `cgr.dev/` ref. | ❌ | `''` |
| `chainguard_parent` | Parent organization passed to `chainctl auth configure-docker --parent`. | ❌ | `<chainguard-org>` |
| `hard_fail` | When `'true'`, Semgrep findings make the action exit non-zero. | ❌ | `'true'` |
| `upload_sarif` | When `'true'`, upload the generated SARIF to Code Scanning. | ❌ | `'false'` |
| `sarif_category` | Code Scanning category for the uploaded SARIF. | ❌ | `semgrep-scan-action` |

The action also takes a ruleset reference for the organisation's own rules; see its `action.yml`.

When Chainguard auth runs, the **calling job must grant `id-token: write`**. The
Chainguard auth/configure steps only run for `cgr.dev` images, so a caller overriding
`semgrep_image` to another registry can leave `chainguard_identity` unset.

The ruleset and image tags above are **mutable** by design in this change; digest pinning
by `@sha256` and Renovate tracking are deferred. Verify a tag is
current before relying on it.

## Outputs

| Name | Description |
|------|-------------|
| `scan_failed` | `'true'` when Semgrep detected findings, otherwise `'false'`. |
| `sarif_file` | Absolute path to the generated SARIF report. |

## Why `upload_sarif` defaults to `'false'`

GitHub Advanced Security / Code Scanning is **not licensed in this org** — every
`/code-scanning/` endpoint returns `403`. The upload step has no `continue-on-error` and
runs *before* enforcement, so a `'true'` default would hard-fail every consumer on every
pull request. The input is retained for if and when GHAS is licensed.

The composite still exposes `sarif_file`. Preserving the SARIF is the **call site's** job
— it uploads the file as a build artifact. The composite deliberately does not provide a
SARIF-artifact upload, and must not.

## Enforcement status

`hard_fail` defaults to **`'true'`** in this composite. The org security floor passes
`hard_fail: 'false'` at its call site as an explicit **interim**, report-only posture
until the new-findings +
severity-cap wiring lands. That is not the end state, and not the rejected
"report-only-on-unset" posture.

A broken scanner still fails loudly: execution and configuration errors exit non-zero
regardless of `hard_fail`. Call sites therefore must **not** use `continue-on-error`,
which would swallow exactly those failures.

The `enforce_semgrep_check` custom property is **inert on the Orion floor until that
wiring lands**, and the scan jobs are **not required ruleset checks** until then.

## Orchestration

Run by `orion-workflows/.github/workflows/orion-security-scanning.yml` in its own job,
parallel to the Syft/Grype job. Because the leaf runs in the **consuming repository's**
checkout context, the action is referenced fully qualified.

## Reference

```yaml
- name: Run semgrep
  id: semgrep
  uses: duplicateguid/orion-actions/actions/security/semgrep@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
  with:
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
    chainguard_identity: ${{ secrets.CI_CHAINGUARD_PULL_ID }}
    hard_fail: 'false'
    upload_sarif: 'false'

# Load-bearing TOGETHER: `always()` plus `if-no-files-found: error` turn a scan that
# "succeeds" under hard_fail:'false' but emits no SARIF into a red.
- name: Upload semgrep SARIF artifact
  if: always()
  uses: actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a # v7.0.1
  with:
    name: semgrep-sarif
    path: ${{ steps.semgrep.outputs.sarif_file }}
    if-no-files-found: error
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it.
