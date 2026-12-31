+++
title = "Plugin Index and Repos"
description = "Where gol finds a plugin by name: the layered plugin index, its cache, and the gol plugin repo commands."
icon = "hub"
date = "2026-12-20T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 7
+++

## Overview

`gol plugin install tools` names a plugin, not a place. `gol` looks the name up in the **plugin
index**: a list of GitHub repos that publish plugins, merged from several layers. The index says
which repo offers the name; the repo's releases say which version to install.

```bash
gol plugin repo refresh          # fetch what every indexed repo offers
gol plugin search                # list what they offer
gol plugin install tools         # install by name
```

Plugins are not tied to one repo. A repo of yours is added like any other:

```bash
gol plugin repo add acme/golem-extras
gol plugin install lint
```

## The layers

| Layer | Where it comes from | Built in | Scope |
|-------|---------------------|----------|-------|
| `seed` | Compiled into `gol`. Lists the repos needed to install the plugin manager and the plugins `gol` requires. | yes | everywhere |
| `manager` | `golem-plugin-index.yaml`, shipped inside the installed plugin manager, plus a newer copy fetched by `gol plugin repo refresh` and kept in `<config-dir>/cache/plugin-repos/manager-index.yaml`. | the shipped entries only, see below | everywhere |
| `user` | `<config-dir>/plugin-repos.yaml`, written by `gol plugin repo add` and `gol plugin repo remove`. | no | everywhere |
| `workspace` | The `repos:` list of a workspace's `.golem/plugins.yaml`. | no | that workspace only, for `gol plugin sync` |

A higher layer wins over a lower one. The `workspace` layer is the lowest and is never trusted;
see [Workspace Plugins](../workspace/).

