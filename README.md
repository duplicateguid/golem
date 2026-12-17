[![gol ci](https://github.com/duplicateguid/golem/actions/workflows/ci.yaml/badge.svg)](https://github.com/duplicateguid/golem/actions/workflows/ci.yaml)
[![Deploy Documentation site to GitHub Pages](https://github.com/duplicateguid/golem/actions/workflows/documentation.yaml/badge.svg)](https://github.com/duplicateguid/golem/actions/workflows/documentation.yaml)

<p align="center">
  <img src="docs/static/images/golem-builder.webp" alt="A stone golem holding a glowing cube above the word Golem" width="600">
</p>

# Golem

Golem is a **convention-based build orchestrator** that automates CI/CD pipelines using containerized tools. It auto-detects your project structure and provides commands to build, validate, publish, and deploy your software — ensuring consistency between local development and CI environments.

No container registries, Helm remotes or clusters are configured by default. Add your own with
`gol cluster add` (after `gol plugin install cluster`) and `gol config remote add`, or edit
`config.yaml`; see the
[configuration reference](docs/content/docs/configuration/config-yaml.md). The default build images
(`ghcr.io/duplicateguid/golem/build-*`) are not published yet, so pass `--build-image` until they are.

## Installation

The repository is private for now: every download below goes through an
authenticated [GitHub CLI](https://cli.github.com/) (`gh auth login` once).

### From a release

No release has been published yet, so this fails with `release not found`
until the first one is; [build from source](#building-from-source) until then.

```bash
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/

gol version
```

### Building from Source

```bash
git clone https://github.com/duplicateguid/golem
cd golem

# One-time: install the compiler for the CLI. It downloads the pinned release
# with gh when gh is logged in; when there is no such release it builds this
# checkout from source. Without gh, a private repository answers the anonymous
# download with 404, which is also treated as "no release" and builds from source.
task bootstrap

task build-cli
# Binary written to artifacts/projects/golem/gol

# Or install it as the production binary:
task replace-cli
```

## CLI Commands

| Command | Description |
|---------|-------------|
| `gol generate` | Interactive wizard — scans repo, then generates CI workflows, taskfiles, docs, and `.gitignore` (preset picker + `golem:keep` selection) |
| `gol generate all [--update]` | Non-interactive batch: run every applicable generator in one pass (for scripts/CI); `--update` refreshes existing generated files |
| `gol generate <taskfile\|sonar\|gitignore\|docs\|ci\|docs-workflow> [--update]` | Run a single generator non-interactively |
| `gol build` | Build projects, container images, and Helm charts |
| `gol build projects <name...>` | Build one or more projects (no args = all) |
| `gol build images <name...>` | Build container images (no args = all) |
| `gol build charts` | Lint and package all Helm charts |
| `gol build --plan` | Preview which build steps run a built-in default vs an overriding task, without building (`--dry-run` is an alias). Take ownership of a step with `gol eject task` — see [Customizing managed files](#customizing-managed-files-gol-eject) |
| `gol eject task [step]` | Take ownership of a Golem-managed taskfile step, migrating/seeding it into an overridable `golem-tasks.yaml` (no arg lists steps; `--force`/`--yes`) |
| `gol eject workflow [name]` | Take ownership of a generated GitHub Actions workflow in place via a `# golem:keep` marker so `generate`/`update` stop managing it (no arg lists workflows) |
| `gol validate charts` | Validate Helm charts via containerized linting |
| `gol validate security` | Run Grype security scans |
| `gol publish` | Publish container images to registries. `--plan` (alias `--dry-run`) previews which steps run a built-in default vs an overriding task, without executing. Take ownership of a step with `gol eject task` — see [Customizing managed files](#customizing-managed-files-gol-eject) |
| `gol publish images` | Push container images to a registry |
| `gol deploy` | Build, push, and install to a target cluster |
| `gol deploy s3-assets` | Sync S3 assets to a cluster (directory sync) |
| `gol config edit` | Open config file in your preferred editor |
| `gol cluster add` | Add a cluster: a name, a kubectl context and optional registries ([cluster plugin](docs/content/docs/plugins/cluster.md)) |
| `gol cluster delete <name>` | Remove a cluster entry (cluster plugin) |
| `gol cluster show [name]` | Show a cluster's configuration (cluster plugin) |
| `gol cluster status [name]` | Check that active-cluster and the kubectl context agree (`--json`) (cluster plugin) |
| `gol cluster switch <name>` | Set the active cluster and switch the kubectl context (cluster plugin) |
| `gol version` | Display CLI tool version |

> **Version resolution lives in mintaka.** Repository version computation is done by the external
> [`mintaka`](https://github.com/duplicateguid/mintaka) CLI; `gol repo-version` forwards to
> `mintaka repo-version`. Golem also calls it for its own build and publish pipeline.

### Global Flags

| Flag | Description |
|------|-------------|
| `--verbose` / `-v` | Enable debug logging (includes exact shell commands being executed) |
| `--prerelease-name <name>` | Force prerelease identifier (e.g. `alpha`, `pr42`) |

## Customizing managed files (`gol eject`)

Golem generates and keeps managing taskfile steps and GitHub Actions workflows.
When you need to customize one, **eject** it to take ownership while keeping the
`gol <command>` entrypoint working. `eject` is a **core** subcommand (native,
in-process — not a plugin), so tab-completion of the valid step / workflow names
works out of the box. It has two subcommands:

- **`gol eject task <step>`** — migrates or seeds a managed taskfile step into
  a single user-owned override taskfile, **`golem-tasks.yaml`**, wired into the
  root `taskfile.yml` with `flatten: true` so the override wins by its bare name.
  A step already customized in the root taskfile is **migrated** verbatim
  (comments and task-local `vars:` preserved); an untouched step is **seeded**
  with the rendered default under a `Managed by golem` banner. Ownership is
  per-step: run with no argument to list the steps Golem manages (`default`,
  `build-<project>`, `build-projects`, `install-charts`, `test-charts`,
  `stage-artifacts`, `stage-artifacts-<container>`, `clean-project`,
  `clean-projects`).
- **`gol eject workflow <name>`** — writes a generated workflow (e.g.
  `ci.yaml`, `documentation.yaml`) into `.github/workflows/` when absent and
  stamps it with the file-level **`# golem:keep`** marker to take ownership.

**Ownership signals.** An ejected task is owned by its presence in
`golem-tasks.yaml` (under the `Managed by golem` banner); an ejected workflow
is owned by its `# golem:keep` marker. **Both are honored by `generate` and by
`update workspace` drift** — owned files are skipped, never regenerated or
flagged, so your customizations are safe. To hand a file back to Golem, remove
it from `golem-tasks.yaml` (or delete the `# golem:keep` line) and re-run
`gol generate`.

**Conflicts & flags.** The operation is additive and idempotent. If a task step
already exists in **both** the root taskfile and `golem-tasks.yaml` (a
collision), eject **aborts and writes nothing**; re-run with `--force` to
re-seed the fresh default. A destructive `--force` prompts for confirmation
first; pass `--yes` to skip the prompt for CI, or it **fails closed** with no
terminal attached.

> Pipeline commands (`build`/`validate`/`deploy`/`publish`) only preview via `--plan`;
> `gol eject task` is how you take ownership of a step. See the
> [`gol eject` reference](docs/content/docs/cli-reference/eject.md) for full details.


## Convention-Based Detection

`gol generate` automatically detects your project structure:

| Directory/File | Detected Component | Actions Generated |
|----------------|-------------------|-------------------|
| `charts/` | Helm charts | Lint, validate, package, deploy |
| `containers/` | Docker images | Build, scan, push |
| `projects/` with `go.mod` | Go project | Build, test |
| `projects/` with `*.csproj` | .NET project | Build, test, pack |
| `projects/` with `package.json` | Node.js project | Install, build, test |

## Directory Structure

```
your-repo/
├── charts/          # Helm charts
├── containers/      # Dockerfiles for container images
├── projects/        # Go, .NET, Node.js projects
├── artifacts/       # Generated build outputs
│   ├── charts/      # Packaged Helm charts (.tgz)
│   ├── sboms/       # Software Bill of Materials
│   ├── sarif/       # Security scan results
│   └── go/          # Go binaries
├── version.yaml     # Version configuration
├── taskfile.yml     # Build task definitions
└── .github/
    └── workflows/   # Generated CI workflows
```

## Build

```bash
# Build everything
task build

# Build just the CLI and run the unit tests in the build container
task build-cli

# Run the integration and golden tests against that build
task integration:local

# View available tasks
task --list
```

## Release Lifecycle

Golem uses `version.yaml` to drive versioning. The `VERSION_TAG` and `IS_RELEASE` environment variables are the source of truth for all build and publish steps.

| Step | Action | Example Version |
|------|--------|-----------------|
| **Development** | Set `name: dev` in `version.yaml` | `2.4.2-dev.41.hae3f1b2c` |
| **Release candidate** | Set `name: rc1` in `version.yaml` | `2.4.2-rc1.42.h5c8d9e1f` |
| **Release** | Remove `name` from `version.yaml` | `2.4.2` |
| **Next cycle** | Bump version, add `name: dev` | `2.4.3-dev.1.h...` |

These examples use the platform's eight-character SHA convention.
repository versions are passed through from Mintaka; the pinned release does
not yet guarantee that width. See the [SHA width limitation](docs/content/docs/configuration/versioning.md#sha-width-limitation).

### version.yaml

```yaml
# Release: produces 2.4.2, IS_RELEASE=true
major: 2
minor: 4
patch: 2

# Prerelease: produces 2.4.2-rc1.<height>.h<sha>, IS_RELEASE=false
# name: rc1
```

**Precedence:** `version.yaml` `name` field > `--prerelease-name` flag > clean release.

## Documentation

Full documentation is available in the `docs/` directory. To run locally:

```bash
cd docs
hugo server -D
```

## CI/CD Integration

Run `gol generate` (interactive wizard) or `gol generate all` (non-interactive) to generate CI
workflows and taskfiles. On GitHub the generated `ci.yaml` calls Golem's reusable workflow
`duplicateguid/golem/.github/workflows/golem-ci.yaml@v1`; while the Golem repositories are
private, the consuming repository needs a `GOLEM_TOKEN` secret that can read them, and
`duplicateguid/golem` must allow Actions access from repositories owned by the user (Settings →
Actions → General → Access); only repositories with the same owner can call the workflows. The `v1` tag
exists only once the first release is cut. See the
[Single-Entry CI Contract](docs/content/docs/ci-cd/single-entry-ci.md).

## Contributing

```bash
git clone https://github.com/duplicateguid/golem
cd golem
task bootstrap          # one-time: install the CLI compiler (pinned release, else from source)

task build-cli          # build the CLI (runs no tests)
(cd projects/golem && go test ./...)  # run the unit tests
task integration:local  # run the integration and golden tests against that build
```

All three commands must pass before you open or update a pull request. Open pull requests
against `main`. See the [development guide](docs/content/docs/development/_index.md) for setup
details and the [testing guide](docs/content/docs/development/testing.md) for how to write tests.
