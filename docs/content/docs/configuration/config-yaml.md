+++
title = "config.yaml Reference"
description = "Full reference for the Golem CLI configuration file."
icon = "settings"
date = "2026-03-05T00:00:00+00:00"
lastmod = "2026-12-26T00:00:00+00:00"
draft = false
toc = true
weight = 320
+++

The Golem CLI stores its settings in a YAML configuration file. On Linux that is
`$XDG_CONFIG_HOME/golem/config.yaml` (normally `~/.config/golem/config.yaml`);
on macOS and Windows it is `~/.golem/config.yaml`. The full precedence is
described under [File Location](#file-location). Until a command writes it,
there is no file and Golem runs on the default values.

## File Location

Directory selection uses this precedence; explicit selections do not fall back:

```
<dir>/config.yaml                       # --config <dir> — any platform
$GOLEM_CONFIG_DIR/config.yaml          # explicit environment variable
$XDG_CONFIG_HOME/golem/config.yaml     # Linux, when XDG_CONFIG_HOME is absolute
~/.config/golem/config.yaml            # Linux otherwise
~/.golem/config.yaml                   # macOS / Windows
```

A relative `XDG_CONFIG_HOME` is ignored, as the XDG Base Directory
specification requires. `/etc/golem` is **never** selected by default; the reasons
are recorded in the
[per-user configuration directory ADR](../../contributing/adrs/per-user-config-directory/).
You can use `/etc/golem`, or any other directory, by naming it explicitly:

```bash
gol --config /path/to/dir cluster show     # flag
GOLEM_CONFIG_DIR=/path/to/dir gol cluster show   # environment variable
```

An explicitly chosen directory is always used verbatim and is never redirected.

Golem creates the config directory only when a command has something to write
there. Commands that only report (`--help`, `help`, `version`, `completion`,
shell tab completion, `preflight`, `ci detect`, `config remote list` and `show`,
`deploy profiles`, `plugin list` and `info`, a command group run without a
subcommand, and any `--plan` or `--dry-run` preview) create neither the config
directory nor `config.yaml`, and run no auto-update check. A successful preflight
writes its `preflight-ok` stamp only into a directory that already exists. If the default directory
cannot be created, or exists but cannot be read (for example an unwritable
`XDG_CONFIG_HOME`, or a root-owned `0700` directory seen by another user), Golem falls
back to `~/.config/golem`; if that fails too it warns that configuration will
not be saved, naming `--config` and `GOLEM_CONFIG_DIR`. If the directory in use turns out to be
read-only, Golem prints a warning explaining that changes cannot be saved.

**Root runs:** `sudo golem` resolves the directory for root, so it uses root's
own XDG directory rather than yours. To share one configuration across
`sudo` and normal runs, select it explicitly: pass `--config`, or use
`sudo -E` only together with `GOLEM_CONFIG_DIR`. Avoid bare `sudo -E golem`:
`-E` keeps your `HOME`/`XDG_CONFIG_HOME`, so root would write root-owned files
into your `~/.config/golem`. Run with `-v` to log which directory is in use.

**Permissions:** the per-user directory is created `0700`; an explicitly
selected `/etc/golem` is created `0755` so other users can read it. When
`config.yaml` holds secrets (a cluster `password` or an S3 `secret-key`,
written when `secret-tool` is unavailable) Golem restricts the file to `0600`.

## Schema

```yaml
active-cluster: ""
auto-update: true
show-task-output: false
always-show-timeline: false
save-stats: true
docker-network-host: true
use-sudo: true
ai-model: claude-sonnet-4.6
completion-file: ""
last-update-check: ""
active-cluster: ""

preflight:
  cacheTTL: 24h
  failOnDrift: false

scan:
  exclude:
    - .git
    - artifacts/sboms
    - artifacts/sarif
    - artifacts/logs

clusters:
  <cluster-name>:
    registries:
      - <registry-url>
    kube-context: <kubectl-context-name>

registries:
  pull: <docker-registry-host>
  push: <docker-registry-host>

remotes:
  helm:
    <name>:
      url: <helm-repo-url>
  docker:
    <name>:
      url: <docker-registry-host>
```

## Fields

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `active-cluster` | string | _(empty)_ | Name of the active cluster. Used as the default for `--cluster` in `deploy` and `test` commands. Must reference a cluster defined in the `clusters` map, if set. Commands fail with a clear error if neither `--cluster` nor `active-cluster` is provided. |
| `auto-update` | bool | `true` | Enable automatic CLI self-update checks before every command. Golem checks for a newer release once every 24 hours and installs it, but never crosses a major version boundary on its own — see [Auto-Update Behavior](#auto-update-behavior). Set to `false` to check only when you run `gol update`. |
| `show-task-output` | bool | `false` | Show subprocess output after successful task completion. Output is always shown on failure regardless. |
| `always-show-timeline` | bool | `false` | Always print the [timeline chart](../../cli-reference/build/#timeline-chart) at the end of `build` and `deploy`, without needing to pass `--timeline`. Has no effect when the terminal is not a TTY. |
| `save-stats` | bool | `true` | Save how long each `build`, `deploy` and `test` took and how it ended, and what each security scan found. See [Saved Times](#saved-times) and [Saved Scans](#saved-scans). |
| `docker-network-host` | bool | `true` | Pass `--network=host` to `docker build` so that `RUN` steps share the host network stack. This fixes package-restore timeouts in WSL2 environments where Docker's default bridge network cannot reach internal registries (e.g. Artifactory for NuGet/Maven). Set to `false` if host networking causes issues on your network. |
| `use-sudo` | bool | `true` | Allow Golem to invoke `sudo` for local privileged operations such as installing registry CA certificates or updating files under system directories. In non-interactive runs, Golem uses `sudo -n` and fails fast instead of waiting for a password prompt. Set to `false` or pass `--no-sudo` to run commands without sudo and manage privileges yourself. |
| `ai-model` | string | `claude-sonnet-4.6` | AI model used by [`gol explain`](../../cli-reference/explain/). Any model supported by the GitHub Copilot CLI can be specified. |
| `completion-file` | string | `<config-dir>/gol.completion` | Path where shell completion is written after an update and by the repository's install task. A leading `~/` means your home directory. Defaults to `gol.completion` inside the config directory (see File Location above; `~/.config/golem` by default on Linux). The file is regenerated from the completion command's stdout only, and is left untouched if that output is not a valid bash completion script. If the path is a symlink, the link is preserved and its target is updated. |
| `last-update-check` | string | _(empty)_ | RFC 3339 timestamp of the last update check. Managed automatically by the CLI — do not edit manually. |
| `preflight.cacheTTL` | duration | `24h` | How long a successful preflight result is cached before the checks run again. A cached result is reused only for a command whose required tools that run actually verified, under a policy at least as strict — see [Caching](../../ci-cd/mandatory-tool-preflight/#caching). Accepts a Go duration string (e.g. `1h`, `30m`, `24h`). Invalid or non-positive values fall back to `24h`. |
| `preflight.failOnDrift` | bool | `false` | Whether a drifted workspace (Golem-managed files that differ from what the current CLI version would generate) fails the command with a non-zero exit. By default the drift check is report-only: it nags on local runs and prints a non-fatal warning in CI. Set to `true` (or pass `--fail-on-drift`) to turn drift into a hard gate. Reconcile with `gol update workspace`. |
| `scan.exclude` | list of strings | `.git`, `artifacts/sboms`, `artifacts/sarif`, `artifacts/logs` | Paths that security scans skip in every repository scanned on this machine. Requires `gol` 1.16.0. See [Scan Exclusions](#scan-exclusions). |
| `clusters` | map | _(see below)_ | Map of cluster names to their configuration. See [Cluster Configuration](../cluster-config/) for details. |
| `registries` | map | _(none)_ | Docker registry hosts used by `build` and `publish`. See [Build & Publish Registries](#build--publish-registries) below. |
| `remotes` | map | _(none)_ | Map of remote Helm repositories and Docker registries, organized by type. See [Remote Registries](#remote-registries) below. |

## Saved Times

`gol build`, `gol deploy` and `gol test` save how long each run and its steps took,
and whether they passed. The live tree uses this to show a percentage and the time left.
Each repository has one file in the `stats` folder of the config directory, and each run
adds one line to it. [Stats Files](../stats-files/) describes the format.

- Clones of the same repository share one file, because it is named after the `origin` remote. A repository without a remote is named after its directory.
- An estimate is the median of the last five times that a step passed with the same projects, images or charts. A cold cache can still make it wrong.
- Command output, error messages, arguments and file contents are never saved, and nothing leaves your machine.
- Runs in CI are not saved.

The [`stats` plugin](../../plugins/stats/) shows what was saved.

Set `save-stats: false` to turn this off. `gol stats --clear` deletes the saved times and the
[saved scans](#saved-scans) of the repository. To delete the saved times alone, delete the
files in `stats`.

## Scan Exclusions

`scan.exclude` names paths that the repository SBOM and the folder scan of
`gol validate security` skip. It starts out with git's data and the reports Golem writes about
the code:

```yaml
scan:
  exclude:
    - .git
    - artifacts/sboms
    - artifacts/sarif
    - artifacts/logs
```

Until the key is in the file, on a new installation or with an existing `config.yaml` that
lacks it, the default applies anyway. Golem adds the key with this
default when it next saves `config.yaml`, for example when [`gol config edit`](#editing-the-config-file)
creates the file, when you add or remove a [remote](#remote-registries), or when it records an
[update check](#auto-update-behavior).

**Your list replaces the default.** Keep the four entries above and add yours to them:

```yaml
scan:
  exclude:
    - .git
    - artifacts/sboms
    - artifacts/sarif
    - artifacts/logs
    - third_party/samples
```

- Removing one of the four puts that path back in the scan.
- `exclude: []` leaves only [what Golem always computes](../../cli-reference/build/#what-a-repository-scan-skips)
  and the repository's own list.
- A key with no value, or a value that is not a list, is reported as an error and the default
  applies.
- An entry follows the rules of [the list in `.golem.yaml`](../golem-yaml/#scan-exclusions): one
  literal path relative to the root of whichever repository is scanned. An invalid entry,
  including one that YAML does not read as text (quote a name such as `"2024"`), is reported as
  an error and left out. Neither mistake fails the scan.

An entry you add hides findings only where this `config.yaml` is used, not on other machines
or in CI. To skip a path everywhere, put it in the repository's
[`.golem.yaml`](../golem-yaml/#scan-exclusions). Scans therefore tell you when your list is
why something was skipped: `gol build sbom` and the folder scan name each such path, and the
folder scan's [SARIF report counts them](../../cli-reference/validate/#scan-provenance-in-every-sarif-report).

## Saved Scans

`gol validate` and `gol validate security` save what each security scan found: the advisories,
their severity, and the packages they are in. Each repository has one file in the `scans` folder
of the config directory, named as in the `stats` folder, and each scan adds one line to it.
[Scan Files](../scan-files/) describes the format.

Nothing leaves your machine, and scans in CI are not saved, unless
[`--record-dir`](../../cli-reference/validate/#the-saved-record) names a directory.
`save-stats: false` turns this off too. To delete the saved scans, run `gol stats --clear`,
which also deletes the saved times, or delete the files.

## Example Configuration

```yaml
active-cluster: staging
auto-update: false
show-task-output: false
always-show-timeline: false
save-stats: true
docker-network-host: true
use-sudo: true
ai-model: claude-sonnet-4.6
completion-file: ~/.config/golem/gol.completion

preflight:
  cacheTTL: 24h       # how long the preflight-ok stamp stays valid for the scope it recorded
  failOnDrift: false  # true (or --fail-on-drift) => drift fails the command instead of just nagging

clusters:
  staging:
    registries:
      - registry.example.com
    kube-context: staging-context

# Nothing below is configured by default.
registries:
  pull: registry.example.com
  push: registry.example.com

remotes:
  helm:
    internal:
      url: https://helm.example.com
  docker:
    internal:
      url: registry.example.com
```

## Managing the Active Cluster

Use `gol cluster`, from the [cluster plugin](../../plugins/cluster/), to view or change the active cluster:

```bash
# Show the active cluster's full configuration
gol cluster show

# Switch the active cluster (key must exist in the clusters map)
# Also switches the kubectl context
gol cluster switch staging

# Attempting to switch to an undefined cluster shows valid options
gol cluster switch nonexistent
# Error: cluster "nonexistent" is not defined in config — valid clusters: prod, staging
```

## Auto-Update Behavior

Auto-update is **enabled** by default. Set `auto-update: false` in this file to
turn it off; the CLI then updates only when you run
[`gol update`](../../cli-reference/update/).

When auto-update is enabled, Golem checks for a newer GitHub release once every 24 hours (controlled by the `last-update-check` timestamp). If a newer version is found, the binary is downloaded and the CLI re-launches automatically.

### Major versions are never crossed automatically

An update is only ever applied **within the major version you are already
running**. While you are on 1.x, no automatic check installs a 2.x release, even
once 2.x is the latest release on GitHub — Golem prints a one-line notice that
the new major exists and keeps installing 1.x fixes instead. `gol update`
behaves the same way. `gol update --latest-prerelease` also stops at the
boundary, but it has no older line to fall back to, so it fails with an error
naming the flags below rather than installing anything.

Moving up a major line is always something you ask for:

```bash
gol update --allow-major     # upgrade to the newest major line
gol update --version 2.0.0   # install one exact release
```

This is deliberate: GitHub's "latest release" is a single global pointer with no
per-major channel, so without this cap publishing a new major would pull every
installation onto it during an unrelated command.

All GitHub interaction is delegated to the [`gh` CLI](https://cli.github.com/), so private-repo authentication is handled transparently.

## Sudo Behavior

When `use-sudo: true`, Golem may invoke `sudo` for local privileged operations. If stdin is not a TTY, it runs `sudo -n` so CI jobs and background agents fail fast with an actionable error instead of blocking on a password prompt. For automated deploys, run `sudo -v` before invoking Golem to prime the sudo credential cache, or set `use-sudo: false` / pass `--no-sudo` and handle permissions outside Golem.

## When the Config File Cannot Be Read

Auto-creation applies **only** to a config file Golem can read. If `config.yaml` exists but cannot be parsed — a YAML syntax error, a truncated file, a document that is not a mapping — Golem refuses to run:

```console
$ gol version
gol: config file /home/you/.golem/config.yaml could not be read: While parsing config: yaml: line 4: could not find expected ':'
gol: refusing to continue — the file has not been modified. Fix it, or move it aside to start from defaults.
$ echo $?
1
```

Your file is left exactly as it was. Fix the reported line, or move the file aside to start again from defaults.

This applies to every command, including `gol version` and `gol plugin list`: the config is loaded during startup, before any command runs. An **absent** file is not an error: Golem runs on the defaults, and the first command that writes the config creates it.

## Concurrent Writes

Golem and the `cluster` plugin take an exclusive lock on `config.yaml.lock`,
beside the file, while they change it, so neither loses what the other saved.
The lock file is left in place. When the lock cannot be taken within 30
seconds, nothing is written. A change the command was asked to make (`config
remote add` or `remove`, `config edit`) then fails the command; the update-check
timestamp and a moved completion-file path are just not recorded, which is logged
at debug level (`-v`). The file is replaced atomically, keeps its
mode (and is restricted to `0600` when it holds a secret), and a symlinked
`config.yaml` stays a symlink. Replacing the file needs write permission on its
directory as well as on the file, and a read-only file is not overwritten.

## Editing the Config File

You can open the config file in your preferred editor with:

```bash
gol config edit
```

A missing file is created with the default values first. The editor is chosen from the `$EDITOR` environment variable. If `$EDITOR` is not set, Golem defaults to `vi` (or `notepad` on Windows).

```bash
# Use a specific editor for one invocation
EDITOR=nano gol config edit
```

## Build & Publish Registries

The `registries` section configures the Docker registry hosts used by the
`build` and `publish` commands. These are distinct from the named
[`remotes.docker`](#remote-registries) entries and are addressed by role
(pull vs. push) rather than by name:

```yaml
registries:
  pull: <docker-registry-host>   # where `gol build <language>` pulls build images from
  push: <docker-registry-host>   # default target for `gol publish images`
```

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `registries.pull` | string | _(unset)_ | Registry host swapped into the fully-qualified default build images used by `build` subcommands (`go`, `java`, `python`, `dotnet`, `blood`, `pnpm`, `charts`) and Helm chart validation. Only the **host** changes. When set, it also takes precedence over a locally built `localhost/` copy of a default image. See [Build image registry](../../cli-reference/build/#build-image-registry). |
| `registries.push` | string | _(unset)_ | Registry that `publish images` pushes to when neither `--registry` nor `--cluster` is supplied. The flags take precedence. With none of the three, the command fails. |

For example, to mirror build images through your own registry and publish to GitHub Container
Registry:

```yaml
registries:
  pull: mirror.example.com
  push: ghcr.io/your-org
```

## Remote Registries

The `remotes` section stores Helm chart repositories and Docker container registries, organized by type:

```yaml
remotes:
  helm:
    <name>:
      url: <helm-repo-url>
  docker:
    <name>:
      url: <docker-registry-host>
```

When you run `gol deploy chart my-app --repo internal`, the CLI resolves both `remotes.helm.internal` (for the chart source) and `remotes.docker.internal` (to set `global.registry`) by the shared name.

No remotes are configured by default.

### Managing Remotes

Use [`gol config remote`](../../cli-reference/config-remote/) to add, list, show, or remove remotes:

```bash
gol config remote add            # Interactive wizard
gol config remote list           # Show all remotes
gol config remote show helm internal
gol config remote remove docker staging
```

## Schema Validation

Golem validates the configuration on every CLI invocation. If the config file contains structural issues, warnings are printed for each problem. Validation checks include:

- Every cluster must have a `kube-context`.
- The `active-cluster` value, if set, must reference a cluster name defined in the `clusters` map.

Keys that Golem does not recognise are ignored.

## See Also

- [Cluster Configuration](../cluster-config/) — Detailed cluster configuration reference
- [`gol config remote`](../../cli-reference/config-remote/) — Manage remote Helm and Docker registries
- [`gol update`](../../cli-reference/update/) — On-demand CLI update command
