+++
title = "Grype Vulnerability Scan"
description = "Scan a filesystem path or an SBOM for known vulnerabilities with a pinned Grype release."
icon = "coronavirus"
date = "2026-09-01T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 20
+++

A composite GitHub Action that scans a filesystem path — or an existing SBOM — for known
vulnerabilities using a pinned Grype release. Results are emitted as SARIF. Whether
findings fail the step is controlled by `severity_cutoff` + `hard_fail`, so callers can
enforce or run report-only.

Grype replaces the former Trivy filesystem scan. The reconciliation to **Syft → SPDX-JSON
SBOM → Grype** is what makes the PR-time and build-time paths agree: `gol build sbom`
emits `spdx-json` and `gol validate security` scans with Grype, and Golem's
[toolchain manifest](/docs/ci-cd/aqua-manifest/) pins `anchore/grype@v0.115.0` — the same
version this composite installs by default, and the minimum of the `>=0.115.0` range
Golem supports.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `path` | Filesystem path to scan (as `dir:<path>`). Ignored when `sbom` is set. | ❌ | `.` |
| `sbom` | Path to an existing SBOM to scan (as `sbom:<path>`), e.g. the output of the [`syft`](../syft/) action. When set, `path` is ignored. | ❌ | `''` |
| `severity_cutoff` | Lowest severity counting as a finding for `scan_failed` and for `hard_fail` enforcement. One of `negligible`, `low`, `medium`, `high`, `critical`. | ❌ | `high` |
| `grype_version` | Pinned Grype release to install (no leading `v`). | ❌ | `0.115.0` |
| `hard_fail` | When `'true'`, a finding at or above `severity_cutoff` makes the action exit non-zero. | ❌ | `'true'` |
| `upload_sarif` | When `'true'`, upload the SARIF to Code Scanning. | ❌ | `'false'` |
| `sarif_category` | Code Scanning category for the uploaded SARIF. | ❌ | `grype-scan-action` |
| `GITHUB_TOKEN` | Token used to upload SARIF (needs `security-events: write`). Only needed when `upload_sarif` is `'true'`. | ❌ | `''` |

## Outputs

| Name | Description |
|------|-------------|
| `scan_failed` | `'true'` when Grype found vulnerabilities at or above `severity_cutoff`, otherwise `'false'`. |
| `sarif_file` | Absolute path to the generated SARIF report. |

## Why `upload_sarif` defaults to `'false'`

GitHub Advanced Security / Code Scanning is **not licensed in this org** — every
`/code-scanning/` endpoint returns `403`. The composite's upload step has no
`continue-on-error` and runs *before* enforcement, so a `'true'` default would hard-fail
every consumer on every pull request. The input is retained for if and when GHAS is
licensed.

The composite still generates the SARIF locally and exposes `sarif_file`. Preserving it
is the **call site's** job: upload it as a build artifact. The composite deliberately does
**not** provide a SARIF-artifact upload, and must not — only the call site knows how many
scan targets its job has and what to name them, so a composite that named the artifact
itself would collide with itself the moment a job had more than one target. That is a
settled boundary, not a migration waiting to finish.

## Enforcement status

`hard_fail` defaults to **`'true'`** in this composite. The org security floor
nevertheless passes `hard_fail: 'false'` at its call site as an explicit **interim**,
report-only posture until the new-findings + severity-cap wiring lands. That is *not* the end state, and it is not the
rejected "report-only-on-unset" posture.

A broken scanner still fails loudly: execution and configuration errors exit non-zero
regardless of `hard_fail`. Call sites therefore must **not** wrap the step in
`continue-on-error`, which would swallow exactly those failures.

The scan jobs are **not required ruleset checks** until that wiring lands.

## Reference

```yaml
- name: Scan SBOM (grype)
  id: grype
  uses: duplicateguid/orion-actions/actions/security/grype@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
  with:
    sbom: ${{ steps.syft.outputs.sbom_file }}
    severity_cutoff: high
    hard_fail: 'false'
    upload_sarif: 'false'
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}

# The SARIF-artifact upload lives here, at the call site — permanently.
# `if: always()` and `if-no-files-found: error` are load-bearing TOGETHER: together they
# turn a scan that "succeeds" under hard_fail:'false' but emits no SARIF into a red.
# Either one alone reopens that silent-green.
- name: Upload grype SARIF artifact
  if: always()
  uses: actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a # v7.0.1
  with:
    name: grype-sarif
    path: ${{ steps.grype.outputs.sarif_file }}
    if-no-files-found: error
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it.
