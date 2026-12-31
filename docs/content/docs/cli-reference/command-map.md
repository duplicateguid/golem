+++
title = "Command Map"
description = "Every gol command and subcommand, and which commands call which."
icon = "account_tree"
date = "2026-03-16T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 201
+++

## All Commands

Every built-in command and subcommand of `gol`. Run any of them with `--help` for its flags.

| Command | What it does | Reference |
|---------|--------------|-----------|
| `gol build` | Run the full build pipeline | [build](../build/) |
| `gol build blood` | Build a Blood project | [build](../build/) |
| `gol build charts` | Build Helm charts | [build](../build/) |
| `gol build dotnet` | Build a .NET project | [build](../build/) |
| `gol build go` | Build a Go project | [build](../build/) |
| `gol build haul` | Build a haul from a component manifest | [build](../build/) |
| `gol build images` | Build container images | [build](../build/) |
| `gol build java` | Build a Java/Maven project | [build](../build/) |
| `gol build plugin` | Build a Golem plugin | [build](../build/) |
| `gol build plugin-descriptor` | Merge plugin descriptor fragments for a release | [build](../build/) |
| `gol build pnpm` | Build a pnpm/Node frontend project | [build](../build/) |
| `gol build projects` | Build projects | [build](../build/) |
| `gol build python` | Build a Python project | [build](../build/) |
| `gol build sbom` | Generate SBOMs for the repository and container images | [build](../build/) |
| `gol ci` | CI helpers for generated and reusable workflows | [ci](../ci/) |
| `gol ci detect` | Print the machine-readable repository shape | [ci](../ci/) |
| `gol completion` | Generate shell completion scripts | [completion](../completion/) |
| `gol config` | Manage CLI configuration | [config](../config/) |
| `gol config edit` | Open the config file in an editor | [config](../config/) |
| `gol config remote` | Manage remote Helm and Docker registries | [config-remote](../config-remote/) |
| `gol config remote add` | Add a remote Helm repository or Docker registry | [config-remote](../config-remote/) |
| `gol config remote list` | List configured remotes | [config-remote](../config-remote/) |
| `gol config remote remove` | Remove a remote | [config-remote](../config-remote/) |
| `gol config remote show` | Show one remote | [config-remote](../config-remote/) |
| `gol deploy` | Build, push and install to a target cluster | [deploy](../deploy/) |
| `gol deploy chart` | Install one Helm chart | [deploy](../deploy/) |
| `gol deploy charts` | Install all charts | [deploy](../deploy/) |
| `gol deploy images` | Push images to the target cluster registries | [deploy](../deploy/) |
| `gol deploy profiles` | Inspect the override profiles of a cluster | [deploy](../deploy/) |
| `gol deploy profiles list` | List the override profiles of a cluster and the charts each touches | [deploy](../deploy/) |
| `gol deploy s3-assets` | Sync S3 assets to a cluster | [deploy](../deploy/) |
| `gol eject` | Take ownership of Golem-managed files | [eject](../eject/) |
| `gol eject ci` | Expand the thin ci.yaml into the full inline pipeline | [eject](../eject/) |
| `gol eject task` | Eject a managed taskfile step | [eject](../eject/) |
| `gol eject workflow` | Eject a managed GitHub Actions workflow | [eject](../eject/) |
| `gol explain` | Explain a failed command with AI | [explain](../explain/) |
| `gol generate` | Generate project files, interactively without arguments | [generate](../generate/) |
| `gol generate all` | Run every applicable generator without prompts | [generate](../generate/) |
| `gol generate ci` | Generate the ci.yaml workflow | [generate](../generate/) |
| `gol generate docs` | Scaffold or update a Hugo docs site | [generate](../generate/) |
| `gol generate docs-workflow` | Generate the GitHub Pages deploy workflow | [generate](../generate/) |
| `gol generate gitignore` | Add required entries to .gitignore | [generate](../generate/) |
| `gol generate taskfile` | Create or merge required tasks in taskfile.yml | [generate](../generate/) |
| `gol plugin` | Manage plugins | [plugin](../plugin/) |
| `gol plugin disable` | Disable a plugin without removing it | [plugin](../plugin/) |
| `gol plugin enable` | Enable a disabled plugin | [plugin](../plugin/) |
| `gol plugin info` | Show one installed plugin | [plugin](../plugin/) |
| `gol plugin install` | Install a plugin | [plugin](../plugin/) |
| `gol plugin list` | List installed plugins | [plugin](../plugin/) |
| `gol plugin migrate` | Move installed plugins into the versioned store | [plugin](../plugin/) |
| `gol plugin remove` | Remove a plugin | [plugin](../plugin/) |
| `gol plugin repo` | Manage the repos plugins are offered from | [plugin](../plugin/) |
| `gol plugin repo add` | Add a repo to the plugin index | [plugin](../plugin/) |
| `gol plugin repo hooks` | Allow, deny or ask about the hooks of a repo's plugins | [plugin](../plugin/) |
| `gol plugin repo list` | List the repos of the plugin index | [plugin](../plugin/) |
| `gol plugin repo refresh` | Fetch what the indexed repos offer | [plugin](../plugin/) |
| `gol plugin repo remove` | Remove a repo you added | [plugin](../plugin/) |
| `gol plugin rollback` | Switch a plugin back to its previous version | [plugin](../plugin/) |
| `gol plugin search` | Search the plugins the indexed repos offer | [plugin](../plugin/) |
| `gol plugin sync` | Install the plugin versions a workspace lock pins | [plugin](../plugin/) |
| `gol plugin update` | Update installed plugins | [plugin](../plugin/) |
| `gol preflight` | Check required tools and report what Golem uses | [preflight](../preflight/) |
| `gol publish` | Publish container images | [publish](../publish/) |
| `gol publish images` | Publish container images to a registry | [publish](../publish/) |
| `gol repo-version` | Compute the repository version with the semver plugin | [repo-version](../repo-version/) |
| `gol test` | Run Helm tests against a target cluster | [test](../test/) |
| `gol test chart` | Run Helm tests for one chart | [test](../test/) |
| `gol test charts` | Run Helm tests for all charts | [test](../test/) |
| `gol update` | Check for and install CLI updates | [update](../update/) |
| `gol update workspace` | Reconcile Golem-managed content in the repository | [update](../update/) |
| `gol validate` | Validate Helm charts or run security checks | [validate](../validate/) |
| `gol validate charts` | Validate Helm charts | [validate](../validate/) |
| `gol validate security` | Run security validation | [validate](../validate/) |
| `gol version` | Display the CLI version | [version](../version/) |

