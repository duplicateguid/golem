+++
title = "Syft SBOM Generation"
description = "Generate an SPDX-JSON SBOM for a filesystem path or container image with a pinned Syft release."
icon = "inventory_2"
date = "2026-09-01T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 15
+++

A composite GitHub Action that generates a Software Bill of Materials for a filesystem
path or a container image using a pinned Syft release. It defaults to **SPDX-JSON**, the
canonical org contract. The SBOM is written to a workspace path exposed as an output and
can optionally be uploaded as a build artifact.

Filesystem cataloguing needs no vulnerability database and no network, so this action is
cheap to run ahead of [`grype`](../grype/) — which then scans the SBOM instead of
re-cataloguing the filesystem.

## Inputs

| Name | Description | Required | Default |
|------|-------------|----------|---------|
| `path` | Filesystem path to catalogue (as `dir:<path>`). Ignored when `image` is set. | ❌ | `.` |
| `image` | Container image reference to catalogue instead of a path (e.g. `ghcr.io/org/app:tag`). When set, `path` is ignored. | ❌ | `''` |
| `format` | SBOM output format: `spdx-json` or `cyclonedx-json`. | ❌ | `spdx-json` |
| `output_file` | Path to write the SBOM to. When empty, derived from the format under `artifacts/syft/`. | ❌ | `''` |
| `syft_version` | Pinned Syft release to install (no leading `v`). | ❌ | `1.46.0` |
| `upload_artifact` | When `'true'`, upload the generated SBOM as a build artifact. | ❌ | `'false'` |
| `artifact_name` | Name of the uploaded build artifact (when `upload_artifact` is `'true'`). | ❌ | `sbom` |

## Outputs

| Name | Description |
|------|-------------|
| `sbom_file` | Absolute path to the generated SBOM file. |
| `format` | The SBOM format that was generated. |

## The SBOM interop contract

Security scanning standardizes on **Syft → SPDX-JSON SBOM → Grype**, the same contract
the Golem CLI already uses at build time. The contract is three things:

1. **Format `spdx-json`.**
2. **The Syft binary version.** This composite installs `1.46.0` by default, matching the
   `anchore/syft@v1.46.0` pin in Golem's [toolchain manifest](/docs/ci-cd/aqua-manifest/)
   — where it is a *mandatory* tool tagged `sbom` — and the minimum of the `>=1.46.0`
   range Golem supports.
3. **Grype consumes the Syft SBOM** — no second filesystem catalogue.

The *install mechanism* is deliberately **not** part of the contract. This composite
downloads a pinned Syft release onto the runner; the Golem build leaves instead get Syft
from the `golem-runner` image, which bakes the pinned version. Both paths land on
the same version, which is what the contract requires.

## Reference

```yaml
- name: Generate SBOM (syft)
  id: syft
  uses: duplicateguid/orion-actions/actions/security/syft@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
  with:
    path: .
    format: spdx-json
    upload_artifact: 'true'
    artifact_name: sbom

- name: Scan SBOM (grype)
  uses: duplicateguid/orion-actions/actions/security/grype@212ede8909aa3ce75a60f3b4809136aabff8abb1 # 2.1.1
  with:
    sbom: ${{ steps.syft.outputs.sbom_file }}
```

> Pin `orion-actions` by commit SHA, with a comment naming the **immutable release** that SHA is (`# 2.1.1`), not a floating tag — `@v2` moves, so a `# v2` comment stops describing the pin beside it.
