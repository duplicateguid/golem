+++
title = "Distribution"
description = "Build, package, and distribute Golem plugins as tarballs or from source repositories."
icon = "package_2"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-03-21T00:00:00+00:00"
draft = false
toc = true
weight = 2
+++

## Overview

Golem plugins can be distributed and installed in four ways:

| Method | Best For | Command |
|--------|----------|---------|
| **First-party** | Plugins published on the Golem release itself | `gol plugin install <name>` |
| **Release** | Pre-built binaries for end users | `gol plugin install org/repo` |
| **From-source** | Monorepo plugins with build hooks | `gol plugin install <name> --from-source org/repo` |
| **Local** | Development and testing | `gol plugin install ./path/to/plugin` |

## Building Plugins

The standard way to build a plugin is `gol build plugin`:

```bash
gol build plugin <name>
```

For example:

```bash
gol build plugin setup-dev
```

### How It Works

The `gol build plugin` command performs the following steps:

1. **Reads `version.yaml`** from the plugin's project directory (`projects/golem-<name>/version.yaml`) to determine the plugin version
2. **Runs the plugin's Taskfile `build` task** — executes `task build` using the plugin's `Taskfile.yml`
3. **Stamps the version** into `plugin.yaml` — writes the computed `major.minor.patch` version into the plugin manifest
4. **Creates a platform-specific tarball** — packages the plugin as `golem-plugin-<name>-<os>-<arch>.tar.gz`
5. **Marks the tarball prebuilt** — when the build left the plugin's `command` in the project, executable and in a path the tarball keeps (such as `bin/`), the tarball's `plugin.yaml` gets `prebuilt: true` (see [Prebuilt tarballs](#prebuilt-tarballs))
6. **Copies test results** to the artifact directory

### Go Plugins vs. Taskfile Plugins

The Taskfile `build` task varies depending on the plugin type:

**Go plugins** (compiled binaries) invoke `gol build go` to compile the binary:

```yaml
# Taskfile.yml for a Go plugin (e.g., update-branches)
version: "3"

vars:
  NAME: update-branches
  BINARY: golem-update-branches
  BUILD_DIR: '{{.TASKFILE_DIR}}/.build'

tasks:
  build:
    desc: "Build the plugin binary via gol build go"
    cmds:
      - rm -rf "{{.BUILD_DIR}}"
      - '"${GOLEM_BIN:-gol}" build go --project-dir "{{.TASKFILE_DIR}}" --binary-name {{.BINARY}} --artifact-dir "{{.BUILD_DIR}}" --coverage-path-prefix projects/{{.BINARY}} ${SKIP_VALIDATION_ARG:-} ${VERBOSE_ARG:-}'
      # then install the binary into a 0755 bin/ and stage test-results/
```

The full task, and why it builds into a scratch directory, is in [Hooks run in the installed copy](../authoring/#hooks-run-in-the-installed-copy).

**Taskfile plugins** (no compilation needed) have a no-op build task:

```yaml
# Taskfile.yml for a Taskfile plugin (e.g., setup-dev)
tasks:
  build:
    desc: "No-op build (taskfile plugin — no compilation needed)"
    cmds:
      - echo "Taskfile plugin — nothing to compile"
```

### Artifact Output

Build artifacts are placed in `artifacts/projects/golem-<name>/`:

```
artifacts/projects/golem-setup-dev/
├── golem-plugin-setup-dev-linux-amd64.tar.gz   # Distributable tarball
└── test-results/                                 # Test output (if applicable)
```

The tarball excludes source files (`*.go`, `go.mod`, `go.sum`), `version.yaml`, other `.tar.gz` files, `test-results/`, `.git/`, and `artifacts/`.

## Release Distribution

Plugins are distributed as platform-specific tarballs following the naming convention:

```
golem-plugin-<name>-<os>-<arch>.tar.gz
```

For example: `golem-plugin-setup-dev-linux-amd64.tar.gz`

### Tarball Contents

The tarball contains the plugin files at the root level (no nested directory):

```
plugin.yaml          # Required: plugin manifest (version stamped at build time)
bin/golem-<name>    # Required: executable or shell wrapper
README.md            # Optional: documentation
Taskfile.yml         # Optional: for taskfile-based plugins
```

### Prebuilt tarballs

A tarball built by `gol build plugin` normally already holds the compiled command, because the plugin's `task build` copies it into `bin/` before packaging. Such a tarball's `plugin.yaml` carries `prebuilt: true`, and installing or updating it **skips** `hooks.install` and `hooks.update`: those hooks exist to build the command, and running them would demand Go and task on a machine that only wants to run the plugin.

- The marker is written into the tarball only. The project's own `plugin.yaml` never gets it, so `gol plugin install ./projects/golem-<name>` and `--from-source` installs still run the build hook.
- A tarball marked prebuilt whose command is missing or not executable is a broken package, with or without hooks. The install or update fails, and nothing is built. Release and local updates check before replacing the installed plugin; a git update, which pulls in place, reports it after the pull.
- A command that is, or sits behind, a symlink is not packaged (the tarball skips symlinks), so such a tarball is not marked prebuilt, and a prebuilt plugin whose command is a symlink is refused.
- A tarball without the marker behaves exactly as before: its hooks run.

### Asset selection

A release can hold several plugins (the Golem release does), so the asset is chosen by name when the plugin's name is known: `golem-plugin-<name>-<os>-<arch>.tar.gz`.

- **First-party installs and updates** take only that asset. If the release has the plugin for other platforms only, the error names them.
- **Updates of other release plugins** take that asset, or the newest release's only plugin asset for this platform when it is named otherwise. When that release has several and none is named for the plugin, the update refuses to guess.
- **`org/repo` installs**, where the name is only known once the tarball is unpacked, take the first `golem-plugin-*-<os>-<arch>.tar.gz` asset, as before.

### Publishing Releases

First-party plugins are published on the Golem release itself (see [First-party Distribution](#first-party-distribution)). Other plugins are built and tested in CI but are not published automatically; install them from source:

```bash
# Install from source
gol plugin install my-plugin --from-source myorg/repo
```

## First-party Distribution

A few plugins are **first-party**: Golem knows them by name, and every Golem release carries their prebuilt tarballs. Today those are `cluster`, `plugin-manager`, `report`, `repo-health`, `setup-dev`, `tools` and `update-branches`.

```bash
gol plugin install tools
```

- A bare first-party name resolves to the `duplicateguid/golem` release whose tag is the running `gol version` (for example `1.1.0`), so the plugin matches the CLI that installs it.
- A CLI that is not a release build (`dev`, or a prerelease) installs from the **latest** release and prints a hint for `--from-source`.
- The tarballs are published for **linux/amd64** only, like the `gol` binary. On any other platform the install fails, names the platforms that are published, and gives the `--from-source` command (which needs Go and task).
- They are prebuilt, so no build hook runs, and they go through the same integrity checks as any release asset: the published SHA-256, `--checksum`, and the tag-and-platform record that `gol plugin update` checks.
- `gol plugin update tools` follows the core release of the running CLI. After `gol update` to a new version, it installs that version's plugin, even when the plugin's own version did not change.
- A directory named like the plugin in the current directory is only installed as a local plugin when it holds a `plugin.yaml`; use `./tools` to install a local directory explicitly.

The release workflow (`.github/workflows/publish_release.yml`) downloads each first-party tarball, attests it with the same build-provenance step as the `gol` binaries, and attaches it to the release. Adding a first-party plugin means adding its name to the list in `internal/plugin/firstparty.go`, a `build_plugin.yaml` job for it in `ci.yaml`, and its tarball to `publish_release.yml`; the release guards in `tests/integration/release_guards_test.go` fail until all three agree.

One plugin golem knows by name is released from its own repository instead: `semver`, from `duplicateguid/golem-plugins` (tags `projects/golem-semver/v<version>`). A bare `gol plugin install semver` takes that repository's latest release, whatever the version of `gol`, and accepts only `golem-plugin-semver-<os>-<arch>.tar.gz`. That repository has no release yet, so until it has one, install the plugin from a checkout or with `--from-source duplicateguid/golem-plugins`.

## From-Source Distribution

For monorepo setups where plugins live alongside the main project, use `--from-source`. This clones the repository and copies the plugin from its `projects/` subdirectory.

### Repository Structure

```
<repo-root>/
  projects/
    golem-<plugin-name>/
      plugin.yaml       # Required
      bin/               # Required: contains executable
      Taskfile.yml       # Optional: for build hooks and taskfile-based plugins
```

### Installing From Source

```bash
# Install from default branch
gol plugin install my-plugin --from-source myorg/repo

# Install from a specific branch (useful for testing)
gol plugin install my-plugin --from-source myorg/repo --branch feature/new-plugin
```

The install process:

1. Clones the repository (shallow clone for speed)
2. Locates `projects/golem-<name>/`
3. Validates the `plugin.yaml` manifest
4. Copies the plugin directory to the plugin install location
5. Runs the `install` hook if defined (e.g., `task build`)

The hook runs in the copied plugin directory, not in the cloned repository, so a Go plugin's `build` task must use paths relative to its own Taskfile. See [Hooks run in the installed copy](../authoring/#hooks-run-in-the-installed-copy).

The install command will fail with a clear error if:
- The `projects/golem-<name>/` directory does not exist
- The directory does not contain a valid `plugin.yaml`

## Local Distribution

For development and testing, install directly from a local directory:

```bash
# Relative path
gol plugin install ./my-plugin

# Absolute path
gol plugin install /opt/plugins/golem-scan
```

The directory is copied to the plugin install location. The `install` hook then runs in that copy, so a Go plugin installs from its own directory alone (`gol plugin install ./projects/golem-report`) without the rest of the monorepo. Local plugins can also be updated if the source path still exists — the installer compares versions and overwrites if the source is newer.

## Supported Source Formats

| Format | Example |
|--------|---------|
| First-party name | `tools` |
| GitHub shorthand | `org/repo` |
| With version tag | `org/repo@v1.2.0` |
| HTTPS URL | `https://github.com/org/repo.git` |
| SSH URL | `git@github.com:org/repo.git` |

## See Also

- [Plugin Overview](../) — How plugins work and quick start guide
- [Authoring Plugins](../authoring/) — Create plugins with the plugin.yaml schema
- [CLI Reference](../../cli-reference/plugin/) — Full command reference for `gol plugin`
