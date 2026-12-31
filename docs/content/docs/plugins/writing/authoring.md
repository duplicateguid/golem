+++
title = "Authoring Plugins"
description = "Create Golem plugins with the plugin.yaml manifest schema."
icon = "build"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 1
+++

## plugin.yaml Schema

Every plugin requires a `plugin.yaml` manifest in its root directory. The manifest name must match the directory name.

```yaml
apiVersion: golem.udit.ca/v2
name: my-plugin            # Must match directory name
version: 1.0.0
shortDescription: "Brief one-liner"
longDescription: |
  Detailed description shown in help text.
command: ./bin/my-plugin    # Path to executable (relative to plugin dir)
enabled: true               # Optional (default: true)
author: your-name
homepage: https://example.com
golemVersion: ">=1.2.0 <2.0.0"  # Golem versions this plugin supports (or golemMajor: 1)
describe: true              # Optional: answers __golem-describe
parent: validate            # Optional: register under an existing command
examples:                   # Required: usage examples shown in help
  - "gol validate my-plugin"
  - "gol validate my-plugin --verbose"

# Optional: declare subcommands for shell completion
subcommands:
  - name: check
    description: Run all checks
    default: true           # Run when parent invoked with no args
  - name: fix
    description: Fix issues

# Optional: platform-specific command overrides
platforms:
  - os: linux
    arch: amd64
    command: ./bin/my-plugin-linux-amd64

# Optional: lifecycle hooks
hooks:
  install: make build
  update: make build
```

