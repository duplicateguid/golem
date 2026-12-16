+++
title = "CI/CD Integration"
description = "Integrate Golem with CI/CD platforms."
icon = "sync"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-03-27T00:00:00+00:00"
draft = false
toc = true
weight = 400
+++

Golem integrates with CI/CD platforms that support Docker. The typical workflow is:

1. **Install Golem** in your CI runner
2. **Run `gol generate all`** — on GitHub this emits a thin `ci.yaml` that calls the orion-workflows CI meta-workflow; onboard the org Renovate preset so the meta-workflow pin keeps moving
3. **Use Golem commands** to build, validate, and publish

## Supported Platforms

- [Single-Entry CI Contract](single-entry-ci/) — what the generated `ci.yaml` owns, the Renovate prerequisite, ejection, and the fat→thin migration
- [GitHub Actions](github-actions/) — Complete workflow examples
- [Reusable Actions & Workflows](reusable-actions/) — Composite actions and reusable workflows consumed by Golem

The generated CI workflows can also include integration and golden test stages to verify chart rendering and catch regressions. See the [GitHub Actions](github-actions/) page for details.

## Quick Integration

```bash
# Install Golem in CI
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/
```

## Environment Variables

CI systems should have these available for publishing:

| Variable | Purpose | Example |
|----------|---------|---------|
| `CI_ARTIFACTORY_USR` | Registry username | `ci-user` |
| `CI_ARTIFACTORY_PAT` | Registry password/token | `***` |

Or pass credentials via flags: `--user` and `--token`.

## Artifacts

Golem writes build outputs to the `artifacts/` directory:

```
artifacts/
├── charts/      # Helm chart packages (.tgz)
├── sboms/       # Software Bill of Materials
├── sarif/       # Security scan results (SARIF format)
│   └── security/
├── go/          # Go binaries
└── projects/    # Other project artifacts
```

Configure your CI to collect these after the pipeline runs.
