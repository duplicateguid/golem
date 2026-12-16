# golem-tools

The opt-in `tools` plugin. It installs the external tools Golem works
with at the exact versions the toolchain manifest in
[`manifest/`](manifest/README.md) pins: the ones core's preflight requires
(task, syft, grype, mintaka) and the optional ones (helm, kubectl, gh, hauler,
jq, yq). It only checks docker and never installs it. Core itself never
installs anything.

User documentation: [docs/content/docs/plugins/tools.md](../../docs/content/docs/plugins/tools.md).

## Usage

```bash
gol plugin install tools
gol tools                      # wizard on a terminal; list + hint otherwise
gol tools install              # every installable tool, or name some: gh mintaka
gol tools list [--json]
gol tools doctor
```

## Layout

| Path | What it is |
| --- | --- |
| `main.go` | Entry point; calls `cmd.Execute`. |
| `cmd/` | The cobra/fang command tree. The plugin's version comes from its own embedded `version.yaml` (`ParseVersionYAML`), not from the repository version `gol build go` stamps. Every process, network and terminal interaction is a field of `app`, so tests run the real commands against fakes. |
| `manifest/` | The toolchain manifest data (shared with golem-runner and CI scripts) and the Go package that embeds and parses it. |
| `internal/status` | Reads core's `gol preflight --json` (schemaVersion 1) and joins it with the toolchain manifest. The plugin never probes a tool itself. |
| `internal/install` | Install plans, the user's aqua (found on PATH or in aqua's standard root, checked against the minimum; bootstrapped with the pinned aqua-installer v3.1.2 when absent), the gh-derived `AQUA_GITHUB_TOKEN`, the install engine, and the print-only shell setup. |
| `internal/globalcfg` | Merges the manifest into the user's aqua global config, policy and the Golem registry file, preserving comments and never downgrading. |
| `internal/profile` | The supported shells, the rc file of each and the syntax of the lines to add to it. It never writes a shell file. |
| `internal/doctor` | `gol tools doctor`'s findings: the tools core checks, plugin/core version skew, PATH. |
| `internal/wizard` | `BuildChoices`/`SelectionToPlan`, the huh form and the bubbletea progress model. |
| `internal/semver` | A port of core's range comparison, for the skew check. |
| `internal/ui`, `internal/sys` | Styling (NO_COLOR-aware) and the process/environment seams. |

## How an install works

The plugin has no root of its own. It finds the user's aqua (or installs it
into aqua's standard root), merges the selected tools into the user's aqua
global config with `internal/globalcfg` (adding only what is missing or below
core's minimum on `PATH`), and runs `aqua -c <global config> install` with
`AQUA_ROOT_DIR`, `AQUA_GLOBAL_CONFIG` and `AQUA_POLICY_CONFIG` set for that
process. Shell setup is printed, never written. See
[the plugin docs](../../docs/content/docs/plugins/tools.md#how-an-install-works).

## Build and test

```bash
task build-golem-tools          # from the repo root: gol build plugin tools
```

`gol build plugin tools` produces
`artifacts/projects/golem-tools/golem-plugin-tools-<os>-<arch>.tar.gz`
containing `bin/golem-tools`. Tests are table-driven and hermetic. aqua, gh,
the aqua installer and Golem are fakes behind `sys.Runner`, and every
`HOME`, XDG directory and aqua root lives in `t.TempDir()`.