**Built in** decides two things: a built-in repo's [lifecycle hooks](../hooks/) run without asking,
and a built-in repo cannot be removed. Only entries in the seed and in the manager index *as
shipped* are built in, and the shipped entries only count when the plugin manager itself was
installed from a seed repo (from a release or from that repo's source). A plugin manager installed
with `--repo` from another repo, from a URL or from a local path still has its index read, but
none of its entries is built in. A fetched copy can add repos and names, but it cannot drop a
shipped repo, change its track or tag pattern, or make a new repo built in.

Without the plugin manager, the index holds only the seed's repos and the repos you added. Install
the plugin manager to get the full list of repos it ships:

```bash
gol plugin install plugin-manager
```

## Resolving a name

`gol plugin install <name>`, `update` and `sync` resolve a name in this order:

1. An installed plugin keeps the repo it was installed from. One exception: if that is a built-in
   repo which no longer lists the name, and the built-in files give it to exactly one other repo
   (as `cluster`, `report` and `tools` moved from `duplicateguid/golem` to
   `duplicateguid/golem-plugins`), the plugin moves there and `gol` says so.
2. `--repo owner/name`, or the `owner/name:plugin` form, takes the plugin from that repo, indexed
   or not. That repo is not built in, so its hooks need [consent](../hooks/).
3. Otherwise the index: a built-in repo that lists the name wins. Among the other repos, the one
   in the highest layer wins. Two repos you added that offer the same name and no built-in repo
   is an error, `ambiguous-plugin`; pick one with `--repo`.

```bash
gol plugin install lint --repo acme/golem-extras
gol plugin install acme/golem-extras:lint
```

A name no repo offers fails with `unknown-plugin`. The cache may simply be empty: run
`gol plugin repo refresh` and try again.

### Plugin names

A plugin name is lower-case letters, digits and `-`, starting with a letter or digit
(`^[a-z0-9][a-z0-9-]*$`). Any other name is refused with exit code 2 (`invalid-name`) before
anything is read or written.

### Reserved names

The seed reserves the names of the plugins the built-in repos publish: `cluster`,
`plugin-manager`, `report`, `semver`, `stats` and `tools`.
A reserved name is only ever taken from a built-in repo:

- A lookup that would give a reserved name to a repo that is not built in is refused with
  `reserved-name` (exit 1), with a hint to run `gol plugin repo refresh` or install the plugin
  manager.
- A plugin installed from a repo that is not built in (a direct `owner/repo`, a URL, a repo you
  added) whose manifest takes a reserved name is refused with `reserved-name`, unless you named
  that plugin together with the repo: `owner/repo:name`, `--repo owner/repo name`, or
  `name --from-source owner/repo`. There is no `--force` for this.
- A workspace's declaration can never take a reserved name from a repo that is not built in.

`gol plugin install --help` does not mention reserved names; the refusal message names the
explicit form.

A plugin that already holds a reserved name from a repo that is not built in (installed by an older
`gol`) is never removed or disabled automatically. `gol plugin list`, `gol plugin info` and the
[plugin manager](../plugin-manager/) warn that it takes a reserved name: reinstall it from the
built-in repo, or keep it with an explicit `--repo`.

### Plugins no longer offered

`repo-health`, `setup-dev` and `update-branches` were removed from `duplicateguid/golem`. Their
names are not reserved and no built-in repo lists them, so `gol plugin install` answers
`unknown-plugin`. An installed copy keeps working and is never removed or disabled for you. Once
`duplicateguid/golem` has been fetched and its list lacks the name, `gol plugin list`,
`gol plugin info` and the [Plugin Manager](../plugin-manager/) show a release install of it as no
longer offered (health `unoffered`). The same applies to a release install from any repo whose
fetched list drops the name; see [`gol plugin list`](../../cli-reference/plugin/) for the cases
that are not marked. Only the repo it was installed from counts; another repo offering the same
name does not change this.

### A bare name never means a folder

`gol plugin install tools` always looks `tools` up in the index, even when a folder `tools` exists
in the current directory. A local install needs a path: it starts with `./`, `../`, `/` or `~`
(on Windows also `.\` or a drive letter). `owner/repo` and `owner/repo:name` always mean a repo.

```bash
gol plugin install ./tools           # the local folder
gol plugin install tools             # the plugin named tools, from the index
```

### Version ranges

`name@range` installs the newest release of that plugin inside the range. The range grammar is
described in [Self-description and version ranges](../writing/self-description/#version-ranges).

```bash
gol plugin install semver@^1.2
gol plugin install lint@~0.4
```

## Tracks: how releases map to versions

Each indexed repo has a **track**:

| Track | Release used for a plugin |
|-------|---------------------------|
| `core` | The release whose tag is the running `gol version`, so the plugin matches the CLI. A `gol` that is not a release build (`dev`, a prerelease) uses the latest release and says so. `gol plugin update` follows the core release: after `gol update`, it installs that release's plugin. |
| `own` | The plugin's own releases, found by the repo's tag pattern (default `plugins/{name}/{version}`). `duplicateguid/golem-plugins` uses `projects/golem-{name}/v{version}`. Drafts and prereleases are passed over. |

A repo you add is always on the `own` track. A plugin that `gol` requires is installed in the range
`gol` accepts: `semver` follows the newest stable `duplicateguid/golem-plugins` release in
`^1.0.0`, whatever the version of `gol`.

During `gol plugin update`, a newer release that has no package of the plugin for this machine is
skipped (`no-asset`, a warning, exit 0); the installed version is left as it is. A release listing
or download that fails is `download-failed`, exit 1. An install that finds no qualifying release
says there is no matching release.

## The cache

What each repo offers is cached in `<config-dir>/cache/plugin-repos/`, one file per repo. `gol
plugin search`, `gol plugin list` and the plugin manager read only the cache; `gol plugin repo
refresh` is what fetches it, through `gh`.

- An entry is **stale** after 24 hours. A `core`-track entry is also stale when a different `gol`
  version fetched it, so the first refresh after a `gol` upgrade fetches it again.
- Installing the plugin manager with `gol plugin install` fetches the stale repos too, so the
  plugins its index lists show their versions and descriptions at once.
- A failed refresh keeps the last good data. A repo that was never fetched offers only the names
  its index entry lists (`provides`).
- A built-in repo always offers the names it lists, whatever its cache says.

```bash
gol plugin repo refresh                       # every repo, plus a newer manager index
gol plugin repo refresh acme/golem-extras     # one repo
gol plugin repo refresh --if-stale            # only the stale ones
```

Refreshing every repo also fetches a newer copy of the plugin manager's index when the installed
plugin manager came from a built-in repo; the copy is used when its `serial` is higher than the
shipped file's.

## Commands

### `gol plugin repo add <owner/name>`

Adds a repo to the user layer and fetches what it offers. A repo you add is not trusted: it is on
the `own` track, and its hooks need consent. `--no-refresh` adds it without fetching.

```bash
gol plugin repo add acme/golem-extras
gol plugin repo add acme/golem-extras --no-refresh --json
```

Adding a repo that is already present succeeds and says so (`alreadyPresent` under `--json`).
When the repo is added but cannot be fetched (including `gh` missing), the command exits 5.

### `gol plugin repo remove <owner/name>`

Removes a repo you added, and its cache. Plugins installed from it stay installed and keep
updating from it. A built-in repo cannot be removed (`builtin-repo`, exit 1).

### `gol plugin repo list`

Lists every repo with its layer, track, the plugins it offers, its hook decision and when it was
last refreshed:

```console
$ gol plugin repo list
REPO                          LAYER   TRACK   PLUGINS          HOOKS     REFRESHED
duplicateguid/golem           seed    core    plugin-manager   trusted   never
duplicateguid/golem-plugins   seed    own     semver           trusted   never
```

`--json` also reports each layer with a `status` of `ok`, `error` (the layer could not be read and
is left out) or `warning` (the layer is in use, but part of it is not; for example a fetched
manager index that tries to set its own `source`, or a plugin manager that did not come from a
seed repo).

### `gol plugin repo refresh [owner/name...]`

Fetches what the named repos, or all of them, offer. Exits 5 when some repos were refreshed and
some failed, and 1 when all failed.

### `gol plugin repo hooks <owner/name> allow|deny|ask`

Sets whether the hooks of a repo's plugins may run. See [Hook Consent](../hooks/).

### `gol plugin search [query]`

Searches the cached offers by name and description. It reads only the cache and says when the
cache is stale:

```console
$ gol plugin search
NAME             REPO                          LATEST   INSTALLED   DESCRIPTION
plugin-manager   duplicateguid/golem           -        -           -
semver           duplicateguid/golem-plugins   -        -           -
note: the plugin cache is stale; run `gol plugin repo refresh`
```

`--json` adds, per result, the layer, whether the repo is built in, the platforms published, the
`golemVersion` range and its compatibility with the running `gol`, `described` (whether the
repo publishes a `golem-plugins.yaml` [descriptor](../writing/publishing/#the-repo-descriptor); it says
nothing about [self-description](../writing/self-description/)), and `shadowedBy` when a higher-ranked repo wins the name.

`gol plugin search` and `gol plugin repo list` only read: they create no configuration and run no
self-update check.

## Required plugins

`gol` requires some plugins for its own commands: today `semver`, for version resolution
(`gol repo-version`, `build`, `publish`), in the range `^1.0.0`. A required plugin that is not
installed shows as a `missing` row in `gol plugin list`, with the command that installs it:

```console
$ gol plugin list
No plugins installed.

Plugin semver is missing: required by gol for version resolution (gol repo-version, build, publish), and not installed. Install it with `gol plugin install semver`.
```

`gol plugin disable` and `gol plugin remove` refuse a required plugin (`required-plugin`, exit 1).
Only the command that needs a missing required plugin fails for it; see the
[semver plugin check](../../ci-cd/mandatory-tool-preflight/#semver-plugin-check).

## See Also

- [`gol plugin`](../../cli-reference/plugin/): every command, flag, exit code and JSON error code
- [Hook Consent](../hooks/)
- [Publishing a Plugin Repo](../writing/publishing/)
- [Workspace Plugins](../workspace/)