`gol help` shows help for any command. Commands added by plugins, such as
[`gol cluster`](../../plugins/cluster/), are not listed: see [Plugins](../../plugins/).

## Cross-Command Dependencies

Some commands internally call other commands at runtime.
The diagram below shows these three relationships:

```mermaid
%%{init: {'theme': 'base', 'themeVariables': { 'primaryColor': '#24283b', 'primaryTextColor': '#c0caf5', 'primaryBorderColor': '#3d59a1', 'lineColor': '#565f89', 'fontSize': '14px' }}}%%
graph LR
    deploy -- "calls RunFullBuild" --> build
    build -- "calls RunHelmValidation" --> validate
    deploy_images["deploy images"] -. "unless --skip-build" .-> build

    style deploy fill:#24283b,stroke:#7aa2f7,color:#c0caf5
    style build fill:#24283b,stroke:#9ece6a,color:#c0caf5
    style validate fill:#24283b,stroke:#bb9af7,color:#c0caf5
    style deploy_images fill:#24283b,stroke:#7aa2f7,color:#c0caf5

    linkStyle 0 stroke:#7aa2f7
    linkStyle 1 stroke:#9ece6a
    linkStyle 2 stroke:#565f89,stroke-dasharray:5
```

| Source | Target | Description |
|--------|--------|-------------|
| [`deploy`](../deploy/) | [`build`](../build/) | Running `gol deploy` executes the full build pipeline before pushing images and installing charts |
| [`build`](../build/) | [`validate`](../validate/) | The build pipeline validates Helm charts as its first step (skippable with `--skip-validation`) |
| [`deploy images`](../deploy/#gol-deploy-images-name) | [`build`](../build/) | Builds container images before pushing, unless `--skip-build` is set |

## Deploy Pipeline Flow

When you run `gol deploy` without a subcommand, this end-to-end pipeline executes:

```mermaid
%%{init: {'theme': 'base', 'themeVariables': { 'primaryColor': '#24283b', 'primaryTextColor': '#c0caf5', 'primaryBorderColor': '#3d59a1', 'lineColor': '#565f89', 'fontSize': '14px' }}}%%
graph LR
    V["Validate charts"] --> P["Build projects"]
    P --> C["Build charts"]
    C --> I["Build images"]
    I --> Push["Push images"]
    Push --> Install["Install charts"]
    Install --> T["Helm tests"]

    style V fill:#24283b,stroke:#7aa2f7,color:#7aa2f7
    style P fill:#24283b,stroke:#9ece6a,color:#9ece6a
    style C fill:#24283b,stroke:#7dcfff,color:#7dcfff
    style I fill:#24283b,stroke:#e0af68,color:#e0af68
    style Push fill:#24283b,stroke:#f7768e,color:#f7768e
    style Install fill:#24283b,stroke:#f7768e,color:#f7768e
    style T fill:#24283b,stroke:#f7768e,color:#f7768e

    linkStyle 0,1,2 stroke:#565f89
    linkStyle 3,4,5 stroke:#565f89
```

> Steps with **blue/green/cyan** borders are the build phase (`RunFullBuild`). Steps with **red** borders are the deploy phase.
