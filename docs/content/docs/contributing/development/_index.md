+++
title = "Development"
description = "Set up a local development environment for contributing to Golem."
icon = "developer_mode"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-28T00:00:00+00:00"
draft = false
toc = true
weight = 100
+++

This guide covers how to set up a development environment for contributing to the Golem CLI.

## Prerequisites

- **Go** (version 1.25+)
- **[Task](https://taskfile.dev/)** — task runner for build automation
- **Docker** — for container image builds and validation
- **Git** — for version control
- **[GitHub CLI](https://cli.github.com/)** (`gh`) — `task bootstrap` installs the `semver` plugin with it, unless [`GOLEM_SEMVER_SOURCE`](#the-semver-plugin) names a local copy

### Installing Task

```bash
# Linux
sudo snap install task --classic

# macOS
brew install go-task

# Windows
winget install Task.Task
```

## Building the CLI

The CLI compiles itself, so a `gol` binary is needed to build `gol`. That
bootstrap is a **pinned release** installed under your home directory — not
whatever `gol` happens to be on your `PATH`. See
[The bootstrap compiler](#the-bootstrap-compiler) below.

```bash
# Clone the repository
git clone https://github.com/duplicateguid/golem
cd golem

# One-time: install the pinned bootstrap compiler
task bootstrap

# Build the CLI into artifacts/projects/golem/
task build-cli

# Run unit tests
(cd projects/golem && go test ./...)

# View all available tasks
task --list
```

The `build-cli` task:
1. Builds with the host Go toolchain (`--local`) and runs no tests
2. Cross-compiles for Linux (amd64) and Windows (amd64)
3. Writes the binary to `artifacts/projects/golem/gol`

It does **not** install anything. To put your build on your `PATH`, run
`task replace-cli` (as `gol`) or `task build-projects` (also as `gol-dev`).

### The bootstrap compiler

`build-cli` invokes `$GOLEM_BOOTSTRAP`, which defaults to
`${XDG_DATA_HOME:-~/.local/share}/golem/bootstrap/gol`. `task bootstrap`
installs it atomically, then installs the `semver` plugin (see
[The semver plugin](#the-semver-plugin)):

1. It downloads the release pinned by `BOOTSTRAP_VERSION` in `taskfile.yml` from
   `BOOTSTRAP_REPO`, with `gh` when it is logged in to github.com and over
   anonymous HTTPS otherwise. This path is inactive for now:
   the pinned release, `1.0.0`, was never published. No checksum is verified.
2. When there is no such release (any other failure stops the task), it
   builds this checkout with the Go
   version pinned in `mise.toml` (through `mise exec`, or `GOTOOLCHAIN` when
   mise is absent), stamped with the bare `version.yaml` release number so the
   `--released` check below accepts it. `version --json` still reports the
   commit it was built from, so the task refuses to build while
   `projects/golem` has uncommitted changes.

The new binary must answer `version` before it replaces the installed one.

No sudo, and `/usr/bin/gol` is never written. Set `GOLEM_BOOTSTRAP` to use a
compiler at another path.

#### The semver plugin

`build-cli` resolves the version it stamps through the `semver` plugin, so it
fails without one. After installing the compiler (or finding it already
installed), `task bootstrap` runs `repo-version` with it, and when that fails,
runs `gol plugin install semver` and tries again. If it still fails, the task
warns and names the reason; the compiler stays installed. The plugin goes in the
plugin directory of your Golem configuration, as any `gol plugin install` does.

Installing by name downloads the newest major 1 release of
`duplicateguid/golem-plugins` (tags `projects/golem-semver/v1.x.y`), which needs network access and `gh`, installed and
authenticated (`gh auth login`). To use a local copy
instead, set `GOLEM_SEMVER_SOURCE` to the `projects/golem-semver` directory of a
golem-plugins checkout:

```bash
GOLEM_SEMVER_SOURCE=<golem-plugins checkout>/projects/golem-semver task bootstrap
```

The value is passed to `gol plugin install`, so it must be written as a path:
absolute, or starting with `./` or `../`. A relative path without that prefix is not a folder
(see [A bare name never means a folder](/docs/plugins/repos/#a-bare-name-never-means-a-folder)):
`golem-plugins/projects/golem-semver` (three segments) is refused with `invalid source format`,
and a two-segment path such as `sub/golem-semver` is read as the GitHub repo `sub/golem-semver`
and cloned from there.

A local install copies that directory and runs the plugin's build hook, so it
needs `task` and Go. A disabled or broken installed copy is not replaced: enable
it with `gol plugin enable semver`, or reinstall it with
`gol plugin install <source> --force`, using the bootstrap `gol`.

There is **no `PATH` fallback**. If the bootstrap is missing the build fails and
names the recovery command. This is deliberate: `PATH`'s `gol` is a single
name shared by every worktree on a machine and is overwritten by
`task replace-cli`, so building against it means the compiler is "whichever
build installed last" — including an unmerged feature branch, and including one
that changes between two commands of the same verification run.

Two separate properties are checked, by
`.github/scripts/assert-bootstrap-compiler.sh`, which takes a **mandatory** mode:

| Mode | Requires | Used by |
|---|---|---|
| `--designated` | the compiler is an explicitly named path that exists, runs and identifies itself | every build task, including `build-golem-*` |
| `--released` | the above **and** a bare `x.y.z` version | `build-cli` only |

`build-cli` is self-hosting — Golem compiling Golem — so instrument and
specimen are the same code, and only a released compiler breaks that
circularity. The `build-golem-*` plugin tasks compile a *plugin*, so there is
no circularity to break; requiring a release there would reject the compiler CI
deliberately provides (the Golem built from the commit under test, per
[ADR: Golem builds itself]({{< ref "/docs/contributing/adrs/golem-builds-itself" >}})).

The split is by **task kind, not by environment**. CI is not exempt from
designation: the `setup-golem` action exports `GOLEM_BOOTSTRAP` pointing
at that run's own Golem artifact. If you add a workflow job that runs
`gol build projects`, it must designate a compiler the same way — a test
fails if it does not.

There is no default mode, on purpose: a default is how a new call site silently
inherits the wrong property, which is exactly the failure this control had on
its first attempt.

Bumping the bootstrap means changing `BOOTSTRAP_VERSION`. The download is not
checksum-verified yet (there is no published release to pin a digest for); that
returns once releases are published. See
[ADR: Golem builds itself]({{< ref "/docs/contributing/adrs/golem-builds-itself" >}}).

### Replacing the Production Binary

To install your local build as the production `gol` binary:

```bash
task replace-cli
```

### Staging Artifacts

To copy the built binary into the container build context:

```bash
task stage-artifacts
```

## Project Structure

```
golem/
├── projects/golem/          # CLI source code
│   ├── main.go               # Entry point
│   ├── cmd/                  # Cobra command definitions
│   │   ├── root.go           # Root command + global flags
│   │   ├── generate/         # gol generate (wizard + subcommands)
│   │   ├── version.go        # gol version (CLI tool version)
│   │   ├── build.go          # gol build (+ subcommands)
│   │   ├── deploy.go         # gol deploy
│   │   ├── publish.go        # gol publish (+ subcommands)
│   │   ├── validate.go       # gol validate (+ subcommands)
│   │   ├── test/             # gol test (+ chart, charts)
│   │   └── preflight.go      # Central preflight composition (root PersistentPreRunE)
│   ├── tests/                # Integration, golden, and fixture test suites
│   │   ├── integration/      # CLI E2E tests (build tag: integration)
│   │   ├── golden/           # File content comparison tests (build tag: golden)
│   │   └── fixtures/         # Repository templates for test scaffolding
│   └── internal/
│       ├── artifactmanifest/ # Record of what a build placed in its artifact directory
│       ├── builder/          # Docker build/push, Helm build, SBOM
│       ├── config/           # config.yaml management (XDG dir on Linux, ~/.golem elsewhere, explicit overrides)
│       ├── generators/       # gol generate wizard (presets, TUI, code gen) + read-only RenderPlan API
│       ├── layout/           # The .golem.yaml file: source directory names, scan exclusions and CI stats settings
│       ├── scanpaths/        # Paths a security scan of the repository skips
│       ├── semverplugin/     # client of the semver plugin's `repo-version`
│       ├── taskrunner/       # Task command execution
│       ├── validate/         # Helm validation, Grype security scanning
│       └── version/          # Git-height/tag helpers consumed by the semver plugin client
├── images/               # Container image definitions
│   ├── golem-helm-build/           # Helm chart validation and packaging
│   ├── golem-runner/        # CI runner with Golem pre-installed
│   └── golem-semgrep/       # Semgrep security scanner
├── docs/                     # This documentation site (Hugo + arcane-docs theme)
├── tasks/                    # Shared taskfile includes
│   ├── go.yml                # Go build/test tasks
│   └── integration.yml      # Integration & golden test tasks
├── taskfile.yml              # Root taskfile
└── version.yaml              # Project version
```

## Container Image Builds

The `gol build images` and `gol deploy images` commands discover Dockerfiles recursively under the `images/` directory. The image name is derived from the relative directory path between `images/` and the `Dockerfile`:

```
images/
├── golem-helm-build/Dockerfile          → image: golem-helm-build
├── team/base/go/Dockerfile              → image: team/base/go
└── team/base/java/17/Dockerfile         → image: team/base/java/17
```

To build a specific image, pass its path-based name:

```bash
gol build images team/base/go
```

Tags and registry pushes use the full path, e.g. `registry.com/team/base/go:1.0.0`.

### Artifact Staging

`gol generate` generates per-image staging tasks that copy project artifacts into each container's build context. To declare which projects a container depends on, add a `LABEL golem.depends-on` directive to the Dockerfile:

```dockerfile
FROM golang:1.22 AS builder
LABEL golem.depends-on="api, worker"
# ...
```

The label value is a comma-separated list of project names (case-insensitive, quotes optional). This generates `stage-artifacts-<sanitized-name>` tasks where slashes in the image path become dashes (e.g. `team/base/go` → `stage-artifacts-team-base-go`). Each task copies matching directories from `artifacts/projects/` into the container build context — for the example above, `artifacts/projects/api/` and `artifacts/projects/worker/`.

When no `golem.depends-on` label is present, a no-op `stage-artifacts` stub is generated and no project dependencies are assumed.

## Development Workflow

1. Make changes in `projects/golem/`
2. Build and test: `task build-cli`
3. Test your changes: `./artifacts/projects/golem/gol <command>`
4. Run the unit tests: `go test ./...` in `projects/golem/`
5. Run integration tests: `task integration:local` (see [Testing](testing/) for details)
6. Before claiming a commit is validated: `task verify-artifact`
7. Open a pull request against `main`

Steps 2, 4 and 5 must pass before you open or update the pull request. What runs
on it afterwards is described in [Golem's Own CI](../golem-own-ci/#pull-request-checks).

Step 3 runs the artifact directly rather than an installed name. Installed names
(`gol`, `gol-dev`) are shared by every worktree on the machine, so what
they point at is whichever build installed last — not necessarily yours.
`task integration:local` runs the artifact for the same reason.

Step 6 is what turns "two commands exited 0" into a statement about a commit.
`task verify-artifact` uses jq to read the `commit` from the artifact's
`version --json` response. It requires at least eight hexadecimal characters
matching the full current `HEAD` and a clean working tree; a stale artifact
passes every other check in this list. The same check applies to stable
releases and prereleases, without depending on a `.h<sha>` version suffix.
Missing or unusable metadata fails explicitly. This checks self-reported
metadata and the current tree, not the tree's state at build time.

### Useful Tasks

| Task | Description |
|------|-------------|
| `task bootstrap` | Install the compiler for the CLI and the `semver` plugin (one-time) |
| `task build-cli` | Build the CLI into `artifacts/projects/golem/` |
| `task verify-artifact` | Prove the built binary came from `HEAD` on a clean tree |
| `task replace-cli` | Install built binary as `gol` (replaces PATH version, machine-wide) |
| `task dev` | `build-cli` + `replace-cli`. Not a validation command — see the note below |
| `task build` / `task build-projects` | Full project build pipeline (also installs `gol-dev`) |
| `task stage-artifacts` | Copy binary into container build context |
| `task ve` | Display all build variables |
| `task integration:local` | Run integration + golden tests locally (Linux) |
| `task integration:local-cover` | Integration tests with binary coverage collection |
| `task integration:run` | Run integration tests in Docker (CI-like, any OS) |
| `task integration:update-golden` | Regenerate golden test baselines |

{{< alert context="warning" >}}
`task dev` and `task replace-cli` overwrite `/usr/bin/gol`, which every
worktree and every concurrent session on the machine shares. Use them when you
want your build on your `PATH`; do not use them to validate a change. Validation
is `task build-cli` then `task integration:local`, neither of which reads or
writes an installed binary.
{{< /alert >}}

For a detailed guide on writing and running integration and golden tests, see the [Testing](testing/) page.

## Getting Help

- Run `gol --help` for CLI command documentation
- Run `gol <command> --help` for specific command help
- Run `task --list` to see all available tasks
- Check [GitHub Issues](https://github.com/duplicateguid/golem/issues) for known issues
