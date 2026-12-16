+++
title = "gol completion"
description = "Generate shell completion scripts for Golem."
icon = "code"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-02-27T00:00:00+00:00"
draft = false
toc = true
weight = 220
+++

## Synopsis

```bash
gol completion [bash|zsh|fish|powershell]
gol completion bash --print-path
```

## Description

Generate shell completion scripts for Golem. Completions allow your shell to auto-complete command names, subcommands, and flags when you press `Tab`.

Requires exactly one argument: `bash`, `zsh`, `fish`, or `powershell`.

`--print-path` (bash only) prints where the script belongs, the
[`completion-file`](../../configuration/config-yaml/) setting, instead of the
script itself. The repository's install and uninstall tasks use it, so they
write and remove the same file an update refreshes. An install under another
name, such as `gol-dev`, gets `<name>.completion` in the same directory.

## Setup

### Bash

```bash
# Save a per-user completion script in <config-dir>/gol.completion
# (default ~/.config/golem on Linux), which auto-update refreshes
mkdir -p ~/.config/golem
gol completion bash > ~/.config/golem/gol.completion
echo 'source ~/.config/golem/gol.completion' >> ~/.bashrc
```

### Zsh

```bash
gol completion zsh > "${fpath[1]}/_gol"
```

### Fish

```bash
gol completion fish > ~/.config/fish/completions/gol.fish
```

### PowerShell

```powershell
gol completion powershell > gol.ps1
```

## Examples

### Generate Bash Completions

```bash
mkdir -p ~/.config/golem
gol completion bash > ~/.config/golem/gol.completion
source ~/.config/golem/gol.completion
```

### Generate Zsh Completions

```bash
gol completion zsh > "${fpath[1]}/_gol"
```

## See Also

- [Getting Started](../../getting-started/) — Installation and setup
