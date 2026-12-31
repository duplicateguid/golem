+++
title = "Distribution"
description = "Build, package, and distribute Golem plugins as tarballs or from source repositories."
icon = "package_2"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 3
+++

## Overview

Golem plugins can be distributed and installed in these ways:

| Method | Best For | Command |
|--------|----------|---------|
| **By name** | Plugins of a repo in the [plugin index](../../repos/) | `gol plugin install <name>` |
| **Release** | Pre-built binaries of any repo | `gol plugin install org/repo` |
| **From-source** | Monorepo plugins with build hooks | `gol plugin install <name> --from-source org/repo` |
| **Local** | Development and testing | `gol plugin install ./path/to/plugin` |

## Building Plugins

The standard way to build a plugin is `gol build plugin`:

```bash
gol build plugin <name>
```

For example:

```bash
gol build plugin report
```

### How It Works

The `gol build plugin` command performs the following steps:

1. **Reads `version.yaml`** from the plugin's project directory (`projects/golem-<name>/version.yaml`) to determine the plugin version
2. **Runs the plugin's Taskfile `build` task** — executes `task build` using the plugin's `Taskfile.yml`
3. **Stamps the version** into `plugin.yaml` — writes the computed `major.minor.patch` version into the plugin manifest
4. **Creates a platform-specific tarball** — packages the plugin as `golem-plugin-<name>-<os>-<arch>.tar.gz`
5. **Marks the tarball prebuilt** — when the build left the plugin's `command` in the project, executable and in a path the tarball keeps (such as `bin/`), the tarball's `plugin.yaml` gets `prebuilt: true` (see [Prebuilt tarballs](#prebuilt-tarballs))
6. **Writes the repo descriptor** — adds or updates the plugin's entry in the root `golem-plugins.yaml` and writes a release descriptor beside the tarball, unless `--no-descriptor` is given (see [The repo descriptor](../publishing/#the-repo-descriptor))
7. **Copies test results** to the artifact directory

### Go Plugins vs. Taskfile Plugins

The Taskfile `build` task varies depending on the plugin type:

**Go plugins** (compiled binaries) invoke `gol build go` to compile the binary:

```yaml
# Taskfile.yml for a Go plugin (e.g., report)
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
      # then install the binary into a 0755 bin/ and stage test-results/
```

The full task, and why it builds into a scratch directory, is in [Hooks run in the installed copy](../authoring/#hooks-run-in-the-installed-copy).

**Taskfile plugins** (no compilation needed) have a no-op build task:

```yaml
# Taskfile.yml for a Taskfile plugin (e.g., a made-up setup-env)
tasks:
  build:
    desc: "No-op build (taskfile plugin — no compilation needed)"
    cmds:
      - echo "Taskfile plugin — nothing to compile"
```

### Artifact Output

Build artifacts are placed in `artifacts/projects/golem-<name>/`:

```
artifacts/projects/golem-report/
├── golem-plugin-report-linux-amd64.tar.gz      # Distributable tarball
├── golem-plugins.yaml                            # Release descriptor
└── test-results/                                 # Test output (if applicable)
```

The tarball excludes source files (`*.go`, `go.mod`, `go.sum`), `version.yaml`, other `.tar.gz` files, `test-results/`, `.git/`, and `artifacts/`.

## Release Distribution

Plugins are distributed as platform-specific tarballs following the naming convention:

```
golem-plugin-<name>-<os>-<arch>.tar.gz
```

For example: `golem-plugin-report-linux-amd64.tar.gz`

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

- **Installs and updates by name** take only that asset. If the release has the plugin for other platforms only, the error names them.
- **Updates of other release plugins** take that asset, or the newest release's only plugin asset for this platform when it is named otherwise. When that release has several and none is named for the plugin, the update refuses to guess.
- **`org/repo` installs**, where the name is only known once the tarball is unpacked, take the first `golem-plugin-*-<os>-<arch>.tar.gz` asset, as before.

### Publishing Releases

To let others install your plugins by name, publish them from a repo with a `golem-plugins.yaml`
descriptor and per-plugin release tags: see [Publishing a Plugin Repo](../publishing/). How
`gol plugin install <name>` chooses the repo and release is described in
[Plugin Index and Repos](../../repos/).

### Plugins released with Golem

`plugin-manager` is on the `core` track of `duplicateguid/golem`: every Golem release carries its
prebuilt tarball, for **linux/amd64** only, like the `gol` binary, and
`gol plugin install plugin-manager` takes the one from the release matching the running CLI. It goes
through the same integrity checks as any release asset. `cluster`, `report`, `tools` and `semver`
are released by `duplicateguid/golem-plugins`.

The release workflow (`.github/workflows/publish_release.yml`) downloads each core-track tarball,
attests it with the same build-provenance step as the `gol` binaries, and attaches it to the release.
The list of plugins is the plugin manager's index,
`projects/golem-plugin-manager/golem-plugin-index.yaml`: the release guards in
`projects/golem/tests/integration/` fail until every core-track plugin it lists has a
`build_plugin.yaml` job in `ci.yaml` and a tarball in `publish_release.yml`.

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
4. Copies the plugin directory into a new version directory of the [plugin store](../../store/)
5. Runs the `install` hook if defined (e.g., `task build`), with [consent](../../hooks/) when the repo is not built in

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

The directory is copied into the [plugin store](../../store/). The `install` hook then runs in that copy, so a Go plugin installs from its own directory alone (`gol plugin install ./projects/golem-plugin-manager`) without the rest of the monorepo. Local plugins can also be updated if the source path still exists — the installer compares versions and installs the source if it is newer.

A local directory must be written as a path (`./my-plugin`, not `my-plugin`): a bare name always
goes to the [plugin index](../../repos/#a-bare-name-never-means-a-folder).

## Supported Source Formats

| Format | Example |
|--------|---------|
| Plugin name, optionally with a range | `tools`, `semver@^1.2` |
| Plugin of a given repo | `acme/golem-extras:lint` |
| Local path | `./my-plugin`, `/opt/plugins/golem-scan` |
| GitHub shorthand | `org/repo` |
| With version tag | `org/repo@v1.2.0` |
| HTTPS URL | `https://github.com/org/repo.git` |
| SSH URL | `git@github.com:org/repo.git` |

## See Also

- [Plugin Overview](../../) — How plugins work and quick start guide
- [Authoring Plugins](../authoring/) — Create plugins with the plugin.yaml schema
- [Publishing a Plugin Repo](../publishing/) — Release plugins others install by name
- [Hook Consent](../../hooks/) — When install hooks run
- [CLI Reference](../../../cli-reference/plugin/) — Full command reference for `gol plugin`
