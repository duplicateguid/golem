+++
title = "Installation"
description = "How to install the Golem CLI on your system."
icon = "download"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2027-01-02T00:00:00+00:00"
draft = false
toc = true
weight = 110
+++

## Prerequisites

Install these yourself:

- **Docker**: builds projects and images. Podman works through a `docker` command; see
  [Rootless Podman](../../cli-reference/build/#rootless-podman)
- **Git**: versions are computed from your commits
- **[GitHub CLI (`gh`)](https://cli.github.com/) 2.66.0 or later**: Golem downloads its releases and plugins with it.
  Log in once with `gh auth login`

Golem needs a few more tools, such as [Task](https://taskfile.dev/). It can
[install those for you](#installing-the-toolchain) once you have `gol`.

---

## Quick Install (Recommended)

Each release holds a `gol` binary for Linux (x86-64) and `gol.exe` for Windows. There is no macOS binary.

Download the latest release binary using the authenticated GitHub CLI:

```bash
gh auth login   # once
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
# Verify where it was built. Releases up to 1.5.0 carry no attestation and fail here.
gh attestation verify gol --repo duplicateguid/golem \
  --cert-identity https://github.com/duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/main
chmod +x gol
sudo mv gol /usr/local/bin/

# Verify
gol version
```

```powershell
# Windows
gh release download --repo duplicateguid/golem --pattern 'gol.exe' --output gol.exe
Move-Item gol.exe C:\Windows\System32\

# Verify
gol version
```

---

## Installing the Toolchain

Golem runs other tools and checks their versions, but never installs or updates one by itself:

| Tools | Needed for |
|---|---|
| `task`, `syft`, `grype` | Building and scanning. Golem checks their versions before commands that need them |
| `helm`, `kubectl`, `gh`, `hauler` | Only the commands that use them, such as `gol deploy` |
| `jq`, `yq` | Not needed by `gol` itself. The plugin installs them with the rest |

### With the tools plugin

On Linux (x86-64), the [`tools` plugin](../../plugins/tools/) installs all of them in versions that work together:

```bash
gol plugin install tools
gol tools install
```

It asks before it installs, and leaves a tool alone if you already have a version that works. To choose the tools,
run `gol tools` instead.

The tools are installed with [aqua](https://aquaproj.github.io), which the plugin sets up if you do not have it. Golem
does not edit your shell's files, so the output can end with lines for you to add:

```text
One-time setup: golem does not edit shell files. Add these lines to /home/you/.bashrc,
then open a new shell (or run them in this one):
  export PATH=/home/you/.local/share/aquaproj-aqua/bin:"$PATH"
  export AQUA_GLOBAL_CONFIG=/home/you/.config/aquaproj-aqua/aqua.yaml
  export AQUA_POLICY_CONFIG=/home/you/.config/aquaproj-aqua/aqua-policy.yaml
```

Until you do, `gol` does not find the tools.

### Without the plugin

Any copy on your `PATH` works if its version is in the [supported range](../../ci-cd/mandatory-tool-preflight/#supported-versions).
On Windows, this installs Task:

```powershell
winget install Task.Task
```

---

## Installing the semver Plugin

Commands that need a version (build, deploy, publish, validate and `repo-version`) get it from the `semver` plugin:

```bash
gol plugin install semver
```

---

## Verifying Installation

```bash
gol preflight
```

It lists each required tool with its version, and the plugins. For a tool that is missing or too old, it prints the
command that installs it. On your machine a command still runs after such a warning; in CI it fails. See
[Mandatory tool preflight](../../ci-cd/mandatory-tool-preflight/).

This is the output when everything is in place:

```text
─── Versions ─────────────────────────────────────
  golem CLI: 1.19.1
  semver plugin: 1.2.0 (compatible with ^1.0.0)
  ...

─── Required tools ───────────────────────────────
  ✓ task  3.54.0  >=3.40.0  /home/you/.local/share/aquaproj-aqua/bin/task  (in range)
  ✓ syft  1.57.0  >=1.46.0  /home/you/.local/share/aquaproj-aqua/bin/syft  (in range)
  ✓ grype  0.121.2  >=0.115.0  /home/you/.local/share/aquaproj-aqua/bin/grype  (in range)

─── Plugins ──────────────────────────────────────
  ✓ all 1 registered plugin requirements satisfied
```

It does not check Docker. For that, run `docker version`.

---

## Building from Source

This needs Task and Go.

```bash
git clone https://github.com/duplicateguid/golem
cd golem

# One-time: install the pinned release that compiles the CLI. It downloads
# with gh when gh is logged in; with no release to download it builds this
# checkout from source instead.
task bootstrap

# Build the CLI
task build-cli

# The binary is written to artifacts/projects/golem/gol; nothing is installed.
# To install it as the production binary (machine-wide):
task replace-cli

# Verify
gol version
```

---

## Specific Version

```bash
# Replace VERSION with the tag of a release that still exists
gh release download VERSION --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/
```

---

## Updating Golem

The recommended way to update Golem is with the built-in update command:

```bash
gol update
```

This checks GitHub for a newer release, downloads it, and re-launches the CLI automatically. It requires the [GitHub CLI (`gh`)](https://cli.github.com/) to be installed and authenticated. If the binary is installed under a system directory, Golem may use sudo; in non-interactive runs it uses `sudo -n` and fails fast instead of prompting. Run `sudo -v` first to prime credentials, or pass `--no-sudo` / set `use-sudo: false` when your automation manages permissions itself.

`gol update` stays on the major version you are already running. To move to a
new major line, pass `--allow-major` (or `--version <tag>` for one exact
release) once you have read that release's notes.

### Automatic Updates

Automatic update checks are **enabled** by default. To turn them off, set
`auto-update: false` in `<config-dir>/config.yaml` (see
[configuration directory selection](../../configuration/config-yaml/#file-location)):

```yaml
auto-update: false
```

When enabled, Golem checks for updates once every 24 hours before running any command, and never installs a new major version on its own. See [config.yaml Reference](../../configuration/config-yaml/#auto-update-behavior) for details.

---

## Next Steps

Follow the [Quickstart](../quickstart/) to build a first project and run it in a container.
