+++
title = "Installation"
description = "How to install the Golem CLI on your system."
icon = "download"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-10-02T00:00:00+00:00"
draft = false
toc = true
weight = 110
+++

## Prerequisites

Before installing Golem, ensure you have:

- **Docker** — Required for building container images and running Helm chart validation
- **Git** — For version control and version computation
- **[Task](https://taskfile.dev/)** — Required for project builds (`gol build` calls `task` under the hood)
- **[GitHub CLI (`gh`)](https://cli.github.com/) 2.66.0 or later, logged in** — `duplicateguid/golem` is private for now, so releases, plugins and `task bootstrap`'s pinned release download only through an authenticated `gh` (run `gh auth login` once). `gh` also verifies releases: `gol update` refuses any binary `gh attestation verify` cannot vouch for, with one exception while the repository is private (see [Integrity Verification](../../cli-reference/update/#integrity-verification))

### Installing Task

```bash
# Linux
sudo snap install task --classic

# macOS
brew install go-task

# Windows
winget install Task.Task
```

---

## Quick Install (Recommended)

{{< alert context="warning" >}}
No Golem release has been published yet. Until the first one is, these commands
fail with `release not found`: [build from source](#building-from-source)
instead.
{{< /alert >}}

Download the latest release binary using the authenticated GitHub CLI:

```bash
gh auth login   # once; the repository is private for now
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
# Once the repository is public, verify provenance before running it:
#   gh attestation verify gol --repo duplicateguid/golem \
#     --cert-identity https://github.com/duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/main
# Releases cut while it is private carry no attestation, so this step fails for them.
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

## Building from Source

```bash
git clone https://github.com/duplicateguid/golem
cd golem

# One-time: install the pinned release that compiles the CLI. It downloads
# with gh when gh is logged in; with no release to download it builds this
# checkout from source instead.
task bootstrap

# Build the CLI (requires Task and Go)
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
# Replace VERSION with the desired version tag (e.g., 1.0.0)
gh release download VERSION --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/
```

---

## Installing the Toolchain

Golem drives external tools — `task`, `docker`, `syft`, `grype`, `helm`,
`kubectl`, `jq`, `yq`, `gh` and `hauler` — and checks each one
against a supported version range before a command that needs it runs. Golem
**never installs them itself**. Install them however you like, or let the
opt-in [`tools` plugin](/docs/plugins/tools/) install the pinned set (run
`gol tools` on a terminal for an interactive wizard):

```bash
gol plugin install tools && gol tools install
```

A missing or out-of-range tool is reported with a copy-pasteable fix; locally
the command still runs, in CI it fails. See
[Mandatory tool preflight](../../ci-cd/mandatory-tool-preflight/).

---

## Installing the semver Plugin

Commands that resolve a version (build, deploy, publish, validate and
`repo-version`) need the `semver` plugin:

```bash
gol plugin install semver
```

---

## Verifying Installation

```bash
# Check Golem version
gol version

# View available commands
gol --help

# Verify Docker is available
docker --version

# Verify Task is available
task --version

# Check every required tool against its supported version range
gol preflight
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

Proceed to the [Quickstart](../quickstart/) to create your first project.
