+++
title = "The Plugin Store"
description = "How installed plugins are kept: one directory per version, the state file, rollback, and the migration from the old flat plugin directory."
icon = "inventory_2"
date = "2026-12-20T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 9
+++

## Layout

Installed plugins live in the **plugin store**, `<config-dir>/plugin-store/`. Each installed
version is a complete directory that is never changed after install; a state file says which
version is active.

```
<config-dir>/plugin-store/
  state.json                  which version of each plugin is active, and what gol knows about it
  .lock                       held by a gol that is changing plugins
  cluster/
    1.2.0/                    one complete plugin tree per version
      plugin.yaml             exactly as packaged: no enabled, no source
      bin/golem-cluster
    1.3.0/
    1.3.0.describe.json       the plugin's self-description, beside the version it describes
  semver/
    1.0.3/
```

`<config-dir>` is `--config`, else `GOLEM_CONFIG_DIR`, else the platform default
(`~/.config/golem` on Linux, `~/.golem` on macOS and Windows); see
[configuration directory selection](../../configuration/config-yaml/#file-location).

A version directory is named after the manifest's `version`. A version that cannot be a directory
name is refused at install with `invalid-version` (exit 2).

Install and update unpack into a staging directory, check it, run any [hook](../hooks/) there, and
only then make it the active version. A failed install or update leaves the active version as it
was. Two `gol` processes changing plugins at once take turns through `.lock`.

## The state file

`state.json` is written by `gol` only; do not edit it. Per plugin it records the `active` and
`previous` versions, whether the plugin is `enabled`, the repo it came from, and per version where
it came from (`source`: type, URL, release tag, platform, asset name and SHA-256), when it was
installed, whether it has run successfully once (`verified`) and whether it
[described itself](../writing/self-description/). It also holds:

- `consent`: the [hook consent](../hooks/#where-answers-are-stored) decisions;
- `pins`: which version each [workspace](../workspace/) runs, written by `gol plugin sync`;
- `removed`: plugins you removed, so that a migration never brings them back;
- `migratedFrom`: the old flat directory it was migrated from.

Because the install record lives in the state file, a plugin's own `plugin.yaml` is never
rewritten. A git install in particular does not write a `source` block into the clone's tracked
`plugin.yaml`, so a later `git pull --ff-only` of that clone does not fail.

## What a plugin sees

`GOLEM_PLUGIN_DIR` is set to the directory of the version that runs, so paths relative to the
plugin keep working. For a lifecycle hook it is the staging directory the new version is being
prepared in, which becomes the version directory only once the install or update succeeds; a hook
must not record that path. Do not write into it: a version directory is
shared by every workspace that runs that version. Keep data in your own directory under the user's
config or cache directory.

## Keeping versions and rolling back

After an update, the version it replaced is kept as `previous`. A new version is `verified` the
first time one of its commands exits 0. At the end of every install, update, rollback and sync,
`gol` deletes every version that is not active, not previous, not pinned by a workspace, not
imported by the migration, and not the newest verified version while the active one is unverified.
So the previous version survives until the new one has run once.

```bash
gol plugin rollback cluster              # back to the previous version
gol plugin rollback cluster --to 1.1.0   # to another installed version
gol plugin rollback cluster --json
```

Rollback switches the active version. Nothing is downloaded and no hook runs, and the version
switched away from is kept. A plugin with nothing to go back to fails with `no-previous-version`.
`gol plugin info --json` lists the installed versions under `versions`: each with `version`,
`active`, `previous`, `verified`, `installedAt`, `source` and `lockedBy`, the workspaces whose
lock pins it.

An update whose new package names a different plugin than the one installed fails before anything
is replaced: `name-mismatch`, or `invalid-name` when the new name is not a valid name; exit 1.

## Migration from the flat directory

Before the store, plugins lived in `<config-dir>/plugins/<name>/`, and `gol` rewrote each
plugin's `plugin.yaml` to record `enabled` and `source`. The first `gol` start-up that finds that
directory copies every plugin in it into the store: nothing to reinstall. The old directory is left
exactly as it was, as a backup, and an older `gol` run against the same configuration keeps working
from it.

```bash
gol plugin migrate                       # run or resume the migration, and say what it did
gol plugin migrate --json
gol plugin migrate --remove-legacy --dry-run
gol plugin migrate --remove-legacy       # delete the old directory once nothing needs it
gol plugin migrate --reimport scan       # bring back a plugin you removed from the store
```

| Flag | Effect |
|------|--------|
| `--remove-legacy` | Delete the old directory, only when every plugin in it is in the store and none of them changed since. Otherwise it refuses with `legacy-in-use` and says why. |
| `--include-failed` | With `--remove-legacy`: also delete plugins the migration could not move. |
| `--dry-run` | Write nothing. Reports, read-only, what the migration would do (`would-migrate` per plugin) or, with `--remove-legacy`, only what would be deleted. |
| `--reimport <name>` | Bring back a removed plugin from the old directory. Not with `--dry-run`. |
| `--json` | One result per plugin, with `status` `migrated`, `skipped`, `failed`, `interrupted` or (`--dry-run`) `would-migrate`, and a `reason`. |

With no old plugin directory, `gol plugin migrate` and `gol plugin migrate --dry-run` print
`No plugins to migrate.` and exit 0 (`--json`: an empty `results` and no `legacy`). With
`--remove-legacy` there is nothing to delete, so it fails with `legacy-in-use` (exit 1), and
`--remove-legacy --dry-run` fails the same way, as it predicts that run. An old directory that
exists but cannot be read also fails with `legacy-in-use`, exit 1.

How it behaves:

- **The store's state wins.** Once a plugin is in the store, the old directory is only a source of
  versions to import. A plugin an older `gol` updated in the old directory since is added as an
  extra, inactive version, available to `rollback`; the active version, `enabled`, consent and
  source are not touched.
- **A removed plugin stays removed.** Neither the automatic migration nor a plain
  `gol plugin migrate` brings it back; `--reimport <name>` does.
- **Interrupted is not failed.** An I/O error while copying is an interruption: the result is
  `interrupted`, and the next start-up resumes. A plugin is `failed` only when its old copy cannot
  be read or is not a valid plugin.
- **A store that cannot be written.** When the store cannot be written (a read-only config
  directory, say) or the migration is unfinished, plugins do not disappear: `gol` reads the old
  directory, read-only, with one warning. `gol plugin list --json` reports such plugins with
  `health` `unmigrated`, and commands that must write to the store fail with `store-unavailable`.

After a migration, `gol plugin list` prints a note on stderr while the old directory is still there,
naming `gol plugin migrate --remove-legacy`.

### Going back to an older `gol`

An older `gol` reads only the old directory: it does not see plugins installed or updated in the
store since, and it does not read the hook consent decisions kept in `state.json`: those
decisions are forgotten while it runs. Run `gol plugin migrate` after returning to a current `gol` to import what the older one
changed.

## See Also

- [`gol plugin rollback` and `gol plugin migrate`](../../cli-reference/plugin/)
- [Workspace Plugins](../workspace/): how a workspace pins a version
