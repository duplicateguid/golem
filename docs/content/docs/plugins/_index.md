+++
title = "Plugins"
description = "Extend Golem with plugins — standalone executables that add new commands."
icon = "extension"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-03-24T00:00:00+00:00"
draft = false
toc = true
weight = 250
+++

## Overview

Golem plugins are standalone executables that extend the CLI with additional commands. Each plugin lives in a subdirectory of the plugin directory and declares its metadata in a `plugin.yaml` manifest. Plugins are versioned independently — each has its own `version.yaml` and is released with tags like `plugins/<name>/v1.0.0`.

| OS | Default Plugin Directory |
|----|--------------------------|
| Linux | `$XDG_CONFIG_HOME/golem/plugins/` (when absolute), otherwise `~/.config/golem/plugins/` |
| macOS / Windows | `~/.golem/plugins/` |

Plugins always live under `<config-dir>/plugins/`. `--config <dir>` overrides
`GOLEM_CONFIG_DIR`, and both override the platform defaults above. See
[configuration directory selection](../configuration/config-yaml/#file-location).

Plugins can be:

- **Go-based** — Compiled executables with full flag parsing and native performance
- **Taskfile-based** — Shell wrappers that delegate to [Task](https://taskfile.dev) for scripted workflows

## How Plugins Work

When Golem starts, it scans the plugin directory for subdirectories containing a valid `plugin.yaml` manifest. Each enabled plugin is registered as a Cobra command with native shell completion.

```
<config-dir>/plugins/
├── setup-dev/
│   ├── plugin.yaml
│   ├── Taskfile.yml
│   ├── lib/               # check logic, invoked by the Taskfile
│   └── bin/golem-setup-dev
├── repo-health/
│   ├── plugin.yaml
│   ├── Taskfile.yml
│   ├── lib/
│   └── bin/golem-repo-health
└── update-branches/
    ├── plugin.yaml
    └── bin/golem-update-branches
```

A taskfile-based plugin keeps its decision logic in `lib/*.sh` rather than in a
Taskfile command block. Logic in a command block is unreachable from the test
suite, whose container has no `task`, so it cannot be covered by any test —
which is how `repo-health` came to report failed checks and exit 0, and how
`setup-dev doctor` came to accept any version of any tool. `gol plugin
install` copies the whole plugin directory, so `lib/` travels with it.

> **Note:** Cluster management (`gol cluster add/delete/show/status/switch`) is provided by the first-party [cluster plugin](cluster/): `gol plugin install cluster`.

### Top-Level vs. Parent Commands

By default, plugins register as top-level Golem commands:

```bash
gol setup-dev          # top-level plugin command
gol update-branches    # top-level plugin command
```

Plugins can also register under an existing built-in command using the `parent` field in their manifest. This is useful for plugins that logically extend a built-in feature:

```bash
gol validate repo-health       # plugin registered under 'validate'
```

### Plugin Lifecycle

Plugins support the full management lifecycle through the [`gol plugin`](../cli-reference/plugin/) command:

| Operation | Command |
|-----------|---------|
| Build     | `gol build plugin <name>` |
| Install   | `gol plugin install <source>` |
| Update    | `gol plugin update [name]` |
| Remove    | `gol plugin remove <name>` |
| Enable    | `gol plugin enable <name>` |
| Disable   | `gol plugin disable <name>` |
| List      | `gol plugin list` |
| Info      | `gol plugin info <name>` |

Disabling a plugin keeps it on disk but prevents its commands from registering. This is useful for temporarily removing a plugin from the CLI without losing its configuration.

### Independent Versioning

Each plugin has its own `version.yaml` in its project directory (e.g., `projects/golem-setup-dev/version.yaml`). The version is stamped into `plugin.yaml` at build time by `gol build plugin`. Third-party plugins are released independently with tags in the format `plugins/<name>/v<version>` — a change to one plugin does not require releasing others.

**First-party plugins** (`cluster`, `tools`, `plugin-manager`, `report`, `update-branches`, `repo-health`, `setup-dev`) are the exception: their prebuilt tarballs ship on every Golem release, and `gol plugin install <name>` installs the one from the release matching the running CLI. See [First-party Distribution](distribution/#first-party-distribution).

## Quick Start

### Installing a Plugin

```bash
# A first-party plugin, prebuilt, from the golem release matching your CLI
gol plugin install tools

# From a GitHub release (default for remote sources)
gol plugin install myorg/golem-scan

# From a monorepo subdirectory
gol plugin install my-plugin --from-source myorg/repo

# From a local directory
gol plugin install ./path/to/my-plugin
```

### Managing Plugins

```bash
# List installed plugins
gol plugin list

# Show plugin details
gol plugin info setup-dev

# Update all plugins
gol plugin update

# Disable/enable a plugin
gol plugin disable setup-dev
gol plugin enable setup-dev
```

### Interactive Management

The [Plugin Manager TUI](plugin-manager/) provides an interactive terminal UI for managing installed plugins:

```bash
gol plugin-manager
```

## Bundled Plugins

Golem ships with several official plugins in the monorepo (`projects/golem-<name>/`):

| Plugin | Command | Description |
|--------|---------|-------------|
| [Cluster](cluster/) | `gol cluster` | Add, switch and check the clusters in `config.yaml` |
| [Report](report/) | `gol report` | File bug reports, feature requests, and questions with auto-collected diagnostics |
| [Tools](tools/) | `gol tools` | Opt-in installer (wizard, install, list, doctor) for the tools Golem uses |
| [Plugin Manager](plugin-manager/) | `gol plugin-manager` | Interactive TUI for managing plugins |
| setup-dev | `gol setup-dev` | Bootstrap local development environment |
| repo-health | `gol validate repo-health` | Validate repository configuration |
| update-branches | `gol update-branches` | Batch-update Git branches |

## Next Steps

- [**Cluster**](cluster/) — Manage clusters and switch the kubectl context between them
- [**Report**](report/) — File bug reports, feature requests, and questions from the terminal
- [**Tools**](tools/) — Install the toolchain Golem uses, at the pinned versions
- [**Authoring Plugins**](authoring/) — Create your own plugins with the `plugin.yaml` schema
- [**Distribution**](distribution/) — Package and distribute plugins as tarballs or from source
- [**Plugin Manager**](plugin-manager/) — Interactive TUI for managing plugins
- [**CLI Reference**](../cli-reference/plugin/) — Full command reference for `gol plugin`
