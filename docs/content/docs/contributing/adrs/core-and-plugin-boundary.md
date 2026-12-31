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

This decision was revised on 2026-12-20, when an index of plugin repos replaced the list of
first-party plugins compiled into core. Text changed or added by that revision is marked
*(Revised 2026-12-20)*; where it replaced earlier text, the earlier wording is quoted after it.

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

*(Revised 2026-12-20)* A plugin is a versioned directory in the config directory's
[plugin store](/docs/plugins/store/) with a `plugin.yaml` manifest. The manifest carries
`apiVersion`, `name`, `version`, `command`, `golemVersion` or `golemMajor`, and optionally
`parent`, `subcommands`, `platforms`, `hooks`, `enabled`, `describe` and `prebuilt`. Originally:
"a directory under the config directory's plugin directory", with a required `golemMajor` and no
`golemVersion` or `describe`.

Core discovers plugins before Cobra parses arguments and registers each as a command, so plugin
subcommands and shell completion work natively. *(Revised 2026-12-20)* Discovery runs no plugin
code: flags come from the manifest or from the cached answer of a plugin that
[describes itself](/docs/plugins/writing/self-description/).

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
| `GOLEM_PLUGIN_DIR` | *(Revised 2026-12-20)* The directory of the plugin version that runs (originally "the plugin's install directory") |
| `GOLEM_BIN` | The running `gol` binary |

A plugin that calls back into the CLI uses `GOLEM_BIN`, never a bare `gol` on `PATH`. A plugin's
non-zero exit code is passed through unchanged.

*(Revised 2026-12-20)* A `golemVersion` range (or `golemMajor`) that does not include the running
CLI is reported as a warning and never enforced. Originally: "A `golemMajor` that differs from the
CLI's major".

### An index names where plugins come from

*(Revised 2026-12-20; replaces the section "First-party plugins")* Core holds no list of plugins. `gol plugin install <name>` resolves the name
through the [plugin index](/docs/plugins/repos/), a set of layers in order of trust: a **seed**
compiled into core, the plugin manager's index, the repos the user adds, and the repos a
workspace declares. The seed is the minimum core needs to bootstrap: the repo of the plugin
manager and the repo of `semver`, the one plugin core requires, plus the reserved names that only
built-in repos may supply. Everything else is learned from the index at run time, so adding a
plugin to the Golem distribution changes the plugin manager's index, not core.

Originally, under "First-party plugins": "The first-party plugins (`cluster`, `plugin-manager`,
`repo-health`, `report`, `setup-dev`, `tools`, `update-branches`) live in this repository under
`projects/golem-<name>`. They are built and attached to every core release and install by bare
name, `gol plugin install <name>`, from the release matching the running CLI (the latest release
for a non-release build). Install is transactional: a failed install leaves nothing behind and
restores what it displaced."

### Plugins live in their own repos

*(Revised 2026-12-20)* Plugins are published from GitHub repos, each with a `golem-plugins.yaml` descriptor and its own
release tags (see [Publishing a Plugin Repo](/docs/plugins/writing/publishing/)). Core does not treat
any repo as the home of plugins: `duplicateguid/golem` is one repo of the index, on the `core`
track, whose plugins (`cluster`, `plugin-manager`, `report`, `tools`) are built and attached to
every core release and install from the release matching the running CLI. `repo-health`,
`setup-dev` and `update-branches` are no longer offered: an installed copy keeps working, is never
removed automatically, and shows as no longer offered by the repo it came from. `semver` comes from
`duplicateguid/golem-plugins`, on the `own` track,
released on its own. Install is transactional: a failed install leaves nothing behind and restores
what it displaced. Hooks run without asking only for plugins installed from a local path or from
a built-in repo: one in the seed, or one listed by the plugin manager's index as it ships. Every
other repo's hooks, including those of repos the user adds, run only with
[consent](/docs/plugins/hooks/).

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
- The `cluster` plugin exits 2 on a usage error, where core exits 1.

Consequences of the 2026-12-20 revision:

- A plugin's `--help` is answered from `plugin.yaml`, or from its cached self-description, which
  lists its flags. Originally it was answered from `plugin.yaml` alone and listed no flags.
- Adding a plugin to the Golem release is an entry in the plugin manager's index
  (`projects/golem-plugin-manager/golem-plugin-index.yaml`) plus its build job and release asset;
  the release guards fail until they agree. Originally it was an entry in `firstPartyPlugins`
  (`internal/plugin/firstparty.go`) plus its release asset.
- Anyone can publish plugins that install by name, from a repo the user adds. Such a repo cannot
  supply a reserved name to a bare-name install; an explicit `owner/repo:name` or a local install
  still can.
- Before the plugin manager is installed or the index is refreshed, only the seed's names resolve.

## Alternatives considered

- **Pipeline commands behind a plugin wire protocol.** Rejected: it puts version skew on the
  pipeline path, and there is no stable contract to freeze.
- **`generate`, `eject` and `update workspace` as plugins.** Rejected: a plugin cannot import the
  render plan, so drift detection could not compare against what `generate` writes.
- **A list of first-party plugins compiled into core.** Replaced (2026-12-20): every new plugin
  needed a core release, and core named one repo as the home of all plugins.
