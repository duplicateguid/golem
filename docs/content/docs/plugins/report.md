+++
title = "Report"
description = "File bug reports, feature requests, and questions directly from the terminal with auto-collected environment diagnostics."
icon = "feedback"
date = "2026-04-14T00:00:00+00:00"
lastmod = "2026-04-14T00:00:00+00:00"
draft = false
toc = true
weight = 4
+++

## Overview

The Report plugin (`gol report`) provides an interactive TUI for filing GitHub issues with automatically collected environment diagnostics. It guides you through selecting a report type (bug, feature request, or question), entering a title and description, previews the full issue (including all collected metadata), and files it via `gh issue create`.

## Installation

```bash
# From a golem-plugins checkout (local)
gol plugin install ./projects/golem-report

# Prebuilt, by name (from duplicateguid/golem-plugins, a private repo)
gol plugin install report

# Fallback for platforms without a prebuilt asset
gol plugin install report --from-source duplicateguid/golem-plugins
```

## Usage

### Interactive Mode

Run without arguments to launch the interactive TUI:

```bash
gol report
```

The TUI walks you through three steps:

1. **Report type** — Choose from Bug Report, Feature Request, or Question
2. **Details** — Enter a title and description
3. **Review & confirm** — See the full issue preview with collected diagnostics before submitting

### Non-Interactive Mode

Provide title and body via flags for scripted or CI use:

```bash
gol report --title "Build fails on arm64" --body "go build panics on Apple Silicon"
```

### Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--title` | string | | Issue title (enables non-interactive mode) |
| `--body` | string | | Issue description |
| `--type` | string | `bug` | Report type: `bug`, `feature`, or `question` |
| `--repo` | string | `duplicateguid/golem` | Target GitHub repository |
| `--dry-run` | bool | `false` | Preview the issue without filing it |
| `--diagnostics-only` | bool | `false` | Print collected diagnostics as JSON and exit |
| `--no-dedupe` | bool | `false` | Skip duplicate issue check |

### Diagnostics Only

Dump the auto-collected environment info without filing an issue:

```bash
gol report --diagnostics-only
```

Output (JSON):

```json
{
  "golem_version": "1.0.0",
  "os": "linux",
  "arch": "amd64",
  "go_version": "go1.26.2 linux/amd64",
  "docker_version": "29.4.0",
  "helm_version": "v4.1.4",
  "task_version": "3.49.1",
  "gh_version": "2.89.0",
  "active_cluster": "dev",
  "git_branch": "main",
  "git_commit": "abc12345",
  "git_dirty": "clean",
  "plugins": "report, plugin-manager, tools"
}
```

### Dry Run

Preview the full issue that would be filed:

```bash
gol report --title "Helm chart fails to render" --body "Error on gol build chart" --dry-run
```

## Collected Diagnostics

The plugin automatically collects the following environment metadata and includes it in every filed issue:

| Field | Source |
|-------|--------|
| Golem Version | `GOLEM_VERSION` env var |
| OS / Architecture | `runtime.GOOS` / `runtime.GOARCH` |
| Go Version | `go version` |
| Docker Version | `docker version --format '{{.Client.Version}}'` |
| Helm Version | `helm version --short` |
| Task Version | `task --version` |
| gh CLI Version | `gh version` |
| Active Cluster | `GOLEM_ACTIVE_CLUSTER` env var |
| Git Branch | `git rev-parse --abbrev-ref HEAD` |
| Git Commit | First 8 characters of `git rev-parse HEAD` |
| Working Tree | `git status --porcelain` (clean/dirty) |
| Installed Plugins | Scans `$GOLEM_CONFIG_DIR/plugins/` for `plugin.yaml` manifests |

All fields are best-effort — if a tool is not installed or a command fails, the field shows `unknown` rather than blocking the report.

## Duplicate Detection

Before filing, the plugin searches existing issues with `gh issue list --search` using your title. If potential duplicates are found:

- **Interactive mode** — the duplicate URL is shown and you are prompted to file anyway or cancel
- **Non-interactive mode** — the command exits without filing; use `--no-dedupe` to skip the check and file regardless

## Examples

```bash
# Interactive report
gol report

# Quick bug report (non-interactive)
gol report --title "gol build fails on macOS" --body "Permission denied error"

# Feature request
gol report --title "Add Windows support" --type feature

# Ask a question
gol report --title "How to configure custom registry?" --type question

# Preview without filing
gol report --title "Test issue" --body "Testing" --dry-run

# File against a different repo
gol report --title "Chart rendering bug" --repo duplicateguid/helm-charts

# Just check what diagnostics would be collected
gol report --diagnostics-only
```

## See Also

- [Plugin Overview](../) — How plugins work and quick start guide
- [Plugin Manager](../plugin-manager/) — Interactive TUI for managing plugins
- [CLI Reference](../../cli-reference/plugin/) — Full command reference for `gol plugin`
