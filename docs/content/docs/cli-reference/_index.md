+++
title = "CLI Reference"
description = "Complete reference for all Golem CLI commands and flags."
icon = "terminal"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 200
+++

The Golem CLI provides commands to build, validate, publish, and deploy your projects.

{{% alert context="info" %}}
See the [Command Map](command-map/) for a visual diagram of all commands, subcommands, and cross-command dependencies.
{{% /alert %}}

## Global Flags

These flags work with all commands:

| Flag | Short | Description |
|------|-------|-------------|
| `--verbose` | `-v` | Enable verbose/debug logging output (includes exact shell commands being executed) |
| `--no-sudo` | | Do not invoke `sudo`; run privileged commands directly and manage permissions yourself. A valueless boolean — write `gol --no-sudo <command>`, not `--no-sudo <value>`. |
| `--fail-on-drift` | | Fail (non-zero exit) when Golem-managed files have drifted, instead of only nagging locally / warning in CI |
| `--skip-preflight` | | Bypass the entire preflight, including the required-tool checks. Debugging-only and unsupported. |
| `--config <dir>` | | Directory holding `config.yaml` and cluster data. Overrides `GOLEM_CONFIG_DIR`; otherwise Linux uses `$XDG_CONFIG_HOME/golem` (when absolute), otherwise `~/.config/golem`. Other platforms use `~/.golem`. See [Configuration](../configuration/config-yaml/). |
| `--prerelease-name <name>` | | Force prerelease with the given identifier (e.g. `alpha`, `pr42`). Takes precedence over `version.yaml` `name` field. |
| `--help` | `-h` | Show help for a command |

### Global flags on commands that wrap another CLI

`gol repo-version` forwards its command line verbatim to the `semver` plugin. The global flags
above are **consumed by Golem** and are not passed on to the wrapped tool, in either position:

```bash
gol --skip-preflight repo-version --json   # both work identically
gol repo-version --json --skip-preflight
```

The wrapped tool's own flags are forwarded untouched. When a wrapped tool defines a flag whose
name collides with one of Golem's, use `--` to hand it over explicitly.

`--prerelease-name` is the one exception: the plugin's `repo-version` defines it with
the same meaning, so Golem forwards it rather than consuming it.

`--help` on this command shows Golem's own help first, then the wrapped
tool's flags below it.

> **Note:** When a command fails, [`gol explain`](explain/) explains the error with AI. See [Troubleshooting > AI-Powered Error Analysis](../troubleshooting/#ai-powered-error-analysis) for details.

## Commands

| Command | Description |
|---------|-------------|
| [`build`](build/) | Build projects, container images, and Helm charts |
| [`ci`](ci/) | CI helpers consumed by generated and meta workflows (`ci detect`) |
| [`completion`](completion/) | Generate shell completion scripts |
| [`config`](config/) | View and edit CLI configuration |
| [`deploy`](deploy/) | Build, push, and install to a target cluster |
| [`eject`](eject/) | Take ownership of Golem-managed files (taskfile steps, workflows) |
| [`explain`](explain/) | Explain a failed command with AI |
| [`generate`](generate/) | Generate CI/CD workflows, taskfiles, docs, and `.gitignore` (interactive wizard or `generate all`), with `--update` |
| [`plugin`](plugin/) | Manage Golem plugins (install, update, list, remove, enable/disable) |
| [`preflight`](preflight/) | Check the toolchain against supported version ranges and report versions and shadowing |
| [`publish`](publish/) | Publish container images to registries |
| [`repo-version`](repo-version/) | Compute the repository version (forwards to the `semver` plugin) |
| [`test`](test/) | Run Helm tests against deployed charts |
| [`update`](update/) | Check for and install CLI updates |
| [`validate`](validate/) | Validate Helm charts and run security scans |
| [`version`](version/) | Display the Golem CLI tool version |

### Common subcommands

| Command | Description |
|---------|-------------|
| [`gol generate all [--update]`](generate/#generate-all--non-interactive-batch-generation) | Run every applicable generator without prompts; `--update` refreshes existing generated files |
| [`gol build projects <name...>`](build/) | Build one or more projects (no names = all) |
| [`gol build images <name...>`](build/) | Build container images (no names = all) |
| [`gol build charts`](build/) | Lint and package all Helm charts |
| [`gol build --plan`](build/#previewing-the-build-pipeline), [`gol publish --plan`](publish/#previewing-publish-steps) | Show which steps run a built-in default and which an overriding task, without running them |
| [`gol eject task [step]`](eject/#eject-task--override-file--flatten-include) | Take ownership of a taskfile step in `golem-tasks.yaml` |
| [`gol eject workflow [name]`](eject/#eject-workflow--in-place-golemkeep-marker) | Take ownership of a generated workflow with a `# golem:keep` marker |
| [`gol validate charts`](validate/) | Validate Helm charts with containerized linting |
| [`gol validate security`](validate/) | Run Grype security scans |
| [`gol publish images`](publish/#gol-publish-images) | Push container images to a registry |
| [`gol deploy s3-assets`](deploy/#gol-deploy-s3-assets) | Sync S3 assets to a cluster |
| [`gol config edit`](config/) | Open the config file in your editor |
| [`gol cluster add`, `delete`, `show`, `status`, `switch`](../plugins/cluster/) | Manage clusters (cluster plugin) |

## Quick Examples

```bash
# Full build pipeline
gol build

# Build a specific project
gol build projects api

# After a command fails, have AI explain the error
gol explain

# Configure the AI model by setting `ai-model` in config.yaml: gol config edit

# Cluster management (needs: gol plugin install cluster)
gol cluster show
gol cluster switch staging
gol cluster add
gol cluster status

# Generate shell completions
gol completion bash > "$(gol completion bash --print-path)"

# Manage configuration
gol config edit

# Deploy to a cluster
gol deploy --cluster staging

# Generate project scaffolding (workflows, taskfiles, docs)
gol generate

# Manage plugins
gol plugin list
gol plugin install myorg/golem-scan
gol plugin info golem-scan

# Check the toolchain and inspect versions / shadowing (never installs)
gol preflight
gol preflight --check   # CI gate: non-zero if anything mandatory is missing
                           # or outside its supported version range

# Publish container images to a cluster's registries
gol publish --cluster staging

# Compute project version (needs: gol plugin install semver)
gol repo-version --json

# Run Helm tests against deployed charts
gol test charts

# Validate Helm charts
gol validate charts

# Show CLI version
gol version
```
