+++
title = "Golem"
description = "Builds set in stone. Convention over configuration."
icon = "home"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = false
weight = 1
+++

Golem is a **convention-based build orchestrator** that automates CI/CD pipelines. It auto-detects your project structure and provides commands to build, validate, publish, and deploy your software.

## Key Features

- **Auto-detection** — Scans your repository for Helm charts, Docker images, Go, Java, .NET, Blood, Python and Node.js (pnpm) projects and generates appropriate build pipelines
- **CI / Local Parity** — Runs validation and packaging for you to ensure consistency across local and CI environments
- **Semantic versioning** — Computes versions from a simple `version.yaml` file with prerelease support
- **Full lifecycle** — Build, validate, publish, and deploy from a single CLI
- **Help with failures** — After a command fails, `gol explain` has the GitHub Copilot CLI diagnose its log. To file a GitHub issue with diagnostics, install the [report plugin](plugins/report/) and run `gol report`

## Quick Start

```bash
# Install Golem
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol && sudo mv gol /usr/local/bin/

# Install the plugin that computes versions
gol plugin install semver

# Generate project scaffolding
cd your-project
gol generate

# Build everything
gol build

# Validate Helm charts
gol validate charts
```

## CLI Commands

| Command | Description |
|---------|-------------|
| `gol generate` | Generate CI/CD workflows and taskfiles (interactive wizard or `generate all`) |
| `gol build` | Build projects, container images, and Helm charts |
| `gol validate` | Validate Helm charts and run security scans |
| `gol publish` | Publish container images to registries |
| `gol deploy` | Build, push, and install to a target cluster |
| `gol config` | Manage CLI configuration (e.g. remotes) |
| `gol plugin` | Manage [plugins](plugins/) — install, update, enable, disable |
| `gol repo-version` | Compute semantic version from `version.yaml` (a passthrough to the `semver` plugin) |
| `gol version` | Display CLI tool version |

## Documentation Sections

- [Getting Started](getting-started/): install Golem, build a first project, lay out a repository
- [Languages](languages/): what each kind of project needs and how Golem builds it
- [CLI Reference](cli-reference/): every command and flag
- [Plugins](plugins/): extend the CLI
- [Configuration](configuration/): `version.yaml`, `config.yaml` and clusters
- [CI/CD Integration](ci-cd/): the generated `ci.yaml` and how Golem builds itself
- [Reusable Workflows and Actions](reusable-workflows/): what other repositories can call, and how Zizmor checks it
- [Development](development/): work on Golem itself
- [Troubleshooting](troubleshooting/): common errors and fixes

{{< alert context="info" >}}
New to Golem? Start with the [Getting Started](getting-started/) guide.
{{< /alert >}}
