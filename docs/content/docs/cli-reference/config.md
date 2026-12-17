+++
title = "gol config"
description = "View and edit Golem CLI configuration settings."
icon = "settings"
date = "2026-03-14T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 225
+++

## Synopsis

```bash
gol config [command]
```

## Description

View and edit Golem CLI configuration settings stored in `config.yaml`.

Without a subcommand, displays help listing available config operations.

> **Note:** Cluster management commands (`add`, `delete`, `switch`, `show`, `status`) are provided by the [cluster plugin](../../plugins/cluster/) as `gol cluster`. See [Cluster Configuration](../../configuration/cluster-config/) for details.

## Subcommands

### `gol config edit`

Open the Golem `config.yaml` file in your preferred editor.

The editor is determined by the `$EDITOR` environment variable. If `$EDITOR` is not set, the command falls back to `vi` (or `notepad` on Windows). A missing file is created with the default settings first.

```bash
gol config edit

# Override the editor for a single invocation
EDITOR=nano gol config edit
```

### `gol config remote`

Manage remote Helm chart repositories and Docker container registries. Remotes are used by `deploy chart --repo` to resolve repository URLs automatically.

See [`gol config remote`](../config-remote/) for full subcommand documentation (add, list, show, remove).

```bash
gol config remote add        # Interactive wizard
gol config remote list        # List all remotes
gol config remote show helm artifactory
gol config remote remove docker staging
```

## Examples

### Edit the Config File

```bash
gol config edit
# Opens config.yaml in $EDITOR (or vi/notepad as fallback)
```

### Manage Remotes

```bash
# Add a new remote via interactive wizard
gol config remote add

# List all configured remotes
gol config remote list
```

## See Also

- [Configuration File Reference](../../configuration/config-yaml/) — Full `config.yaml` schema and field descriptions
- [Cluster Configuration](../../configuration/cluster-config/) — Cluster types, schema, and management commands
- [Cluster plugin](../../plugins/cluster/) — `gol cluster` (add, delete, show, status, switch)
- [`gol config remote`](../config-remote/) — Manage remote Helm and Docker registries
