+++
title = "Command Map"
description = "Visual overview of all Golem CLI commands, subcommands, and cross-command dependencies."
icon = "account_tree"
date = "2026-03-16T00:00:00+00:00"
lastmod = "2026-03-16T00:00:00+00:00"
draft = false
toc = true
weight = 201
+++

## Command Hierarchy

The mindmap below shows every Golem command and its subcommands at a glance.

```mermaid
%%{init: {'theme': 'base', 'themeVariables': {
  'primaryColor': '#24283b',
  'primaryTextColor': '#c0caf5',
  'primaryBorderColor': '#3d59a1',
  'lineColor': '#565f89',
  'secondaryColor': '#1a1b26',
  'tertiaryColor': '#16161e',
  'fontSize': '14px',
  'cScale0': '#192b20',
  'cScaleLabel0': '#9ece6a',
  'cScale1': '#1a2040',
  'cScaleLabel1': '#7aa2f7',
  'cScale2': '#1a2d3a',
  'cScaleLabel2': '#7dcfff',
  'cScale3': '#2a1d3a',
  'cScaleLabel3': '#bb9af7',
  'cScale4': '#3a1d22',
  'cScaleLabel4': '#f7768e',
  'cScale5': '#3a2a1d',
  'cScaleLabel5': '#ff9e64',
  'cScale6': '#2a2a1d',
  'cScaleLabel6': '#e0af68',
  'cScale7': '#1a2e2e',
  'cScaleLabel7': '#73daca',
  'cScale8': '#1a2a3a',
  'cScaleLabel8': '#2ac3de',
  'cScale9': '#1a2e28',
  'cScaleLabel9': '#1abc9c',
  'cScale10': '#261d35',
  'cScaleLabel10': '#9d7cd8',
  'cScalePeer1': '#c0caf5',
  'cScalePeer2': '#c0caf5'
}}}%%
mindmap
  root((golem))
    build
      charts
      dotnet
      go
      haul
      images
      java
      pnpm
      projects
      python
    deploy
      images
      charts
      chart
      s3-assets
    test
      charts
      chart
    validate
      charts
      security
    publish
      images
    config
      edit
      remote
        add
        list
        show
        remove
    generate
      taskfile
      sonar
      gitignore
      docs
      ci
      docs-workflow
    eject
      task
      workflow
    explain
    version
    repo-version   (forwards to the `semver` plugin)
    update
      workspace
    completion
    plugin
      list
      install
      update
      remove
      info
      enable
      disable
```

Commands added by plugins, such as [`gol cluster`](../../plugins/cluster/), are not shown.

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
    P --> S["Generate SBOM"]
    S --> C["Build charts"]
    C --> I["Build images"]
    I --> Push["Push images"]
    Push --> Install["Install charts"]
    Install --> T["Helm tests"]

    style V fill:#24283b,stroke:#7aa2f7,color:#7aa2f7
    style P fill:#24283b,stroke:#9ece6a,color:#9ece6a
    style S fill:#24283b,stroke:#bb9af7,color:#bb9af7
    style C fill:#24283b,stroke:#7dcfff,color:#7dcfff
    style I fill:#24283b,stroke:#e0af68,color:#e0af68
    style Push fill:#24283b,stroke:#f7768e,color:#f7768e
    style Install fill:#24283b,stroke:#f7768e,color:#f7768e
    style T fill:#24283b,stroke:#f7768e,color:#f7768e

    linkStyle 0,1,2,3 stroke:#565f89
    linkStyle 4,5,6 stroke:#565f89
```

> Steps with **blue/green/cyan** borders are the build phase (`RunFullBuild`). Steps with **red** borders are the deploy phase.
