+++
title = "Configuration"
description = "Golem configuration files and options."
icon = "settings"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-26T00:00:00+00:00"
draft = false
toc = true
weight = 300
+++

Golem uses these configuration files:

| File | Location | Purpose |
|------|----------|---------|
| `version.yaml` | Project root | Define your project's semantic version |
| `.golem.yaml` | Project root, optional | Name the directories of projects, images and charts when they are not the default ones, paths a security scan skips, and what CI keeps and draws of the build stats |
| `config.yaml` | `$XDG_CONFIG_HOME/golem/config.yaml` (default `~/.config/golem/config.yaml`) on Linux, `~/.golem/config.yaml` elsewhere; overridden by `--config <dir>` or `GOLEM_CONFIG_DIR` (see [File Location](config-yaml/#file-location)) | CLI settings, cluster definitions, and update behavior |

No container registries, Helm remotes or clusters are configured by default. Add
your own with `gol config remote add` and `gol cluster add` (after
`gol plugin install cluster`), or edit `config.yaml` with `gol config edit`.

## Documentation

- [Versioning](versioning/) — How Golem computes semantic versions
- [version.yaml Reference](version-yaml/) — Version file schema
- [.golem.yaml Reference](golem-yaml/) — Directory names, scan exclusions and CI stats settings of a repository
- [config.yaml Reference](config-yaml/) — CLI configuration settings
- [Stats Files](stats-files/) — the saved times of builds, for programs that read them
- [Scan Files](scan-files/) — the saved findings of security scans, for programs that read them
- [Cluster Configuration](cluster-config/) — Configure target clusters for deploy and publish
