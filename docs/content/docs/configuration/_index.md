+++
title = "Configuration"
description = "Golem configuration files and options."
icon = "settings"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-02-26T00:00:00+00:00"
draft = false
toc = true
weight = 300
+++

Golem uses two configuration files:

| File | Location | Purpose |
|------|----------|---------|
| `version.yaml` | Project root | Define your project's semantic version |
| `config.yaml` | `$XDG_CONFIG_HOME/golem/config.yaml` (default `~/.config/golem/config.yaml`) on Linux, `~/.golem/config.yaml` elsewhere; overridden by `--config <dir>` or `GOLEM_CONFIG_DIR` (see [File Location](config-yaml/#file-location)) | CLI settings, cluster definitions, and update behavior |

## Documentation

- [Versioning](versioning/) — How Golem computes semantic versions
- [version.yaml Reference](version-yaml/) — Version file schema
- [config.yaml Reference](config-yaml/) — CLI configuration settings
- [Cluster Configuration](cluster-config/) — Configure target clusters for deploy and publish
