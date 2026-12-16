+++
title = "Quickstart"
description = "Set up Golem in your project and run your first build in minutes."
icon = "speed"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-10-02T00:00:00+00:00"
draft = false
toc = true
weight = 120
+++

This tutorial walks you through setting up Golem in a project and running your first build.

{{% alert context="info" %}}
**Install the toolchain first.** Golem checks the tools it drives
against supported version ranges but never installs them. If you have not set
them up yet:

```bash
gol plugin install tools && gol tools install
gol preflight
```

See [Installing the Toolchain](../installation/#installing-the-toolchain) and the
[`tools` plugin](/docs/plugins/tools/).
{{% /alert %}}

## Step 1: Initialize Golem

Navigate to your project and run:

```bash
cd your-project
gol generate
```

The interactive wizard offers presets to get you started quickly:

| Preset | What it generates |
|--------|-------------------|
| **Full Pipeline** | CI workflows, Docker/Helm builds, Hugo docs, taskfile, `.gitignore` |
| **CI/CD Pipeline** | CI workflows, Docker/Helm builds, taskfile, `.gitignore` |
| **Local Dev Only** | Taskfile with build tasks and `.gitignore` |
| **Documentation Only** | Hugo docs scaffold and GitHub Pages deploy workflow |

Golem scans your repository and generates CI/CD workflows and taskfiles based on your project structure:

```
✓ Scanning repository structure...
✓ Detected: Helm charts in /charts
✓ Detected: Docker containers in /containers
✓ Detected: Go project in /projects/api
✓ Generated taskfile.yml
✓ Generated .github/workflows/
```

---

## Step 2: Check Your Version

Verify version computation works. Version resolution lives in the external
[`mintaka`](https://github.com/duplicateguid/mintaka) CLI (a required
Golem tool, supported range `>=1.2.0`):

```bash
mintaka repo-version
```

Mintaka reads `version.yaml` in your project root to compute a semantic version:

```yaml
# version.yaml
major: 1
minor: 0
patch: 0
name: dev
```

Output: `1.0.0-dev.5.h3b51683d`

---

## Step 3: Build Your Project

Run a full build pipeline:

```bash
gol build
```

This executes the full pipeline in order:

1. **Validate** Helm charts (if present)
2. **Build projects** via `task build-projects`
3. **Generate SBOM** for the repository
4. **Build Helm charts** (lint + package)
5. **Build container images** from `./containers/`

Or build individual components:

```bash
# Build a specific project
gol build projects api

# Build a Go project directly
gol build go api

# Build only container images
gol build images

# Build only Helm charts
gol build charts
```

---

## Step 4: Validate

Run validation checks:

```bash
# Validate Helm charts
gol validate charts

# Run security scans (Grype)
gol validate security
```

---

## Step 5: Check Artifacts

After building, check the `artifacts/` directory:

```
artifacts/
├── charts/           # Packaged Helm charts (.tgz)
├── sboms/            # Software Bill of Materials
├── sarif/            # Security scan results (SARIF format)
└── go/               # Go binaries (if applicable)
    └── your-project/
```

---

## What's Next?

- [CLI Reference](../../cli-reference/) — Full command documentation
- [Configuration](../../configuration/) — Versioning and cluster configuration
- [CI/CD Integration](../../ci-cd/) — GitHub Actions setup
