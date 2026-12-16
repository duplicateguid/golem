+++
title = "gol config remote"
description = "Manage remote Helm and Docker registries in Golem configuration."
icon = "cloud_sync"
date = "2026-03-31T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 226
+++

## Synopsis

```bash
gol config remote [command]
```

## Description

Manage remote Helm chart repositories and Docker container registries stored in `config.yaml`. Remotes are used by [`gol deploy chart --repo`](../deploy/#gol-deploy-chart-name) to resolve repository URLs and Docker registries automatically.

The `remotes` section in `config.yaml` uses a type-first hierarchy:

```yaml
remotes:
  helm:
    <name>:
      url: <helm-repo-url>
  docker:
    <name>:
      url: <docker-registry-host>
```

When you run `gol deploy chart my-app --repo internal`, the CLI resolves both `remotes.helm.internal` (for the Helm chart source) and `remotes.docker.internal` (for the `--set global.registry=` injection) by the shared name.

### No default remotes

Golem configures no remotes of its own: add the ones you need. A command that needs a remote which
is not configured fails and names it.

Older releases wrote default remotes into `config.yaml`. Those entries stay until you remove them
with `gol config remote remove`.

### Shell Completion

The `show` and `remove` subcommands support two-level shell completion. The first argument completes to `helm` or `docker`; the second completes to the configured remote names for that type.

## Subcommands

### `gol config remote add`

Interactive wizard to add a new Helm chart repository or Docker container registry. Guides you through:

1. **Remote type** — select Helm or Docker
2. **Name** — a short identifier (e.g. `internal`, `staging`)
3. **URL** — the repository or registry URL

If the name already exists, you are prompted to confirm overwriting.

For Helm remotes, the command also runs `helm repo add <name> <url>` to register the repository with the local Helm client. If `helm repo add` fails, a warning is printed but the remote is still saved to config.

```bash
gol config remote add
# Follow the interactive wizard prompts
```

---

### `gol config remote list [type]`

List all configured remotes in a table showing type, name, and URL.

Optionally filter by type. Valid types are `helm` and `docker`.

```bash
# List all remotes
gol config remote list

# List only Helm remotes
gol config remote list helm

# List only Docker remotes
gol config remote list docker
```

**Example output:**

```
TYPE    NAME          URL
helm    internal      https://helm.example.com
docker  internal      registry.example.com
docker  prerelease    prerelease.registry.example.com
docker  release       release.registry.example.com
```

---

### `gol config remote show <type> <name>`

Display the full specification of a single remote.

The first argument is the type (`helm` or `docker`) and the second is the remote name.

```bash
gol config remote show helm internal
```

**Example output:**

```
Remote: internal
  Type:  helm
  URL:   https://helm.example.com
```

---

### `gol config remote remove <type> <name>`

Remove a remote from `config.yaml`.

For Helm remotes, the command also runs `helm repo remove <name>` to unregister the repository from the local Helm client. If `helm repo remove` fails, a warning is printed but the remote is still removed from config.

```bash
# Remove a Helm remote
gol config remote remove helm staging

# Remove a Docker remote
gol config remote remove docker staging
```

## Examples

### Add a Custom Helm Repository

```bash
gol config remote add
# Select: Helm chart repository
# Name: staging-helm
# URL: https://helm.staging.example.com

# Verify it was added
gol config remote list helm
```

### Deploy Using a Custom Remote

```bash
# Add both helm and docker remotes with the same name
gol config remote add   # helm → my-registry → https://helm.example.com
gol config remote add   # docker → my-registry → docker.example.com

# Deploy — resolves both by name
gol deploy chart my-app --repo my-registry --version 1.0.0 --cluster staging
```

### Remove a Remote

```bash
gol config remote remove helm staging-helm
# ✓ helm remote "staging-helm" removed
```

## See Also

- [Configuration File Reference](../../configuration/config-yaml/) — Full `config.yaml` schema including the `remotes` section
- [`gol config`](../config/) — View and edit Golem CLI configuration settings
- [`gol deploy chart`](../deploy/#gol-deploy-chart-name) — Deploy a chart from a configured remote repository
