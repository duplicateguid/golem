+++
title = "Security Scanning Actions"
description = "Composite GitHub Actions used by the Orion organization security-scanning workflow."
icon = "security"
date = "2026-06-25T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 110
+++

The security-scanning action suite provides the Semgrep SAST scan and the Syft/Grype SBOM
and vulnerability scan used by the Orion organization pull-request security floor. The
actions live in `duplicateguid/orion-actions` and are invoked by the ruleset-triggered leaf
workflow `orion-workflows/.github/workflows/orion-security-scanning.yml`.

The scanners run as separate parallel jobs because composite actions cannot parallelize
work inside a single job.

| Action | Purpose |
|--------|---------|
| [`semgrep`](semgrep/) | Runs Semgrep SAST using a pinned container image and OCI-hosted rulesets. |
| [`syft`](syft/) | Generates an SPDX-JSON SBOM for a path or container image. |
| [`grype`](grype/) | Scans a path — or a Syft SBOM — for known vulnerabilities. |

## What changed

**Trivy-fs is gone.** The former `filesystem-scan` action (renamed from `trivy-fs`) has
no successor under that name. It was reconciled to **Syft + Grype**, which matches the
build-time path (`gol build sbom` → `gol validate security`) so PR-time and
build-time scanning no longer diverge.

**There is no `security/summary` action.** The old suite had one; `orion-actions` does
not. The security summary comment is built **inline** in the
`orion-security-scanning.yml` leaf workflow, under the sticky header
`Orion Security Scanning Summary`. It deliberately classifies each scan into one of three
states — *findings*, *clean*, or *did not complete* — and deletes the sticky comment only
when **both** scans completed successfully with no findings, so a crashed run can never
erase evidence from a prior run that did look.

Do not confuse this with [`pr-checks/summary`](../pr-checks/summary/): that is the
*static-checks* summary, with different inputs and a different comment header.

## SARIF and enforcement

- **No SARIF upload.** GitHub Advanced Security / Code Scanning is not licensed in this
  org and will not be; every `/code-scanning/` endpoint returns `403`.
  `upload_sarif` is `'false'` at every call site. Both composites still generate SARIF
  locally and expose `sarif_file`; the leaf workflow uploads it as a build artifact.
- **The SARIF-artifact upload lives at the call site, permanently** — the composites
  deliberately do not provide one, because only the call site knows how many scan targets
  a job has and what to name them.
- **Enforcement is the composite exit code**, not a Code Scanning check. `hard_fail`
  defaults to `'true'` in both composites, but the floor passes `'false'` as an explicit
  interim until the new-findings + severity-cap
  wiring lands.
- The scan jobs are **not required ruleset checks** until that wiring lands, and the
  `enforce_grype_check` / `enforce_semgrep_check` custom properties are **inert** on the
  Orion floor until then.
