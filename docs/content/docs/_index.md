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

[Install Golem](getting-started/installation/) first, with its tools and the `semver` plugin. Then, in a git
repository with something in `projects/`, `images/` or `helm-charts/`:

```bash
# Give the repository a version, unless it has one
[ -f version.yaml ] || printf 'major: 0\nminor: 1\npatch: 0\nname: dev\n' > version.yaml

# Write the build files
gol generate taskfile
gol generate gitignore

# Build everything
gol build
```

The [Quickstart](getting-started/quickstart/) goes from an empty folder to a running container.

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
- [Guides](guides/): how to get a task done, step by step
- [CLI Reference](cli-reference/): every command and flag
- [Configuration](configuration/): `version.yaml`, `config.yaml` and clusters
- [CI/CD Integration](ci-cd/): the generated `ci.yaml`, reusable workflows and actions
- [Plugins](plugins/): add commands to `gol`, or write your own
- [Troubleshooting](troubleshooting/): common errors and fixes
- [Contributing](contributing/): work on Golem itself

{{< alert context="info" >}}
New to Golem? Follow the [Quickstart](getting-started/quickstart/).
{{< /alert >}}
