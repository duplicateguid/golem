+++
title = "Plugins"
description = "Extend Golem with plugins — standalone executables that add new commands."
icon = "extension"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 250
+++

## Overview

Golem plugins are standalone executables that extend the CLI with additional commands. Each
plugin declares its metadata in a `plugin.yaml` manifest, is versioned on its own and is published
from a GitHub repo. `gol plugin install <name>` finds the repo through the
[plugin index](repos/), and installed versions are kept in the [plugin store](store/):

| OS | Plugin store |
|----|--------------|
| Linux | `$XDG_CONFIG_HOME/golem/plugin-store/` (when absolute), otherwise `~/.config/golem/plugin-store/` |
| macOS / Windows | `~/.golem/plugin-store/` |

The store is always `<config-dir>/plugin-store/`. `--config <dir>` overrides
`GOLEM_CONFIG_DIR`, and both override the platform defaults above. See
[configuration directory selection](../configuration/config-yaml/#file-location). Older
releases kept plugins in `<config-dir>/plugins/`; they are
[migrated](store/#migration-from-the-flat-directory) on first start.

Plugins can be:

- **Go-based** — Compiled executables with full flag parsing and native performance
- **Taskfile-based** — Shell wrappers that delegate to [Task](https://taskfile.dev) for scripted workflows

## How Plugins Work

When Golem starts, it reads the store's state file and the manifest of each plugin's active
version (or the version a [workspace lock](workspace/) pins). Each enabled plugin is registered as
a Cobra command with native shell completion. Start-up runs no plugin code: flags and subcommands
come from the manifest, or from the cached answer of a plugin that
[describes itself](self-description/).

```
<config-dir>/plugin-store/
├── state.json
├── setup-dev/
│   └── 1.4.0/
│       ├── plugin.yaml
│       ├── Taskfile.yml
│       ├── lib/               # check logic, invoked by the Taskfile
│       └── bin/golem-setup-dev
└── update-branches/
    ├── 1.1.0/
    └── 1.2.0/
```

A taskfile-based plugin keeps its decision logic in `lib/*.sh` rather than in a
Taskfile command block. Logic in a command block is unreachable from the test
suite, whose container has no `task`, so it cannot be covered by any test —
which is how `repo-health` came to report failed checks and exit 0, and how
`setup-dev doctor` came to accept any version of any tool. `gol plugin
install` copies the whole plugin directory, so `lib/` travels with it.

> **Note:** Cluster management (`gol cluster add/delete/show/status/switch`) is provided by the [cluster plugin](cluster/): `gol plugin install cluster`.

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
| Search    | `gol plugin search [query]` |
| Install   | `gol plugin install <source>` |
| Update    | `gol plugin update [name]` |
| Roll back | `gol plugin rollback <name>` |
| Remove    | `gol plugin remove <name>` |
| Enable    | `gol plugin enable <name>` |
| Disable   | `gol plugin disable <name>` |
| List      | `gol plugin list` |
| Info      | `gol plugin info <name>` |
| Sync a workspace | `gol plugin sync` |
| Migrate the old directory | `gol plugin migrate` |
| Manage repos | `gol plugin repo add\|remove\|list\|refresh\|hooks` |

Disabling a plugin keeps it on disk but prevents its commands from registering. This is useful for temporarily removing a plugin from the CLI without losing its configuration.

### Independent Versioning

Each plugin has its own `version.yaml` in its project directory (e.g., `projects/golem-setup-dev/version.yaml`). The version is stamped into `plugin.yaml` at build time by `gol build plugin`. A plugin is released with tags that follow its repo's tag pattern, so a change to one plugin does not require releasing others. See [Publishing a Plugin Repo](publishing/).

The plugins of `duplicateguid/golem` (`cluster`, `tools`, `plugin-manager`, `report`, `update-branches`, `repo-health`, `setup-dev`) are on the `core` track: their prebuilt packages ship on every Golem release, and `gol plugin install <name>` installs the one from the release matching the running CLI. See [Tracks](repos/#tracks-how-releases-map-to-versions).

## Quick Start

### Installing a Plugin

```bash
# By name, through the plugin index (prebuilt, from the golem release matching your CLI)
gol plugin install tools

# From a repo you added to the index
gol plugin repo add acme/golem-extras
gol plugin install lint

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

The [Plugin Manager](plugin-manager/) is a terminal screen for installed plugins, the plugins the index offers, updates and repos:

```bash
gol plugin-manager
```

## Plugins of the Golem Repos

These plugins are published from `duplicateguid/golem` (`projects/golem-<name>/`), apart from
`semver`, which comes from `duplicateguid/golem-plugins`:

| Plugin | Command | Description |
|--------|---------|-------------|
| [Cluster](cluster/) | `gol cluster` | Add, switch and check the clusters in `config.yaml` |
| [Report](report/) | `gol report` | File bug reports, feature requests, and questions with auto-collected diagnostics |
| [Tools](tools/) | `gol tools` | Opt-in installer (wizard, install, list, doctor) for the tools Golem uses |
| [Plugin Manager](plugin-manager/) | `gol plugin-manager` | Interactive TUI for managing plugins |
| setup-dev | `gol setup-dev` | Bootstrap local development environment |
| repo-health | `gol validate repo-health` | Validate repository configuration |
| update-branches | `gol update-branches` | Batch-update Git branches |
| semver | used by `gol` | Version resolution; [required](repos/#required-plugins) |

## Next Steps

- [**Plugin Index and Repos**](repos/) — Where `gol plugin install <name>` finds a plugin
- [**Hook Consent**](hooks/) — When a plugin's install code runs, and who allows it
- [**The Plugin Store**](store/) — Installed versions, rollback and the migration
- [**Workspace Plugins**](workspace/) — Pin a repository's plugins with `.golem/plugins.lock`
- [**Self-description and Version Ranges**](self-description/) — `__golem-describe` and `golemVersion`
- [**Publishing a Plugin Repo**](publishing/) — Release plugins others can install by name

- [**Cluster**](cluster/) — Manage clusters and switch the kubectl context between them
- [**Report**](report/) — File bug reports, feature requests, and questions from the terminal
- [**Tools**](tools/) — Install the toolchain Golem uses, at the pinned versions
- [**Authoring Plugins**](authoring/) — Create your own plugins with the `plugin.yaml` schema
- [**Distribution**](distribution/) — Package and distribute plugins as tarballs or from source
- [**Plugin Manager**](plugin-manager/) — A terminal screen for managing plugins
- [**CLI Reference**](../cli-reference/plugin/) — Full command reference for `gol plugin`
