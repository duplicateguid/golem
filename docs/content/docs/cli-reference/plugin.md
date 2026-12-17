+++
title = "gol plugin"
description = "Manage Golem plugins — install, update, remove, enable, and disable."
icon = "extension"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-03-21T00:00:00+00:00"
draft = false
toc = true
weight = 240
+++

## Synopsis

```bash
gol plugin [command] [flags]
```

## Description

Manage Golem plugins. Plugins extend Golem with additional commands backed by standalone executables. For a comprehensive guide on how plugins work, how to create them, and how to distribute them, see the [Plugins](../../plugins/) documentation.

## Subcommands

### `gol plugin list`

List every directory in the plugin directory with name, command path, version, status, description, and source. A plugin that cannot be loaded is listed too, rather than silently omitted, and the reason is printed beneath the table.

The status is what the plugin will actually do, which is not the same fact as the `enabled` key in its manifest:

| Status | Meaning |
|--------|---------|
| `enabled` | Loaded, and registers as a command |
| `disabled` | Loaded, but its manifest opts out |
| `invalid` | Could not be loaded — an unparsable manifest, a name that disagrees with its directory, a missing or non-executable command |
| `inert` | Loaded and enabled, but can never register — its name is already taken by a built-in, or its declared parent does not exist |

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

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--json` | bool | `false` | Output in JSON format. Entries carry `status` and, where applicable, `problem`. |

---

### `gol plugin install <source>`

Install a first-party plugin by name, or a plugin from a local directory, a GitHub release, or a source repository.

#### First-party install

A bare first-party plugin name (`tools`, `plugin-manager`, `report`, `update-branches`, `repo-health`, `setup-dev`) installs the prebuilt tarball published on the `duplicateguid/golem` release whose tag is the running `gol version`:

```bash
gol plugin install tools                     # e.g. from release 1.1.0 when golem is 1.1.0
gol plugin install tools --checksum sha256:<hex>
```

- A CLI that is not a release build (`dev`, a prerelease) installs from the latest release and prints a `--from-source` hint.
- Only `golem-plugin-<name>-<os>-<arch>.tar.gz` is accepted. Tarballs are published for linux/amd64; on another platform the install fails, names the published platforms, and suggests `gol plugin install <name> --from-source duplicateguid/golem --branch <tag>`.
- There is no git-clone fallback, and an asset whose `plugin.yaml` names another plugin is refused, on install and on update.
- The tarball is prebuilt, so `hooks.install` does not run (see [Prebuilt tarballs](../../plugins/distribution/#prebuilt-tarballs)). Integrity checks and the install record are the same as for any release install (below).
- A directory of the same name in the current directory is installed as a local plugin only when it holds a `plugin.yaml`. Use `./<name>` to install a local directory explicitly.
- **Re-running it is safe.** If the plugin is already installed from a Golem release at the version the release ships, the install changes nothing and prints `✓ Plugin "tools" (v<version>) already installed`. If that copy came from another Golem release, it also suggests `gol plugin update tools`. This keeps `gol plugin install tools && gol tools install …`, the command the preflight prints, working on a machine that already has the plugin.
- An installed copy at a **different** version is refused and left as it is. The error suggests `gol plugin update <name>` to upgrade it. An installed copy that is disabled is also refused, with a pointer to `gol plugin enable <name>`. A copy installed some other way, such as from a local directory or `--from-source`, is refused as for any existing plugin (below). The installed copy is also refused, and left as it is, when it does not match the asset this install just verified. That happens if `--checksum` pins a different asset, or if the same release now serves different bytes, which `gol plugin update` reports as a changed asset. `--force` always reinstalls.

`semver`, which computes repository versions, has a repository of its own. `gol plugin install semver` installs the newest `duplicateguid/golem-plugins` release of semver of major 1 (tags `projects/golem-semver/v1.x.y`), the one `gol` is built against, whatever the version of `gol`, and `gol plugin update semver` follows the same releases. Drafts, prereleases and other majors are passed over, even when GitHub marks one of them latest. That repository has no release yet, so until it has one, install it from a checkout or from source:

```bash
gol plugin install <golem-plugins checkout>/projects/golem-semver
gol plugin install semver --from-source duplicateguid/golem-plugins
```

#### Local install

Copy a plugin from a local directory:

```bash
gol plugin install ./path/to/plugin
gol plugin install /absolute/path/to/plugin
```

#### Release install (default for remote sources)

Downloads a pre-built tarball from GitHub release assets. Plugins are released with tags in the format `plugins/<name>/v<version>`:

```bash
gol plugin install org/repo
gol plugin install org/repo@v1.2.0
gol plugin install org/repo@plugins/scan/v1.2.0
```

The release's first `golem-plugin-*-<os>-<arch>.tar.gz` asset is installed. If no release asset is found, falls back to cloning the git repository.

The release is listed with `gh api` and the asset is downloaded with `gh release download`, so both use your `gh` authentication and work for private and internal repositories. If something other than the asset arrives, such as GitHub's sign-in page, the install stops with `received an HTML page instead of release asset …; is gh authenticated for <org>/<repo>?`. Check `gh auth status`; see [Troubleshooting](../../troubleshooting/#received-an-html-page-instead-of-release-asset).

#### Integrity

A downloaded release asset is verified **before** it is extracted and before its install hook runs, because the hook executes with your privileges.

- By default the asset is checked against the SHA-256 GitHub publishes for it. This detects corruption in transit and an asset replaced after publication.
- `--checksum` pins the asset to a digest you obtained separately. This is the only check that still holds if the release itself is compromised, because an attacker able to replace the asset can replace the digest published beside it.
- When neither is available the install proceeds and says so; it is never silent about installing something it could not verify.

```bash
gol plugin install org/repo --checksum sha256:9f2c…c1
gol plugin install org/repo --checksum 9f2c…c1          # bare hex also accepted
```

A mismatch fails the install and nothing is extracted or executed.

The install records the asset it verified in the installed `plugin.yaml`: the URL it resolved to (`source.asset-url`), the SHA-256 of the bytes that were installed (`source.sha256`), and the release tag and platform it was selected for (`source.release-tag`, `source.platform`). `gol plugin info` shows them as `Asset`, `Asset SHA-256` and `Asset release`, and `gol plugin update` checks against them (see below).

Git-clone installs (the fallback above, and `--from-source`) resolve a mutable branch or tag and are not checksummed. They report that they are unverified.

Whatever the source, the plugin is installed into `<plugin-dir>/<name>`, where `<name>` comes from its `plugin.yaml`. An install whose `name` is not a single directory name (for example `../x` or `a/b`) is refused before anything is written. The plugin directory itself is created on the first install.

#### Atomicity

Without `--force`, installing over an existing plugin is refused, apart from the first-party same-version case above. The error offers three ways forward: `gol plugin update <name>` to upgrade, `--force` to overwrite, or `gol plugin remove <name>` to discard it.

An install that fails — including one whose `hooks.install` fails — leaves the plugin directory exactly as it was. `gol plugin install` exiting non-zero means nothing was installed, so the same command can simply be run again once the cause is fixed. A failed `--force` overwrite restores the plugin it was replacing.

Supported remote source formats:

| Format | Example |
|--------|---------|
| First-party name | `tools` |
| GitHub shorthand | `org/repo` |
| With version | `org/repo@v1.2.0` |
| With plugin tag | `org/repo@plugins/scan/v1.2.0` |
| HTTPS URL | `https://github.com/org/repo.git` |
| SSH URL | `git@github.com:org/repo.git` |

