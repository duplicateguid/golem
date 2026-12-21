# golem-report

A Golem plugin that provides an interactive command for filing bug reports, feature requests, and questions with automatic environment diagnostics.

## Usage

### Interactive Mode

```bash
gol report
```

Launches an interactive TUI that guides you through:

1. **Report type** — Bug, Feature Request, or Question
2. **Title & Description** — describe the issue
3. **Review** — see auto-collected environment diagnostics and a preview of the issue that will be filed
4. **Confirm & Submit** — file the issue via `gh issue create`

### Non-Interactive Mode

```bash
# File a bug report
gol report --title "Build fails on ARM" --body "When running gol build images..."

# File a feature request
gol report --title "Support ARM builds" --body "Details..." --type feature

# Preview without filing
gol report --title "Build fails" --body "Details" --dry-run

# Print diagnostics as JSON
gol report --diagnostics-only
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--title` | | Issue title (enables non-interactive mode) |
| `--body` | | Issue description |
| `--type` | `bug` | Report type: `bug`, `feature`, `question` |
| `--repo` | `duplicateguid/golem` | Target GitHub repository |
| `--dry-run` | `false` | Preview issue without filing |
| `--diagnostics-only` | `false` | Print diagnostics as JSON and exit |
| `--no-dedupe` | `false` | Skip duplicate issue check |

## Diagnostics Collected

The plugin automatically collects and displays the following before submission:

- Golem CLI version
- OS and architecture
- Go, Docker, Helm, Task, and gh CLI versions
- Active cluster name
- Git branch, commit, and working tree state
- Installed Golem plugins

All diagnostics are best-effort — missing tools show "unknown".

## Prerequisites

- **`gh` CLI** — required for filing issues ([install](https://cli.github.com))
- Must be authenticated: `gh auth login`

## Installation

```bash
# From monorepo (local development)
gol plugin install ./projects/golem-report

# Prebuilt, by name (from the golem release matching your CLI)
gol plugin install report

# Fallback for platforms without a prebuilt asset
gol plugin install report --from-source duplicateguid/golem
```
