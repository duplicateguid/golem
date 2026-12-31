+++
title = "gol plugin"
description = "Manage Golem plugins: install, update, roll back, sync a workspace, and manage the repos of the plugin index."
icon = "extension"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 240
+++

## Synopsis

```bash
gol plugin [command] [flags]
```

## Description

Manage Golem plugins. Plugins extend Golem with commands backed by standalone executables. How
they work is explained in [Plugins](../../plugins/); this page lists every command and flag.

| Command | Does |
|---------|------|
| [`list`](#gol-plugin-list) | List installed plugins |
| [`info <name>`](#gol-plugin-info-name) | Show one plugin |
| [`install <source>`](#gol-plugin-install-source) | Install a plugin |
| [`update [name]`](#gol-plugin-update-name) | Update installed plugins |
| [`rollback <name>`](#gol-plugin-rollback-name) | Switch back to an earlier installed version |
| [`remove <name>`](#gol-plugin-remove-name) | Remove a plugin |
| [`enable <name>`](#gol-plugin-enable-name), [`disable <name>`](#gol-plugin-disable-name) | Switch a plugin on or off |
| [`sync`](#gol-plugin-sync) | Install the versions a workspace's lock pins |
| [`migrate`](#gol-plugin-migrate) | Move plugins from the old flat directory into the store |
| [`search [query]`](#gol-plugin-search-query) | Search what the indexed repos offer |
| [`repo add\|remove\|list\|refresh\|hooks`](#gol-plugin-repo) | Manage the repos of the plugin index |

## Plugin names

`install`, `update`, `remove`, `enable`, `disable`, `info` and `rollback` take a plugin name of
lower-case letters, digits and `-`, starting with a letter or digit. Anything else is refused with
exit code 2 (`invalid-name` under `--json`) before anything is read or written. For `install` this
applies to a bare name and to the name in `owner/name:plugin`; a path, URL or `owner/repo` source
is not a name. A plugin installed long ago under a looser name can still be removed, disabled and
shown, but not enabled, updated or rolled back: remove it and reinstall it under a valid name.

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | Success, including "already installed", "up to date" and "nothing to do". |
| 1 | Failure, including usage errors, network failures and refusals (a required plugin, a built-in repo). |
| 2 | A plugin name or version that is not one (`invalid-name`, `invalid-version`). Nothing was read or written. |
| 3 | A lifecycle hook needs [consent](../../plugins/hooks/) that was not given, and no prompt was possible. Nothing was changed for that plugin. |
| 4 | Integrity or lock failure: a checksum mismatch, a changed release asset, a stale or invalid workspace lock, or a locked plugin version that has not been synced. Nothing was changed for that plugin. |
| 5 | Partial: some repos were refreshed and some failed (`repo refresh`, `repo add`). |

When one command handles several plugins, it exits with the first of 4, 1, 3, 5, 0 that any of
them produced.

## JSON output

Every command takes `--json` and then writes exactly one JSON document to stdout; diagnostics stay
on stderr. `gol plugin list --json` is an array; every other document is an object whose first key
is `"schema": 1`. A command that fails still writes its document, with
`"error": {"code": "<code>", "message": "<one line>"}`, and the exit code above. Usage errors
(missing arguments, an unknown flag, a flag combination the command refuses) are the exception:
they write nothing to stdout, print the error on stderr and exit 1. The documents
match the golden files in `projects/golem/cmd/plugin/testdata/contracts/`.

`install`, `update`, `remove`, `enable`, `disable` and `rollback` write an action result: `action`
and one entry per plugin under `results`, with `name`, `status`, `from`, `to`, `repo`, `message`,
and `error` or `consent` when they apply. Statuses: `installed`, `already-installed`, `updated`,
`up-to-date`, `skipped`, `removed`, `enabled`, `disabled`, `rolled-back`, `refused`,
`consent-required` and `failed`.

Error and reason codes:

| Code | Exit | Meaning |
|------|------|---------|
| `invalid-name`, `invalid-version` | 2 | Not a plugin name, or a version the store cannot hold. |
| `unknown-plugin` | 1 | No indexed repo offers the name (or, for `repo hooks --plugin`, the repo does not offer it). |
| `ambiguous-plugin` | 1 | Two repos you added offer the name; choose one with `--repo`. |
| `reserved-name` | 1 | A [reserved name](../../plugins/repos/#reserved-names) from a repo that is not built in. |
| `not-installed` | 1 | The plugin is not installed. |
| `required-plugin` | 1 | `disable` or `remove` of a plugin gol requires. |
| `confirmation-required` | 1 | `remove --json` without `--yes`. |
| `name-mismatch` | 1 | An update whose package names a different plugin. |
| `no-previous-version` | 1 | `rollback` with nothing to go back to. |
| `incompatible-platform` | 1 | No package for this platform. |
| `download-failed` | 1 | A release listing or asset could not be fetched. |
| `no-asset` | 0 | During `update`: the newer release has no package for this machine; skipped. |
| `asset-changed`, `checksum-mismatch` | 4 | The package does not match what was recorded or pinned. |
| `consent-required` | 3 | A hook needs consent (`reason`: `repo-not-allowed`, `hook-changed`, `hook-new`). |
| `hooks-denied`, `hooks-changed-declined` | 1 | The repo's hooks are denied, or a changed hook was refused at the prompt. |
| `store-unavailable` | 1 | The [plugin store](../../plugins/store/) cannot be written now. |
| `legacy-in-use` | 1 | `migrate --remove-legacy` refused; the reason says why. |
| `builtin-repo`, `invalid-repo`, `unknown-repo` | 1 | `repo` commands: a built-in repo cannot be removed or changed; not `owner/name`; not in the index. |
| `refresh-failed` | 1 or 5 | A repo could not be refreshed. |
| `internal` | 1 | Anything else. |

The [workspace codes](../../plugins/workspace/#exit-codes-and-error-codes) of `sync` are listed
with it. The constants in the code are the authoritative list; a consumer should show an unknown
code as its text.

## Subcommands

### `gol plugin list`

Lists every installed plugin with name, command path, version, status, description and source. A
plugin that cannot be loaded is listed too, with the reason beneath the table, and a
[required plugin](../../plugins/repos/#required-plugins) that is not installed is listed as
`missing` with the command that installs it.

| Status | Meaning |
|--------|---------|
| `enabled` | Loaded, and registers as a command |
| `disabled` | Loaded, but switched off |
| `invalid` | Could not be loaded: an unparsable manifest, a name that disagrees with its directory, a missing or non-executable command, or a [workspace-locked](../../plugins/workspace/) version that is not installed |
| `inert` | Loaded and enabled, but can never register: its name is taken by a built-in, or its declared parent does not exist |
| `missing` | Required by gol and not installed |

```console
$ gol plugin list
NAME     COMMAND   VERSION   STATUS     DESCRIPTION       SOURCE
broken   -         -         invalid    -                 -
scan     scan      1.2.0     enabled    Scan a cluster    (local)
setup    setup     0.9.0     disabled   Set up a dev box  (local)

1 plugin is installed but not usable:
  broken   invalid   invalid manifest: parsing manifest …/plugin.yaml: yaml: line 3: …
Run `gol plugin info <name>` for details, or --verbose for the discovery log.
Reinstall a plugin that is not usable with `gol plugin install <name> --force`.
```

`--json` adds per plugin: `repo`, `builtin`, `required`, `requiredBy`, `requiredRange`, `health`
(`ok`, `broken`, `inert`, `incompatible`, `unmigrated`, `reserved-name`, `unoffered`) and `healthDetail`, `prebuilt`,
`activeVersion`, `previousVersion`, `installedVersions`, `available` (the newest version in the
cache, its release tag, when it was fetched and whether that is stale), `updateAvailable`,
`compatibility` (`status`, `golemVersion` range, running version), `lock` (`status`, `workspace`,
`version`), `describe` (`static`, `ok`, `failed`) and `described`. Nothing in it reaches the
network.

A plugin that holds a [reserved name](../../plugins/repos/#reserved-names) but was installed from
a repo that is not built in (for example by an older `gol`) is never removed or disabled. `list`
and `info` print a warning, `takes a reserved name from <repo>; reinstall from the built-in repo
or keep with `--repo``, and `--json` carries it in `healthDetail`, with `health`
`reserved-name` (or after the detail of another problem).

A working plugin is `unoffered` when it was installed from a repo's release and the last
successfully fetched list of that repo no longer holds its name. Only the repo it was installed
from counts; another repo offering the same name does not change this. It keeps working and is
never removed or disabled for you: `list` and `info` add a note, `gol plugin update` skips it
saying no repo offers it, `gol plugin install <name>` (with or without `--force`) over it fails
with `no-asset` when the repo has no release of it, and `gol plugin remove <name>` removes it. A
plugin with another problem keeps that `health`, with the note after its detail in `healthDetail`.
It is not `unoffered`:

- when the repo has never been fetched (offline, or before the first `gol plugin repo refresh`); a
  later failed refresh keeps the last fetched list, so it does not change the answer;
- when a built-in file (the seed or the plugin manager's index) still lists the name for the repo,
  or the built-in files moved it to another repo that offers it;
- when it was installed from a local directory or built from a clone (`--from-source`, a git URL);
- when `reserved-name` applies: only `reserved-name` is shown.

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output in JSON format |

---

### `gol plugin info <name>`

Shows one installed plugin: name, version, status, author, homepage, directory, command, parent,
the `golemMajor` or `golemVersion` it declares, source, platforms, examples, whether it is
[described](../../plugins/writing/self-description/), and for a release install the asset URL, the SHA-256
of what was installed and the release tag and platform (`Asset`, `Asset SHA-256`,
`Asset release`). A plugin installed [for one workspace only](../../plugins/workspace/#gol-plugin-sync)
gets a note saying `gol plugin enable <name>` makes it global.

The status agrees with `gol plugin list`. A plugin that cannot be loaded is reported, not refused:
the fields that could be read are printed with a `Problem:` line. In text mode a plugin that is not
installed is an error.

With `--json`, a plugin that is not installed but that an indexed repo offers is described from
the cache: `{"schema": 1, "installed": false, "plugin": {…}}` with `name`,
`shortDescription`, `repo`, `builtin`, `required`, `requiredBy`, `requiredRange`, `described`,
`available` (`version`, `releaseTag`, `fetchedAt`, `stale`), `compatibility`, `platforms` and
`hookConsent`, exit 0. A name no repo offers
fails with `unknown-plugin`, exit 1.

For an installed plugin, `--json` writes `{"schema": 1, "installed": true, "plugin": {…}}` with the `list` fields plus
`hooks`, `hooksSkipped`, `hookConsent`, `commands` (each with its flags) and `versions` (each
installed version with `active`, `previous`, `verified`, `installedAt`, `source` and `lockedBy`).

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output in JSON format |

---

### `gol plugin install <source>`

Installs a plugin by name through the [plugin index](../../plugins/repos/), or from a local
directory, a GitHub release or a git repository.

| Source | Example | Means |
|--------|---------|-------|
| `<name>` | `tools` | The plugin of that name, from the repo the index names |
| `<name>@<range>` | `semver@^1.2` | The newest release of it inside the [range](../../plugins/writing/self-description/#version-ranges) |
| `owner/repo:<name>` | `acme/golem-extras:lint` | That plugin, from that repo (as `--repo`) |
| a path | `./path/to/plugin`, `../x`, `/opt/x`, `~/x` | A local directory |
| `owner/repo` | `acme/golem-scan` | A GitHub release asset of that repo |
| `owner/repo@<tag>` | `acme/golem-scan@v1.2.0` | That release |
| HTTPS or SSH URL | `https://github.com/acme/repo.git`, `git@github.com:acme/repo.git` | A git clone |

A local directory must be written as a path: it starts with `./`, `../`, `/` or `~` (on Windows
also `.\` or a drive letter). A bare name never installs a folder, and `owner/repo` is always a
repo, even where a folder of that name exists.

```bash
gol plugin install tools
gol plugin install semver@^1.2
gol plugin install lint --repo acme/golem-extras
gol plugin install ./projects/golem-plugin-manager
gol plugin install acme/golem-scan@v1.2.0 --checksum sha256:<hex>
gol plugin install report --from-source duplicateguid/golem-plugins --branch feature/new-plugin
```

#### By name

The repo is chosen as [Resolving a name](../../plugins/repos/#resolving-a-name) describes; its
track decides the release:

- **core track** (`duplicateguid/golem`): the prebuilt package attached to the release whose tag
  is the running `gol version`, so the plugin matches the CLI and needs no Go or task. A build that
  is not a release (`dev`, a prerelease) uses the latest release and says so. Packages are
  published for linux/amd64; on another platform the install fails, names the published platforms
  and suggests `--from-source`.
- **own track**: the newest stable release of that plugin, by the repo's tag pattern, inside the
  range if one is given. `semver`, required for version resolution, comes from
  `duplicateguid/golem-plugins` (tags `projects/golem-semver/v<version>`), newest release in
  `^1.0.0`. To install it from a checkout or from source instead:

```bash
gol plugin install <golem-plugins checkout>/projects/golem-semver
gol plugin install semver --from-source duplicateguid/golem-plugins
```

Without the plugin manager and before the first `gol plugin repo refresh`, the index offers only
the seed's names (`plugin-manager` and `semver`). Run `gol plugin repo refresh`, or install the
plugin manager, before installing other plugins by name. A name that resolves to no repo fails
with `unknown-plugin`.

**Re-running it is safe.** A plugin installed by name that is already installed at the version the
index resolves is left alone and the command succeeds, so `gol plugin install tools && gol tools
install <tool>` (the command the preflight prints) can run again. A different installed version is
refused with a pointer to `gol plugin update <name>`, and a disabled one with a pointer to `gol
plugin enable <name>`. A copy installed some other way, or from an asset other than the one just
verified (another `--checksum`, or changed bytes on the same release), is refused. `--force`
always reinstalls.

#### From a release (`owner/repo`)

The release is listed with `gh api` and the asset is downloaded with `gh release download`, so both
use your `gh` login and work for private repos. The asset named
`golem-plugin-<name>-<os>-<arch>.tar.gz` is taken when the name is known, else the first
`golem-plugin-*-<os>-<arch>.tar.gz`; see [Asset selection](../../plugins/writing/distribution/#asset-selection).
If something other than the asset arrives, such as GitHub's sign-in page, the install stops with
`received an HTML page instead of release asset …; is gh authenticated for <org>/<repo>?`; see
[Troubleshooting](../../troubleshooting/#received-an-html-page-instead-of-release-asset).

#### Integrity

A downloaded release asset is verified **before** it is extracted and before any hook runs.

- By default it is checked against the SHA-256 GitHub publishes for it.
- `--checksum` pins it to a digest you obtained separately. This is the only check that still holds
  if the release itself is compromised.
- When neither is available the install proceeds and says so.

A mismatch fails the install and nothing is extracted or executed. The install records the asset
it verified (URL, SHA-256, release tag and platform) in the [store](../../plugins/store/#the-state-file);
`gol plugin info` shows them and `gol plugin update` checks against them. Git installs
(`--from-source`, a URL) resolve a mutable branch or tag, are not checksummed, and say so.

#### From source

`--from-source <owner/repo>` clones the repo and installs `projects/golem-<name>/`:

```bash
gol plugin install my-plugin --from-source myorg/repo
gol plugin install my-plugin --from-source myorg/repo --branch feature/new-plugin
```

When `gh` is logged in to github.com, the clone authenticates through `gh`'s credential helper for
that one `git` call only, so a private repo clones with your `gh` login and `gh`'s token is never
stored by your own credential helpers. Without a logged-in `gh`, `git` uses your usual credentials.

#### Hooks

A plugin built on your machine (from source, a git clone, a local path, or a release package that is
not prebuilt) may run its install hook. Hooks of plugins from built-in repos and local paths run
as before; any other repo's hooks run only with [consent](../../plugins/hooks/). Without a
terminal, or with `--json`, the command exits 3 instead of asking.

#### Atomicity

Without `--force`, installing over an existing plugin is refused (apart from the same-version case
above), with three ways forward: `gol plugin update <name>`, `--force`, or `gol plugin remove
<name>`. A failed install, including a failed hook, leaves the installed plugins exactly as they
were, so the same command can be run again once the cause is fixed. A failed `--force` keeps the
version it was replacing.

| Flag | Default | Description |
|------|---------|-------------|
| `--repo` | | Repo (`owner/name`) to install the named plugin from, instead of the one the index names |
| `--from-source` | | Clone that repo and install the plugin from its `projects/` directory |
| `--branch` | the repo's default branch | Git branch or tag to clone with `--from-source` |
| `--checksum` | | Expected SHA-256 of the release asset (bare hex or `sha256:<hex>`) |
| `--force` | `false` | Reinstall over an existing plugin, even one at the same version |
| `--allow-hooks` | `false` | Run the hooks of plugins from repos that are not built in, for this run, without asking, whatever is downloaded |
| `--allow-hook-sha256` | | Run, without asking, only a hook whose text has this SHA-256 (repeatable); refuse any other |
| `--remember` | `false` | With `--allow-hooks` or `--allow-hook-sha256`: also allow those repos' hooks from now on, as they are now |
| `--json` | `false` | Output in JSON format |

---

### `gol plugin update [name]`

Updates one plugin, or all of them, to the newest version their source offers:

- **release**: the newest release by the plugin's repo and track. A core-track plugin follows the
  release of the running CLI, so after `gol update` it installs the matching plugin. A prebuilt
  package skips `hooks.update`.
- **git**: pulls the clone.
- **local**: compares the version in the source directory and installs it if newer. Warns if the
  source path no longer exists.

The new version is placed beside the old one in the [store](../../plugins/store/), which is kept as
the previous version for [`rollback`](#gol-plugin-rollback-name). A plugin you disabled stays
disabled:

```console
$ gol plugin update scan
✓ scan: updated v1.2.0 → v1.3.0 (still disabled — run `gol plugin enable scan` to switch it on)
```

A release listing or asset that cannot be fetched fails that plugin (`download-failed`, exit 1),
with `gh`'s reason. A release that holds no package of the plugin for this machine is skipped
instead: `skipped (no-asset)`, a warning on stderr, exit 0, and the installed version is left as it
is. A package whose manifest names a different plugin fails with `name-mismatch` before anything is
replaced.

#### A changed release asset

Release updates are verified against the published digest, then against the record of what was
installed, keyed on the **release tag and platform**:

- A **new release tag** is expected to have a new asset; it is installed and recorded.
- The **same release tag and platform** serving a **different asset** (other bytes, or the asset
  under another name) is refused (`asset-changed`, exit 4). A published release asset should never
  change, and whoever can replace an asset can replace the digest beside it, so the published digest
  cannot tell a re-release from a substitution. Nothing is extracted or executed.
- A plugin installed before the record existed has nothing to compare against; the update says so
  and records the asset next time. A record that holds only the asset URL and SHA-256 has its tag
  read from the URL and its platform taken to be this machine's; `gol plugin info` marks such a tag
  as inferred.
- A record made for another platform is not compared; this platform's asset is installed and
  recorded.

```console
$ gol plugin update scan
✗ scan: release asset changed since it was installed: scan was installed from https://github.com/org/scan/releases/download/plugins/scan/1.2.0/golem-plugin-scan-linux-amd64.tar.gz with sha256 66176daf…, and release plugins/scan/1.2.0 for linux/amd64 now serves https://github.com/org/scan/releases/download/plugins/scan/1.2.0/golem-plugin-aaa-linux-amd64.tar.gz with sha256 9f2c4e0d…. A published release asset should never change: …
```

If you have confirmed the change is a legitimate re-release, accept it for that one plugin:

```console
$ gol plugin update scan --accept-asset-change
✓ scan: installed v1.2.0 → v1.2.0 from a changed release asset (sha256 66176daf1b95ddc05ffdd21b87747106e3d12357dc96a959206ae2c9f218d00d → 9f2c4e0d3b7a61f85c2e9d04a1b6f3c7e8d5a2b90c14f6e7d3a8b5c2e1f09dc1)
```

Both digests are printed in full so they can be compared against a checksum obtained out of band.
The accepted asset becomes the new record, so the acceptance covers this one change only.
Reinstalling with `gol plugin install <source> --force` also replaces the record.

| Flag | Default | Description |
|------|---------|-------------|
| `--accept-asset-change` | `false` | Accept a release asset that changed since it was installed from the same release tag (requires a plugin name) |
| `--allow-hooks` | `false` | As for `install` |
| `--allow-hook-sha256` | | As for `install` (repeatable) |
| `--remember` | `false` | As for `install` |
| `--json` | `false` | Output in JSON format |

---

### `gol plugin rollback <name>`

Switches a plugin back to the version it ran before its last install or update, or to another
installed version with `--to`. Nothing is downloaded and no hook runs; the version switched away
from is kept. See [Keeping versions and rolling back](../../plugins/store/#keeping-versions-and-rolling-back).

```bash
gol plugin rollback cluster
gol plugin rollback cluster --to 1.1.0 --json
```

| Flag | Default | Description |
|------|---------|-------------|
| `--to` | the previous version | Installed version to switch to |
| `--json` | `false` | Output in JSON format |

---

### `gol plugin remove <name>`

Removes an installed plugin, all its versions and its state. The removal is remembered, so the
[store migration](../../plugins/store/#migration-from-the-flat-directory) never brings it back. A
required plugin is refused (`required-plugin`).

| Flag | Default | Description |
|------|---------|-------------|
| `--yes` | `false` | Skip the confirmation prompt |
| `--json` | `false` | Output in JSON format (requires `--yes`) |

---

### `gol plugin enable <name>`

Enables a disabled plugin; its commands register on the next run. Enabling a plugin that
[`gol plugin sync` installed for one workspace](../../plugins/workspace/#gol-plugin-sync) makes it
global.

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output in JSON format |

---

### `gol plugin disable <name>`

Disables a plugin without removing it. A required plugin is refused (`required-plugin`).

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output in JSON format |

---

### `gol plugin sync`

```bash
gol plugin sync [--update [name...]] [--dir <path>] [--json]
```

Installs exactly the plugin versions locked by `.golem/plugins.lock` of the workspace holding the
current directory (or `--dir`), checking each package against the lock's SHA-256, and pins them to
that workspace. Only prebuilt packages are installed and no hook runs. With `--update`, the plugins
declared in `.golem/plugins.yaml` (or only those named) are resolved again and the lock is rewritten
first. See [Workspace Plugins](../../plugins/workspace/).

| Flag | Default | Description |
|------|---------|-------------|
| `--update` | `false` | Resolve the declared plugins again and rewrite the lock first |
| `--dir` | the current directory | Directory to find the workspace from |
| `--json` | `false` | Output in JSON format |

---

### `gol plugin migrate`

Moves the plugins of the old flat plugin directory into the versioned
[plugin store](../../plugins/store/#migration-from-the-flat-directory), resuming an interrupted
migration and adding plugins an older `gol` changed since as inactive versions. It also runs by
itself at start-up. The old directory is left as it was. With no old directory, `migrate` and
`migrate --dry-run` print `No plugins to migrate.` (exit 0); with an old directory, `--dry-run`
reads it and reports one `would-migrate` result per plugin (exit 0) without writing anything.
`migrate --remove-legacy` has nothing
to delete and fails with `legacy-in-use` (exit 1), and so does `migrate --remove-legacy --dry-run`,
which predicts that run. An old directory that exists but cannot be read also fails with
`legacy-in-use`, exit 1.

| Flag | Default | Description |
|------|---------|-------------|
| `--remove-legacy` | `false` | Delete the old plugin directory once every plugin in it is in the store |
| `--include-failed` | `false` | With `--remove-legacy`, also delete plugins the migration could not move |
| `--dry-run` | `false` | Write nothing; report what the migration would do (`would-migrate` per plugin) or, with `--remove-legacy`, only what would be deleted |
| `--reimport` | | Bring back a removed plugin from the old directory |
| `--json` | `false` | Output in JSON format |

---

### `gol plugin search [query]`

Searches the plugins the indexed repos offer, by name and description. Only the cache is read;
`gol plugin repo refresh` brings it up to date. See [Commands](../../plugins/repos/#commands).

| Flag | Default | Description |
|------|---------|-------------|
| `--json` | `false` | Output in JSON format |

---

### `gol plugin repo`

Manages the repos of the [plugin index](../../plugins/repos/). Repos you add are kept in
`plugin-repos.yaml` in the config directory; built-in repos cannot be removed.

| Command | Flags | Does |
|---------|-------|------|
| `gol plugin repo add <owner/name>` | `--no-refresh`, `--json` | Add a repo and fetch what it offers. Exits 5 when it was added but could not be fetched. |
| `gol plugin repo remove <owner/name>` | `--json` | Remove a repo you added, with its cache. Plugins installed from it stay installed. |
| `gol plugin repo list` | `--json` | List the repos and, with `--json`, the layers and their status (`ok`, `error`, `warning`). |
| `gol plugin repo refresh [owner/name...]` | `--if-stale`, `--json` | Fetch what the named repos, or all of them, offer. Exits 5 when some failed, 1 when all failed. |
| `gol plugin repo hooks <owner/name> allow\|deny\|ask` | `--plugin` (with `allow`, repeatable), `--json` | Set whether the hooks of the repo's plugins may run. See [Hook Consent](../../plugins/hooks/#setting-a-repos-answer). |

## Building Plugins

See [`gol build plugin`](../build/#gol-build-plugin-name) and
[Publishing a Plugin Repo](../../plugins/writing/publishing/).

## See Also

- [**Plugins**](../../plugins/): how plugins work
- [**Plugin Index and Repos**](../../plugins/repos/)
- [**Hook Consent**](../../plugins/hooks/)
- [**The Plugin Store**](../../plugins/store/)
- [**Workspace Plugins**](../../plugins/workspace/)
- [**Self-description and Version Ranges**](../../plugins/writing/self-description/)
- [**Plugin Manager**](../../plugins/plugin-manager/)
- [`gol completion`](../completion/): shell completion, including plugin commands
