+++
title = "Tools"
description = "Opt-in installer for the external tools Golem uses: a wizard, install, list and doctor, at the versions the toolchain manifest pins."
icon = "construction"
date = "2026-10-02T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 5
+++

## Overview

Golem core never installs the external tools it drives. It
**checks** the ones it cannot work without (`task`, `syft`, `grype`)
against a minimum supported version (see
[Mandatory tool preflight](/docs/ci-cd/mandatory-tool-preflight/)). Some
commands need others (`docker`, `helm`, `kubectl`, `gh`, `hauler`), which core
does not check: the command reports the one it cannot run. The `tools` plugin is
the opt-in way to install all of these, plus `jq` and `yq`, at the exact versions
the [toolchain manifest](/docs/ci-cd/aqua-manifest/) pins. The manifest calls the
first group `required` and the rest `optional`. `docker` is never installed.

The plugin:

- reads each required tool's state from core (`gol preflight --json`), so
  the plugin and core never disagree about what is installed or meets its
  minimum; it looks up the optional tools on `PATH` itself
- installs with **your own aqua** and **your aqua global config**: it adds only
  the tools that are missing or below the minimum, and never downgrades
  anything
- **never adds lines to shell files**: when your shell still needs aqua on
  `PATH` or the `AQUA_GLOBAL_CONFIG` / `AQUA_POLICY_CONFIG` exports, it prints
  the lines and names the file to add them to

## Installation

```bash
gol plugin install tools
```

Re-running it when the same version is already installed is a no-op. Upgrade
an installed copy with `gol plugin update tools`.

It is released by `duplicateguid/golem-plugins`, a private repo, so `gh` must be authenticated with
an account that can read it. From a checkout of that repository you can also install it from source:
`gol plugin install ./projects/golem-tools` (needs Go and `task`).

## Quick start

```bash
# Interactive: pick tools, confirm, watch the install
gol tools

# Non-interactive: every installable tool
gol tools install

# Specific tools, as core's hints and errors print it
gol tools install syft helm
```

## Commands

### `gol tools`

On a terminal (stdin and stdout are TTYs, and `CI` is not set) this runs the
**wizard**:

1. One multi-select of the installable tools (`docker` is check-only and not
   offered). Each option reads `name  installed → target  status`, for
   example `syft  1.45.0 → 1.46.0  below minimum`. Required tools that core
   reports as missing, below the minimum or unrecognized are **preselected**,
   and so is an optional tool you have no copy of.
2. A confirm step (defaults to *Install*).
3. The install, with a live progress view. aqua's own output goes to a log file
   under `${XDG_STATE_HOME:-~/.local/state}/golem/tools-logs/`, and its path is
   printed if the install fails.

Without a terminal, or in CI, `gol tools` prints the `list` output plus a
hint and exits 0. It never blocks waiting for input.

Set `NO_COLOR=1` for uncolored output. Set `ACCESSIBLE=1` for huh's accessible
mode, which asks plain line-by-line prompts and streams plain progress lines
instead of a TUI.

### `gol tools install`

```text
gol tools install [tool...] [--yes]
```

| Flag | Meaning |
| --- | --- |
| `tool...` | Binaries (`gh`) or aqua package names (`cli/cli`). Unknown names are an error that lists the known ones. With none, every installable tool. `docker` is skipped with a pointer to the Docker install docs. |
| `--yes`, `-y` | Do not ask for confirmation (on a terminal it asks by default; in CI it never asks). |

### `gol tools list [--json]`

Every tool in the manifest, with `TOOL`, `INSTALLED`, `TARGET` and `STATUS`.
For a required tool `INSTALLED` and `STATUS` come from core
(`gol preflight --json`) and describe the copy that wins `PATH`. Core gives no
verdict on an optional tool, so its `STATUS` is `on PATH (unmanaged)` or
`not installed`, as it is for every tool when core's report is unavailable.
`TARGET` is the plugin's pin, `-` for docker, which is never installed.