#### From-source install

Clones a monorepo and installs from its `projects/golem-<name>/` subdirectory:

```bash
gol plugin install <name> --from-source <org/repo>
gol plugin install my-plugin --from-source myorg/repo
gol plugin install my-plugin --from-source myorg/repo --branch feature/new-plugin
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--force` | bool | `false` | Overwrite an existing plugin |
| `--from-source` | string | | Clone git repository and install plugin from `projects/` subdirectory |
| `--branch` | string | the repository's default branch | Git branch or tag to clone. Only used with `--from-source` |
| `--checksum` | string | | Expected SHA-256 of the release asset, as bare hex or `sha256:<hex>`. The install fails if it does not match. |

When `gh` is installed and logged in to github.com, the clone authenticates to
`https://github.com` through `gh`'s credential helper, for that one `git` call
only, so a private repository clones with your `gh` login. Your own git
credential helpers are not used for github.com during that call, so `gh`'s
token is never stored by them. Without a logged-in `gh`, `git` uses your usual
credentials.

---

### `gol plugin update [name]`

Update one or all plugins to their latest version. Without arguments, updates all plugins. The update behavior depends on how the plugin was installed:

- **git**: Pulls the latest changes from the remote repository.
- **release**: Checks for a newer release on GitHub and re-downloads the tarball. A first-party plugin follows the Golem release of the running CLI (the latest release for a non-release build), so after `gol update` it installs the matching plugin; other plugins follow their newest `plugins/<name>/*` release. The plugin's own `golem-plugin-<name>-<os>-<arch>.tar.gz` is selected; see [Asset selection](../../plugins/distribution/#asset-selection). A prebuilt tarball skips `hooks.update`.
- **local**: Compares the version in the source directory and overwrites if newer. Warns if the source path no longer exists.

An update replaces a plugin's code and does not change your decision about whether to run it. A plugin you disabled stays disabled across an update, and the outcome line says so:

```console
$ gol plugin update scan
✓ scan: updated v1.2.0 → v1.3.0 (still disabled — run `gol plugin enable scan` to switch it on)
```

Release updates are verified against the published digest on the same terms as an install, and then against the record of what was installed. The record is keyed on the **release tag and platform**, not on the asset's URL:

