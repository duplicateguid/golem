+++
title = "Plugin Manager"
description = "Interactive terminal UI for browsing, installing, and managing Golem plugins."
icon = "widgets"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-03-21T00:00:00+00:00"
draft = false
toc = true
weight = 3
+++

## Overview

The Plugin Manager is a Golem plugin that provides an interactive terminal UI (TUI) for managing plugins. It combines the functionality of all `gol plugin` subcommands into a single, browsable interface.

## Installation

```bash
gol plugin install plugin-manager
```

The plugin manager is a first-party plugin, installed prebuilt from the Golem release matching your CLI; see [First-party Distribution](../distribution/#first-party-distribution). Use `--from-source duplicateguid/golem` only as a fallback on platforms without a prebuilt asset (it needs Go and task).

## Usage

```bash
gol plugin-manager
```

## Interface

The TUI shows all installed plugins. Each plugin displays its name, description, version, and status.

### Status Icons

| Icon | Meaning |
|------|---------|
| `●` (green) | Installed and enabled |
| `○` (yellow) | Installed but disabled |

### Keyboard Shortcuts

| Key | Action |
|-----|--------|
| `Enter` | Show plugin detail view |
| `i` | Install selected plugin |
| `u` | Update selected plugin |
| `x` | Remove selected plugin (with confirmation) |
| `e` | Toggle enable/disable |
| `r` | Refresh plugin list |
| `/` | Filter plugins by name |
| `Esc` | Back (from detail view) |
| `q` | Quit |

## Detail View

Press `Enter` on a plugin to see its full details:

- **Version** — Installed version, with update indicator if available
- **Author** — Plugin author
- **Description** — Plugin summary
- **Status** — Installed/enabled state
- **Source** — Installation source (git URL, release, or local)
- **Install type** — How the plugin was installed
- **Command** — The Golem command path (e.g., `gol validate repo-health`)

All keyboard shortcuts for actions (`i`, `u`, `x`, `e`) work from the detail view.

## See Also

- [Plugin Overview](../) — How plugins work and quick start guide
- [CLI Reference](../../cli-reference/plugin/) — Full command reference for `gol plugin`
