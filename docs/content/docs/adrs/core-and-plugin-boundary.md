+++
title = 'Core and Plugin Boundary'
draft = false
icon = "description"
weight = 10
description = 'Which commands ship in the core binary, which ship as plugins, and the contract between them.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["architecture", "plugins"]
+++

## Context

Golem is one CLI, `gol`, that drives a repository's whole build pipeline: build, validate, test,
deploy and publish. Some commands sit on that pipeline path and must behave identically on a
developer's machine and in CI. Others are conveniences (cluster selection, repository health,
developer setup) that change at their own pace and that third parties may want to add to.

A plugin is a separate binary. It cannot import the core's `internal/` packages, so anything that
needs core internals in-process cannot be a plugin.

## Decision

### What stays in core

The core binary holds every command that runs the pipeline or must import core `internal/` at run
time: `build`, `validate`, `test`, `deploy`, `publish`, `generate`, `eject`, `update` (with
`update workspace`), `preflight`, `repo-version`, `version`, `config`, `ci`, `plugin` and
`completion`. They ship together at one version.

A command stays in core when it takes part in the pipeline, shares the task runner's state, or
needs core internals in-process. `generate`, `eject` and `update workspace` are core because they
share the in-process render plan (`internal/generators.RenderPlan`) and the ownership predicate
(`IsOwned`): drift detection compares against the exact bytes `generate` writes.

### Everything else is a plugin

A plugin is a directory under the config directory's plugin directory with a `plugin.yaml`
manifest. The manifest carries `apiVersion`, `name`, `version`, `command`, `golemMajor`, and
optionally `parent`, `subcommands`, `platforms`, `hooks`, `enabled` and `prebuilt`.

Core discovers plugins before Cobra parses arguments and registers each as a command, so plugin
subcommands and shell completion work natively.

### The plugin contract

Core runs the plugin's command with stdin, stdout and stderr forwarded, and with these variables
set:

| Variable | Meaning |
|---|---|
| `GOLEM_VERSION` | The running CLI's version |
| `GOLEM_CONFIG_DIR` | The per-user configuration directory |
| `GOLEM_ACTIVE_CLUSTER` | The active cluster from `config.yaml` |
| `GOLEM_VERBOSE` | Whether verbose mode is on |
| `GOLEM_PLUGIN_NAME` | The plugin's name |
| `GOLEM_PLUGIN_DIR` | The plugin's install directory |
| `GOLEM_BIN` | The running `gol` binary |

A plugin that calls back into the CLI uses `GOLEM_BIN`, never a bare `gol` on `PATH`. A plugin's
non-zero exit code is passed through unchanged.

A `golemMajor` that differs from the CLI's major is reported as a warning and never enforced.

### First-party plugins

The first-party plugins (`cluster`, `plugin-manager`, `repo-health`, `report`, `setup-dev`,
`tools`, `update-branches`) live in this repository under `projects/golem-<name>`. They are built
and attached to every core release and install by bare name, `gol plugin install <name>`, from the
release matching the running CLI (the latest release for a non-release build). Install is
transactional: a failed install leaves nothing behind and restores what it displaced.

`cluster` is a plugin. It only edits `clusters` and `active-cluster` in `config.yaml`; core keeps
reading those keys for `deploy`, `test` and `publish`, and keeps `deploy`'s kube-context guard.
Running `gol cluster` without the plugin fails with an install hint attached to Cobra's
unknown-command error, so no stand-in command holds the name.

## Consequences

- Everything on the pipeline path has one version, so local and CI behaviour match and there is no
  plugin version skew where it matters.
- Plugins get an independent lifecycle and give third parties a way to extend the CLI.
- The `cluster` plugin has its own `config.yaml` reader and writer, so a change to the `clusters`
  schema is made in core and in the plugin.
- A plugin's `--help` is answered from `plugin.yaml` and does not list its flags.
- The `cluster` plugin exits 2 on a usage error, where core exits 1.
- Adding a first-party plugin is one entry in `firstPartyPlugins`
  (`internal/plugin/firstparty.go`) plus its release asset.

## Alternatives considered

- **Pipeline commands behind a plugin wire protocol.** Rejected: it puts version skew on the
  pipeline path, and there is no stable contract to freeze.
- **`generate`, `eject` and `update workspace` as plugins.** Rejected: a plugin cannot import the
  render plan, so drift detection could not compare against what `generate` writes.