- A **new release tag** is expected to have a different asset. It is installed and its asset is recorded.
- The **same release tag and platform** serving a **different asset** is refused, whatever version it claims. That covers different bytes at the recorded URL, and the same release now offering its asset under another name — which can only happen by deleting the asset and uploading another, even when the bytes are identical. A published release asset should never change, so this is either a re-release with rebuilt artifacts or a substituted asset — and since whoever can replace an asset can replace the digest published beside it, the published digest cannot tell the two apart. Nothing is extracted or executed.
- A plugin installed before the record existed has nothing to compare against. The update says so, and records the asset the next time it updates or is reinstalled.
- A record written before the release tag and platform were recorded holds only the asset URL and SHA-256. Its tag is read from the asset URL (`…/releases/download/<tag>/<asset>`) and its platform is taken to be this machine's, so a rename within that release is still refused; the tag and platform are recorded on its next update. `gol plugin info` marks such a tag as inferred.
- A record made for another platform names another platform's asset, so it is not compared; the asset for this platform is installed and recorded, even at an unchanged version, so the check covers it from the next update.

A refusal names the recorded asset and the one now served:

```console
$ gol plugin update scan
✗ scan: release asset changed since it was installed: scan was installed from https://github.com/org/scan/releases/download/plugins/scan/1.2.0/golem-plugin-scan-linux-amd64.tar.gz with sha256 66176daf…, and release plugins/scan/1.2.0 for linux/amd64 now serves https://github.com/org/scan/releases/download/plugins/scan/1.2.0/golem-plugin-aaa-linux-amd64.tar.gz with sha256 9f2c4e0d…. A published release asset should never change: …
```

If you have confirmed the change is a legitimate re-release, accept it for that one plugin:

```console
$ gol plugin update scan --accept-asset-change
✓ scan: installed v1.2.0 → v1.2.0 from a changed release asset (sha256 66176daf1b95ddc05ffdd21b87747106e3d12357dc96a959206ae2c9f218d00d → 9f2c4e0d3b7a61f85c2e9d04a1b6f3c7e8d5a2b90c14f6e7d3a8b5c2e1f09dc1)
```

Both digests are printed in full so they can be compared against a checksum obtained out of band, and both asset URLs are printed as well when the asset was renamed. The accepted asset is installed, even at an unchanged version, and becomes the new record — so the acceptance covers this one change only, and a later change to the same release is refused again. Reinstalling with `gol plugin install <source> --force` also replaces the record.

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--accept-asset-change` | bool | `false` | Accept a release asset that changed since it was installed from the same release tag and platform (different bytes or a different asset URL). Requires a plugin name. |

---

### `gol plugin remove <name>`

Remove an installed plugin.

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--yes` | bool | `false` | Skip confirmation prompt |

---

### `gol plugin info <name>`

Show detailed metadata for an installed plugin including name, version, status, author, source, supported platforms, parent command (if set), and usage examples. For a release install it also shows the recorded asset URL, the SHA-256 of what was installed, and the release tag and platform it was installed for.

The status agrees with `gol plugin list`. A plugin that cannot be loaded is reported rather than refused: the fields that could be read are printed, the status is `invalid` or `inert`, and a `Problem:` line explains why. Asking about a plugin that is not installed at all is still an error.

---

### `gol plugin enable <name>`

Enable a previously disabled plugin. The plugin's commands will be registered on the next Golem invocation.

---

### `gol plugin disable <name>`

Disable a plugin without removing it. The plugin remains installed but its commands are no longer registered.

---

## Examples

```bash
# List installed plugins
gol plugin list
gol plugin list --json

# Install from a local directory
gol plugin install ./my-plugin
gol plugin install /opt/plugins/golem-scan

# Install from a GitHub release (default for remote sources)
gol plugin install myorg/golem-scan
gol plugin install myorg/golem-scan@v1.2.0

# Install from a monorepo subdirectory (from-source)
gol plugin install my-plugin --from-source myorg/repo
gol plugin install my-plugin --from-source myorg/repo --branch feature/new-plugin

# Install with force (overwrite existing)
gol plugin install myorg/golem-scan --force

# Update all plugins
gol plugin update

# Update a specific plugin
gol plugin update golem-scan

# Show plugin details
gol plugin info golem-scan

# Enable/disable a plugin
gol plugin disable golem-scan
gol plugin enable golem-scan

# Remove a plugin
gol plugin remove golem-scan
gol plugin remove golem-scan --yes
```

## Building Plugins

For building plugins, see [`gol build plugin`](../build/#gol-build-plugin-name) in the build CLI reference.

## See Also

- [**Plugins**](../../plugins/) — Overview of how plugins work, concepts, and quick start
- [**Authoring Plugins**](../../plugins/authoring/) — Create plugins with the `plugin.yaml` schema
- [**Distribution**](../../plugins/distribution/) — Build, package, and distribute plugins as tarballs or from source
- [**Plugin Manager**](../../plugins/plugin-manager/) — Interactive TUI for managing installed plugins
- [`gol completion`](../completion/) — Generate shell completion scripts (includes plugin subcommands)