Where a plugin was installed from is recorded in the [plugin store](../../store/#the-state-file), not
in `plugin.yaml`.

### Required Fields

| Field | Description |
|-------|-------------|
| `apiVersion` | Must be `golem.udit.ca/v2` |
| `name` | Plugin name, must match the directory name |
| `version` | Semantic version |
| `shortDescription` | One-line summary shown in `gol plugin list` and help |
| `command` | Path to the executable, relative to the plugin directory |
| `examples` | Array of usage example strings (at least one required) |
| `golemVersion` or `golemMajor` | At least one. `golemVersion` is the [range](../self-description/#version-ranges) of Golem versions the plugin supports; `golemMajor` (a positive integer, e.g. `1`) means every version of that major. When both are given `golemVersion` wins. See [`golemVersion` and `golemMajor`](../self-description/#golemversion-and-golemmajor). |

### Optional Fields

| Field | Default | Description |
|-------|---------|-------------|
| `longDescription` | | Multi-line description shown in `--help` output |
| `enabled` | `true` | Set to `false` to disable without removing |
| `author` | | Plugin author name |
| `homepage` | | URL to project homepage |
| `parent` | | Built-in command to register under (see below) |
| `subcommands` | | Declared subcommands for shell completion |
| `platforms` | | Platform-specific command overrides |
| `hooks` | | Lifecycle hooks (`install`, `update`) |
| `describe` | `false` | The plugin answers `__golem-describe` with its commands and flags (see [Self-description](../self-description/)) |
| `prebuilt` | `false` | Set by `gol build plugin` in the release tarball when it holds the compiled command; hooks are then skipped. Do not set it in your project's `plugin.yaml` (see below) |

## Parent Command

The `parent` field allows a plugin to register as a subcommand of an existing built-in Golem command instead of appearing at the top level.

```yaml
parent: validate
```

With this setting, the plugin registers as `gol validate my-plugin` instead of `gol my-plugin`.

**Rules:**

- The parent must be a built-in Golem command — plugins cannot register under other plugins
- If a plugin's name conflicts with an existing subcommand of the parent, the plugin is skipped with a warning
- Core Golem commands can never be overridden by plugins

**Example:** A plugin `repo-lint` that declares `parent: validate` registers as `gol validate repo-lint`, grouping it with other validation commands like `gol validate charts` and `gol validate security`.

## Examples Field

The `examples` field is required for all plugins. It provides usage examples shown in `--help` output, `gol plugin info`, and the Plugin Manager TUI.

```yaml
examples:
  - "gol my-plugin"
  - "gol my-plugin --verbose"
  - "gol my-plugin check --all"
```

Each entry should be a complete command invocation that a user can copy and run.

## Subcommands

Declare subcommands to get native shell completion. Without this, the plugin receives all arguments as a raw passthrough.

```yaml
subcommands:
  - name: check
    description: Run all checks
    default: true
  - name: fix
    description: Fix issues
  - name: report
    description: Generate report
```

When `default: true` is set on a subcommand, invoking the plugin without arguments runs that subcommand. Only one subcommand can be the default.

`default: true` means *no arguments*, and nothing more. An argument that names
no declared subcommand is rejected with an unknown-command error, exactly as it
is for a built-in command — it is **not** appended to the default subcommand.
Flags, on the other hand, are still forwarded to the default subcommand, so
`gol my-plugin --format json` reaches it as `report --format json`.

## Lifecycle Hooks

Hooks run shell commands during plugin installation or update. They execute in the plugin directory.

```yaml
hooks:
  install: task build      # Runs after install (e.g., compile from source)
  update: task build       # Runs after update
```

Common uses:

- Compiling Go binaries with `task build` or `gol build go`
- Running post-install setup scripts
- Downloading additional dependencies

If a hook fails, the install/update operation is rolled back.

A hook runs code on the user's machine, so a hook of a plugin from a repo that is not built in runs
only with the user's [consent](../../hooks/); without a terminal the install exits 3 instead. Hooks of
plugins installed from a local path or a built-in repo run without asking. A
[prebuilt](../distribution/#prebuilt-tarballs) package skips its hooks and needs no consent, so
publish prebuilt packages where you can.

### Hooks run in the installed copy

The plugin directory is **copied** to the install location before the hook runs, and the hook runs in that copy — not in your source tree or monorepo root. A hook must therefore not assume the surrounding repository exists: no `projects/<name>` layout, no root-level `artifacts/`. Resolve every path from the Taskfile's own directory with `{{.TASKFILE_DIR}}`, and write the command to the path your manifest's `command` names (`bin/golem-<name>`, relative to the plugin directory).

This Taskfile works both from the monorepo root (`task -t projects/golem-report/Taskfile.yml build`, as the CI of `duplicateguid/golem-plugins` does) and as the install hook in the copied directory:

```yaml
version: "3"

vars:
  NAME: report
  BINARY: golem-report
  BUILD_DIR: '{{.TASKFILE_DIR}}/.build'

tasks:
  build:
    desc: "Build the plugin binary via gol build go"
    cmds:
      - rm -rf "{{.BUILD_DIR}}"
      - '"${GOLEM_BIN:-gol}" build go --project-dir "{{.TASKFILE_DIR}}" --binary-name {{.BINARY}} --artifact-dir "{{.BUILD_DIR}}" --coverage-path-prefix projects/{{.BINARY}} ${GOLEM_BUILD_GO_ARGS:-} ${SKIP_VALIDATION_ARG:-} ${VERBOSE_ARG:-}'
      # The builder leaves its artifact dir world-writable on container builds,
      # so the binary is installed into a separate, owner-writable bin. Coverage
      # is staged in test-results, where "gol build plugin" collects it.
      - |
        set -eu
        mkdir -p "{{.TASKFILE_DIR}}/bin"
        chmod 0755 "{{.TASKFILE_DIR}}/bin"
        for f in "{{.BUILD_DIR}}"/{{.BINARY}}*; do
          [ -f "$f" ] || continue
          dest="{{.TASKFILE_DIR}}/bin/${f##*/}"
          cp "$f" "$dest.new"
          chmod 0755 "$dest.new"
          mv -f "$dest.new" "$dest"
        done
        rm -rf "{{.TASKFILE_DIR}}/test-results"
        if [ -d "{{.BUILD_DIR}}/test-results" ]; then
          cp -R "{{.BUILD_DIR}}/test-results" "{{.TASKFILE_DIR}}/test-results"
        fi
        rm -rf "{{.BUILD_DIR}}"
```

Build into a scratch directory, not `bin/`: `gol build go` makes its artifact directory world-writable on container builds, and an installed plugin's `bin/` must not be replaceable by other users. `--coverage-path-prefix` keeps coverage paths repository-relative, and the staged `test-results/` is what `gol build plugin` publishes (it is never packaged).

`GOLEM_BIN` is set by the host so the hook builds with the same `gol` that is installing the plugin.

`GOLEM_BUILD_GO_ARGS` is empty unless the caller sets it to extra `gol build go` flags, split on spaces. [Golem's own CI](../../../contributing/golem-own-ci/#build-images-that-cannot-be-pulled) uses it to name the build image.

Hooks are skipped for a **prebuilt** package: a tarball from `gol build plugin` whose `plugin.yaml` carries `prebuilt: true` because it already holds the compiled command. The marker is written into the tarball only, so installs from your source tree still build. See [Prebuilt tarballs](../distribution/#prebuilt-tarballs).

## Environment Variables

Golem injects these environment variables when running a plugin:

| Variable | Description |
|----------|-------------|
| `GOLEM_VERSION` | Golem CLI version |
| `GOLEM_BIN` | Absolute path to the Golem binary that launched the plugin |
| `GOLEM_CONFIG_DIR` | Path to Golem config directory |
| `GOLEM_ACTIVE_CLUSTER` | Currently selected cluster |
| `GOLEM_VERBOSE` | `true` if `--verbose` flag is set |
| `GOLEM_PLUGIN_NAME` | Name of the running plugin |
| `GOLEM_PLUGIN_DIR` | Absolute path to the directory of the version that runs, `<config-dir>/plugin-store/<name>/<version>`; for an `install` or `update` hook, the staging directory the new version is prepared in (see [What a plugin sees](../../store/#what-a-plugin-sees)) |

The same variables are exported to `install` and `update` hooks.

### Calling back into Golem

**A plugin that shells back into the CLI must use `GOLEM_BIN`, not a bare
`gol`.**

A bare `gol` is resolved through `PATH`, which is not necessarily — and on a
developer machine routinely is not — the binary that launched the plugin. The
consequence is silent: the plugin reads and mutates state, or compiles code,
through a *different version* of the CLI than the user invoked, with nothing in
the output saying so.

```sh
# shell
"${GOLEM_BIN:-gol}" plugin list --json
```

```yaml
# Taskfile
cmds:
  - ${GOLEM_BIN:-gol} build go golem-my-plugin
```

```go
// Go
bin := os.Getenv("GOLEM_BIN")
if bin == "" {
    bin = "gol"
}
cmd := exec.Command(bin, "plugin", "list", "--json")
```

Keep the `gol` fallback: it covers a plugin binary run directly rather than
through the host. `GOLEM_BIN` is omitted rather than set empty when the host
cannot locate its own executable, so an empty value means "no answer" and the
fallback is the right response to it.

### Reading machine-readable output

Golem writes machine-readable output to **stdout** and diagnostics —
warnings, the workspace-drift notice, the version banner — to **stderr**. A
plugin parsing `--json` output must capture stdout *alone*.

In Go that means `cmd.Output()`, never `cmd.CombinedOutput()`. `CombinedOutput`
merges an ANSI-coloured diagnostic line onto the front of the document and every
parse then fails on `invalid character '\x1b'`. `Output()` also records stderr
on the returned `*exec.ExitError`, so the diagnostic is still available to
report when the command fails.

## Flags: your plugin must reject what it does not understand

**Golem does not validate a plugin's flags, and cannot. Rejecting an unknown
flag is the plugin's responsibility.**

A manifest declares a plugin's `subcommands`, so the host knows the full
subcommand surface and rejects an unknown subcommand on the plugin's behalf. A
manifest declares **nothing about flags**. The host therefore has no way to tell
`--format json`, which your plugin may well accept, from `--fromat json`, which
it does not — so every plugin subcommand runs with flag parsing disabled and
every flag is forwarded verbatim.

This is a delegation, not an oversight. What it requires of you:

- **An unknown flag must be an error with a non-zero exit.** Silently
  discarding it and reporting success is the worst of the available options: the
  user gets a successful-looking run in which their flag did nothing.
- A plugin written in Go gets this from the standard `flag` package or from
  Cobra, both of which reject unknown flags by default.
- A shell or Taskfile-backed plugin gets nothing for free. `task` **ignores**
  arguments it was not asked for, so a wrapper that forwards `"$@"` to it will
  exit 0 on any typo. The wrapper must reject them itself.

The one flag you must **not** consume is `--help`: the host intercepts it for
plugin roots and subcommands and renders the manifest's help, so it never
reaches your binary. Help must never execute anything.

Making the host enforce this instead would require a flag declaration in the
manifest schema, which is not implemented. Until then the
obligation is yours, and a new plugin inherits it silently — documentation is
not a guard.

### Exit codes

Golem propagates a plugin's exit code to its own caller, so the codes a plugin
chooses are the codes a user and a CI pipeline observe. Distinguish the ways
your plugin can fail rather than returning 1 for all of them — a caller that
cannot tell "the thing you asked about is broken" from "you typed the command
wrong" can act on neither.

A new plugin should follow this table unless it has a reason not to:

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | The plugin ran and the thing it checks or does failed |
| `2` | Usage error — a flag the plugin does not understand |
| `3` | Unknown subcommand |

Taskfile-backed plugins need care here: **go-task collapses every failing
command to 201** and reserves 200 for "task not found", discarding the status
your own script exited with. So a `exit 1` inside a task is observed by the
caller as 201, and a mistyped subcommand as 200. Translate both back before
returning.

## Platform-Specific Commands

Override the executable path based on OS and architecture:

```yaml
platforms:
  - os: linux
    arch: amd64
    command: ./bin/my-plugin-linux-amd64
  - os: darwin
    arch: arm64
    command: ./bin/my-plugin-darwin-arm64
```

When a platform match is found, it overrides the top-level `command` field.

## Plugin Versioning with version.yaml

Each plugin maintains its own version independently via a `version.yaml` file in its project directory:

```
projects/golem-my-plugin/
├── version.yaml     # Plugin version (source of truth)
├── plugin.yaml      # Manifest (version stamped at build time)
├── bin/
│   └── golem-my-plugin
└── Taskfile.yml
```

### version.yaml Format

```yaml
major: 1
minor: 2
patch: 0
```

The version is separate from the main Golem CLI version. Each plugin is versioned and released independently.

### How Versioning Works

1. You set the version in `version.yaml` (e.g., `major: 1, minor: 0, patch: 0`)
2. When you run `gol build plugin <name>`, the build reads `version.yaml` and stamps the computed `major.minor.patch` string into the `version` field of `plugin.yaml`
3. You release the package under a tag your repo's tag pattern names; see [Publishing a Plugin Repo](../publishing/)

## Building Plugins

Use `gol build plugin` to build a plugin for distribution:

```bash
gol build plugin my-plugin
```

This command:

1. Reads `version.yaml` to determine the version
2. Runs the plugin's Taskfile `build` task
3. Stamps the version into `plugin.yaml`
4. Packages the plugin as a platform-specific tarball in `artifacts/projects/golem-my-plugin/`
5. Updates the repo descriptor `golem-plugins.yaml` and writes a release descriptor beside the tarball (skip with `--no-descriptor`)

See [Distribution](../distribution/) for details on the build pipeline and artifact structure.

## Taskfile-Based Plugins

For plugins that wrap Task workflows, use a 3-line shell wrapper as the command:

```bash
#!/bin/sh
SCRIPT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
exec task -t "$SCRIPT_DIR/Taskfile.yml" --dir "$(pwd)" "$@"
```

The `--dir "$(pwd)"` flag ensures tasks run from the caller's working directory, not the plugin directory.

### Plugin Directory Layout (Taskfile)

```
my-plugin/
├── version.yaml
├── plugin.yaml
├── bin/
│   └── golem-my-plugin    # Shell wrapper above
└── Taskfile.yml             # Task definitions
```

## See Also

- [Plugin Overview](../../) — How plugins work and quick start guide
- [Distribution](../distribution/) — Package and distribute plugins
- [CLI Reference](../../../cli-reference/plugin/) — Full command reference for `gol plugin`
