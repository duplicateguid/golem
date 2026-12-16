# golem-setup-dev

A **taskfile-based** Golem plugin that bootstraps and verifies a developer
workstation for working on Golem-managed projects.

## What It Does

| Command | Purpose |
|---------|---------|
| `gol setup-dev` | Run all checks (default) |
| `gol setup-dev doctor` | Verify all required tools are installed with correct versions |
| `gol setup-dev go-env` | Check Go version, GOPATH, module requirements |
| `gol setup-dev docker` | Verify Docker daemon, user group, disk space |
| `gol setup-dev kube` | Check kubectl contexts and Golem cluster config |
| `gol setup-dev shell-completion` | Set up and source shell completion (bash/zsh/fish) |
| `gol setup-dev git-hooks` | Install conventional commit + pre-push hooks |
| `gol setup-dev editor` | Generate `.editorconfig`, VS Code settings + extensions |

## Relationship to `gol preflight`

- **`gol preflight`** — checks required tools against their supported version ranges (it never installs them)
- **`gol setup-dev`** — verifies tools work, sets up developer workflow

Run `gol preflight` first and fix anything it reports (for example with
`gol plugin install tools && gol tools install`), then
`gol setup-dev` to verify and configure the development experience.

## Installation

```bash
# From a local checkout — copies the whole plugin directory, including lib/
gol plugin install ./projects/golem-setup-dev

# From a git repo
gol plugin install myorg/golem-setup-dev
```

Prefer `gol plugin install` over copying files by hand. Golem reads plugins
from `<config-dir>/plugins`, resolved by `config.PluginDir()`. `--config <dir>`
overrides `GOLEM_CONFIG_DIR`; otherwise Linux uses `$XDG_CONFIG_HOME/golem`
(default `~/.config/golem`), while other platforms use `~/.golem`. Copying into
a different directory leaves the plugin undiscovered. A hand-copy must also
carry `lib/`, which holds the tool-version checking logic.

## Exit Codes

| Code | Meaning |
|------|---------|
| `0` | Every step succeeded |
| `1` | A step failed — e.g. `doctor` found a required tool missing, or a tool below its declared minimum version |
| `2` | Usage error — an unknown flag. This plugin takes no flags. |
| `3` | Unknown subcommand — no such step |

`1` and `3` are translated from go-task's `201` and `200`, which it substitutes
for the wrapper's own status. Before that translation, `doctor`'s `exit 1` on a
missing required tool reached the caller as `201`. `gol` relays whichever
code the plugin returns, so these are what a caller observes.
