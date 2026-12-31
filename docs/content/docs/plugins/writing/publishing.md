+++
title = "Publishing a Plugin Repo"
description = "Lay out a GitHub repo of plugins, describe it with golem-plugins.yaml, and release packages that gol plugin install can find by name."
icon = "publish"
date = "2026-12-20T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 2
+++

## Overview

Any GitHub repo can publish plugins. Users add it to their [plugin index](../../repos/) and install
its plugins by name:

```bash
gol plugin repo add acme/golem-extras
gol plugin install lint
```

What the repo needs:

1. one directory per plugin, `projects/golem-<name>/`;
2. a committed `golem-plugins.yaml` at the root, listing the plugins;
3. releases tagged per plugin, carrying `golem-plugin-<name>-<os>-<arch>.tar.gz` and the release
   descriptor `golem-plugins.yaml`.

## Layout

```
acme/golem-extras/
  golem-plugins.yaml            the repo descriptor (committed)
  projects/
    golem-lint/
      plugin.yaml               the manifest, see Authoring Plugins
      version.yaml              the plugin's version
      Taskfile.yml              its build task
      bin/golem-lint            the command (a script, or built by task build)
    golem-notes/
      …
```

Each plugin has its own `version.yaml` and is released on its own. See
[Authoring Plugins](../authoring/) for the manifest and the build task.

### A bash-script plugin

A plugin can be a single script with nothing to compile:

```
projects/golem-hello/
  plugin.yaml
  version.yaml
  Taskfile.yml
  bin/golem-hello
```

```yaml
# plugin.yaml
apiVersion: golem.udit.ca/v2
name: hello
version: 0.0.0                    # stamped from version.yaml by gol build plugin
shortDescription: "Say hello"
command: ./bin/golem-hello
golemVersion: "^1.0.0"
describe: true
examples:
  - "gol hello"
```

```yaml
# version.yaml
major: 0
minor: 1
patch: 0
```

```yaml
# Taskfile.yml
version: "3"
tasks:
  build:
    desc: "Nothing to compile"
    cmds:
      - echo "script plugin, nothing to compile"
```

```sh
#!/bin/sh
# bin/golem-hello (executable)
set -eu
PLUGIN_DIR="$(cd "$(dirname "$0")/.." && pwd)"
field() { sed -n "s/^$1:[[:space:]]*//p" "$PLUGIN_DIR/plugin.yaml" | head -n 1 | tr -d "\"'"; }

case "${1:-}" in
  __golem-describe)
    printf '{"protocol":"golem.udit.ca/describe/v1","name":"%s","version":"%s","commands":[]}\n' \
      "$(field name)" "$(field version)"
    exit 0 ;;
  "") echo "hello" ;;
  *) echo "golem-hello: unknown argument: $1" >&2; exit 2 ;;
esac
```

The script is already the command, so `gol build plugin hello` marks its package `prebuilt`: no
hook runs at install, nothing needs consent, and the package can be pinned by a
[workspace lock](../../workspace/), which accepts only prebuilt packages. The script answers
`__golem-describe` (see [Self-description](../self-description/)) and rejects arguments it does not
know (see [Flags](../authoring/#flags-your-plugin-must-reject-what-it-does-not-understand)).

## The repo descriptor

`golem-plugins.yaml` at the repo root, committed:

```yaml
apiVersion: golem.udit.ca/v1
kind: PluginRepo
plugins:
  - name: lint
    path: projects/golem-lint
    tagPattern: "projects/golem-{name}/v{version}"
    shortDescription: "Lint the repository"
  - name: hello
    path: projects/golem-hello
    tagPattern: "projects/golem-{name}/v{version}"
    shortDescription: "Say hello"
```

| Field | |
|-------|--|
| `name` | Required; equals the manifest's `name`. |
| `path` | Required; the directory holding `plugin.yaml`, relative to the root. |
| `tagPattern` | Optional; how the plugin's release tags are named. `{version}` exactly once, `{name}` optional. Default `plugins/{name}/{version}`. |
| `shortDescription` | Copied from `plugin.yaml` by `gol build plugin`. |

You do not have to write it by hand: `gol build plugin <name>` adds or updates the plugin's entry
(name, path, description), keeps the others, their order, comments and any `tagPattern`, and does
not rewrite the file when nothing changed. Commit the result. The committed file never holds
versions.

`gol build plugin` also writes a **release descriptor** to the artifact directory: the same
document with only that plugin's entry, plus three generated fields:

```yaml
    version: 0.1.0                  # the stamped plugin version
    golemVersion: "^1.0.0"          # golemVersion, else the range golemMajor implies
    platforms: [linux/amd64]        # platforms with a package in this release
```

`--no-descriptor` skips both files. See [`gol build plugin`](../../../cli-reference/build/#gol-build-plugin-name).

## Releases

Release each plugin with a tag that matches its `tagPattern`, and attach to the release:

- `golem-plugin-<name>-<os>-<arch>.tar.gz`, from `gol build plugin <name>`;
- the release descriptor, as an asset named `golem-plugins.yaml`.

```bash
gol build plugin lint
gh release create projects/golem-lint/v0.4.0 \
  artifacts/projects/golem-lint/golem-plugin-lint-linux-amd64.tar.gz \
  artifacts/projects/golem-lint/golem-plugins.yaml
```

The tag must match the pattern exactly: with the default pattern, `lint` 0.4.0 is tagged
`plugins/lint/0.4.0`. Use `tagPattern: "plugins/{name}/v{version}"` for tags with a `v`. Drafts and
prereleases are passed over.

When one release carries several plugins, merge their release descriptors into one with
[`gol build plugin-descriptor`](../../../cli-reference/build/#gol-build-plugin-descriptor) and attach
the result:

```bash
gol build plugin-descriptor --out release/golem-plugins.yaml ./artifacts/projects
```

### What `gol` reads

On `gol plugin repo refresh`, `gol` takes the list of plugins and their tag patterns from the
committed root file, and each plugin's `version`, `golemVersion` and `platforms` from the
descriptor on its newest release. A descriptor fetched from GitHub may carry keys this `gol` does
not know, which it ignores; an unknown `apiVersion` is an error for that repo. `gol build plugin`
and `gol build plugin-descriptor` are strict.

A repo **without** a descriptor still works: plugin names are read from asset names
(`golem-plugin-<name>-<os>-<arch>.tar.gz`), tags are matched with the default pattern, and when no
tag matches the latest release is used. Versions and descriptions are unknown until install, and
`gol plugin search` shows such plugins as not described.

## Trust

A repo a user adds is never built in. Its plugins run with the user's permissions, and a plugin of
it that runs a lifecycle hook (a package that is not prebuilt, a `--from-source` install) asks for
[consent](../../hooks/) first. Its plugins cannot take a [reserved name](../../repos/#reserved-names) through a bare-name install;
only an explicit `owner/repo:name` or a local install can. Publish
prebuilt packages so that users can install without hooks.

## See Also

- [Authoring Plugins](../authoring/)
- [Distribution](../distribution/): packages, integrity and install sources
- [Plugin Index and Repos](../../repos/)
