+++
title = 'Per-User Configuration Directory'
draft = false
icon = "description"
weight = 100
description = 'The config directory is chosen from flags and the environment, defaulting to a per-user XDG directory.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["configuration", "plugins", "developer-experience"]
+++

## Context

The config directory holds `config.yaml`, cluster data and installed plugins.
The same command runs on developer machines, in CI and in the runner image,
which exports `XDG_CONFIG_HOME`. If the directory depended on file permissions
or on who ran the command, a root run could leave behind a directory a normal
user cannot write, and plugins installed in one context would not be found in
another.

## Decision

The config directory is resolved in this order:

1. `--config <dir>`;
2. `GOLEM_CONFIG_DIR`;
3. on Linux, `$XDG_CONFIG_HOME/golem` when `XDG_CONFIG_HOME` is an absolute
   path, otherwise `~/.config/golem`;
4. on macOS and Windows, `~/.golem`.

- **`/etc/golem` is never chosen by default and is never a fallback.** It is
  used only when named explicitly.
- **Fallback applies only to the automatic choice.** If the auto-selected
  directory cannot be created or read, Linux falls back to `~/.config/golem`;
  elsewhere Golem reports that the directory cannot be created and names
  `--config` and `GOLEM_CONFIG_DIR`. An explicit choice is never redirected: if
  it cannot be used, Golem warns that configuration will not be saved.
- **A root run uses root's own directory.** Sharing configuration between users
  is an explicit choice made with `--config` or `GOLEM_CONFIG_DIR`.
- **Permissions:** the per-user directory is created `0700`, an explicitly
  chosen machine-wide `/etc/golem` `0755`. `config.yaml` is `0644` until it
  holds a secret, such as a cluster password, and is then tightened to `0600`.
- **Plugins receive the resolved directory** as `GOLEM_CONFIG_DIR`.

## Consequences

- The choice depends on flags and the environment. Only the Linux fallback
  looks at the filesystem, so resolution is predictable and testable (see
  [Test Tiers and Isolation From the Machine](../test-tiers-and-isolation/)).
- It follows the XDG Base Directory specification, so the runner image's
  `XDG_CONFIG_HOME` takes effect, and plugins installed in one context are
  discovered in the others.
- `sudo gol` and `gol` do not share configuration implicitly.