In the JSON document `tier` is `required` for a tool core checks and `optional`
for the others. `installable` is `false` for a tool the
plugin never installs (`docker`), and `true` for every tool
`gol tools install` can install.

`--json` prints a stable document. Fields may be added without bumping
`schemaVersion`; renaming, removing or retyping one bumps it.

```json
{
  "schemaVersion": 1,
  "pluginVersion": "0.3.0",
  "core": { "available": true, "cliVersion": "1.0.0", "error": "" },
  "tools": [
    {
      "binary": "syft", "package": "anchore/syft", "tier": "required",
      "target": "1.46.0", "installed": "1.45.0", "path": "/usr/local/bin/syft",
      "range": ">=1.46.0", "verdict": "out-of-range", "status": "below minimum",
      "private": false, "gated": false,
      "installable": true, "needsInstall": true
    }
  ]
}
```

### `gol tools doctor`

Runs `$GOLEM_BIN preflight --json` (falling back to `gol` on `PATH`),
inspects aqua, its global config and your shell, and reports each finding as a
`problem` or a `warning` with the command that fixes it. It never writes to
disk.

- **Required tools**: a tool that is missing or below core's minimum
  (`syft 1.45.0 at /usr/bin/syft is below core's minimum (>=1.46.0)`), with
  the `gol tools install …` command that fixes it, plus one command that
  fixes every required tool at once. A missing optional tool is not a finding:
  the command that needs it reports it.
- **Version skew** between the plugin and the running core:
  - a pin of this plugin below core's minimum (installing it would not satisfy
    core)
  - a tool core requires that this plugin version cannot install
  - a tool the plugin installs as required that core no longer checks

  The fix is `gol plugin update tools`, or aligning core with
  `gol update`.
- **aqua**: not found on `PATH` or in its standard root (warning; fixed by
  `gol tools install`), or older than the oldest version gol tools
  supports (problem; fixed by `aqua update-aqua`).
- **Global config**: it cannot be located or read (problem), it, the policy or
  `golem-registry.yaml` does not exist (warning), or it does not list a
  required tool that no copy on `PATH` satisfies.
- **Shell**: your shell does not yet find aqua's tools and global config. The
  fix names the startup file and prints the lines to add; Golem never adds
  them itself.

It exits 1 when it finds a problem and 0 otherwise (warnings included).

## Where files go

| Path | Contents |
| --- | --- |
| The **aqua global config**: the first `AQUA_GLOBAL_CONFIG` entry, else `${XDG_CONFIG_HOME:-~/.config}/aquaproj-aqua/aqua.yaml` | Your file. Golem adds missing tools, raises pins below its minimums, adds the `golem` registry, and adds the `standard` registry if it is missing or raises its `ref` to the manifest's when older (never lowering it). Comments, order and unknown keys are kept. |
| `golem-registry.yaml` beside the global config | The Golem registry (`golem`, for hauler). Owned by Golem and rewritten on every install. |
| The **aqua policy**: the first `AQUA_POLICY_CONFIG` entry, else `aqua-policy.yaml` beside the global config | Allows the `golem` registry. A new policy also allows the whole standard registry and every registry your global config already uses; an existing policy that restricts the standard registry gets an allow entry for each Golem tool only, never a blanket one. |
| aqua's root, `${AQUA_ROOT_DIR:-${XDG_DATA_HOME:-~/.local/share}/aquaproj-aqua}` | aqua itself (only when Golem installed it) and every package it installs. Its `bin/` must be on `PATH`. |
| `${XDG_STATE_HOME:-~/.local/state}/golem/` | `tools.lock`, held during an install so two concurrent installs are refused, and `tools-logs/` with aqua's output of wizard installs. |

Every file is written atomically, through symlinks, keeping its mode. The
first time an install changes an existing file it is backed up to `*.bak` (or
the next free `*.bak.N`).

### How an install works

1. **Prepare aqua.** Golem uses `aqua` on `PATH`, else `bin/aqua` in aqua's
   root. An existing aqua is never upgraded or replaced: one older than the
   supported minimum (`aqua-min-version.txt` in the manifest, v2.47.0, the
   first aqua that verifies every pinned package) stops the install before any
   file is written, and tells you to run `aqua update-aqua`. With no aqua at
   all, Golem downloads aqua-installer v3.1.2 (addressed by commit and refused
   unless its sha256 matches the pinned digest) and installs the aqua in the
   manifest's `aqua-version.txt` into aqua's root, within a 120-second timeout.
2. **Update the aqua global config.** For each selected tool, Golem asks core
   what is on `PATH` and what minimum it needs (core states none for an
   optional tool, so any copy on `PATH` satisfies it):
   - a tool missing from `PATH`, or whose copy that wins `PATH` is below the
     minimum, is added at the manifest pin;
   - an entry pinned below the minimum is raised to the manifest pin;
   - anything at or above the minimum is left exactly as it is, and nothing is
     ever lowered.

   The summary lists each tool as `added`, `bumped` or `untouched`, with the
   reason, plus every registry and policy entry added and every file written.
   If core's report is unavailable, tools already on `PATH` are left alone and
   no pin is raised, because their versions are unknown.
3. **Install packages.** `aqua -c <global config> install` runs with
   `AQUA_ROOT_DIR`, `AQUA_GLOBAL_CONFIG` and `AQUA_POLICY_CONFIG` set for that
   process only. When neither `AQUA_GITHUB_TOKEN` nor `GITHUB_TOKEN` is set,
   `AQUA_GITHUB_TOKEN` comes from `gh auth token`, which avoids GitHub's
   anonymous rate limit.
4. **Shell setup (print only).** If the current shell lacks aqua's `bin/` on
   `PATH`, `AQUA_GLOBAL_CONFIG` naming the global config, or
   `AQUA_POLICY_CONFIG` naming the policy, the summary prints exactly the lines
   to add (POSIX or fish syntax, from `$SHELL`) and the file to add them to:
   `~/.bashrc`, `~/.zshrc` or `~/.config/fish/config.fish`. This is a one-time
   manual step; Golem never adds these lines itself.

   ```text
   One-time setup: golem does not edit shell files. Add these lines to /home/me/.bashrc,
   then open a new shell (or run them in this one):
     export PATH=/home/me/.local/share/aquaproj-aqua/bin:"$PATH"
     export AQUA_GLOBAL_CONFIG=/home/me/.config/aquaproj-aqua/aqua.yaml
     export AQUA_POLICY_CONFIG=/home/me/.config/aquaproj-aqua/aqua-policy.yaml
   ```

### Limitations

- aqua's settings file (`~/.config/aquaproj-aqua/config.yaml`, aqua v2.64.0+)
  is not used to find the global config or policy: only `AQUA_GLOBAL_CONFIG`
  and `AQUA_POLICY_CONFIG` are, which every supported aqua reads and which
  take precedence over it. If that file names other files, the summary says so
  and shows the export that makes Golem use them.
- Files pulled in by `import_dir` or `import` in the global config are not
  searched. A tool declared only there is judged by what is on `PATH`: if it
  is installed it meets its minimum and is left alone; if not, Golem adds its
  own entry to the global config.

## CI

The wizard never runs in CI. `gol tools` prints the list and exits 0.
`gol tools install` still works when invoked explicitly and never prompts
there; like everywhere else, it prints shell lines instead of adding them to
shell files. CI images should not install at
runtime: bake the toolset into the image instead. The
[golem-runner image](/docs/ci-cd/ci-runner-image/) bakes it from the same
manifest this plugin embeds.

## Uninstall and cleanup

```bash
gol plugin remove tools
```

The tools stay installed in your aqua global config, which is yours to edit.
To undo the last install, restore the `*.bak` copies of the global config and
policy, and delete `golem-registry.yaml` once no entry names the `golem`
registry.

## Platforms

The prebuilt plugin is published for linux/amd64. Elsewhere, install the plugin from source or install the tools
by hand. `gol preflight` prints a manual download command for each required
tool that is missing or below its minimum.
