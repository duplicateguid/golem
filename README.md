[![gol ci](https://github.com/duplicateguid/golem/actions/workflows/ci.yaml/badge.svg)](https://github.com/duplicateguid/golem/actions/workflows/ci.yaml)
[![Deploy Documentation site to GitHub Pages](https://github.com/duplicateguid/golem/actions/workflows/documentation.yaml/badge.svg)](https://github.com/duplicateguid/golem/actions/workflows/documentation.yaml)

<p align="center">
  <a href="https://github.com/duplicateguid/golem/tree/golem-stats"><img src="https://github.com/duplicateguid/golem/raw/golem-stats/stats.svg" alt="Builds of golem in the last 30 days"></a>
</p>

<p align="center">
  <img src="docs/static/images/golem-builder.webp" alt="A stone golem holding a glowing cube above the word Golem" width="300">
</p>

# Golem

Golem is a **convention-based build orchestrator**. It detects what is in your repository from
where files are, then builds, validates, publishes and deploys it with containerized tools, the
same way on your machine and in CI.

https://github.com/user-attachments/assets/8c2d0f34-1343-457f-989a-aef73df81ab7

This repository holds two things:

- **The `gol` CLI**, which builds Go, Java, .NET, Blood, Python and Node.js projects, container images and
  Helm charts, and generates the taskfile and CI workflows that run it.
- **Reusable GitHub Actions workflows and actions** that other repositories call for their CI.

## Contents

- [Installation](#installation)
- [Quick start](#quick-start)
- [Using Golem in GitHub Actions](#using-golem-in-github-actions)
- [Documentation](#documentation)
- [Contributing](#contributing)
- [License](#license)

## Installation

You need [Docker](https://docs.docker.com/get-docker/), Git and the
[GitHub CLI](https://cli.github.com/). Golem downloads and verifies releases with `gh`, so run
`gh auth login` once.

### From a release

```bash
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/

gol version
```

Then install the plugin that computes versions, which most commands need, and the tools Golem runs. The last command
checks them:

```bash
gol plugin install semver
gol plugin install tools && gol tools install
gol preflight
```

If `gol tools install` ends with lines to add to your shell's startup file, add them first.

### Building from source

```bash
git clone https://github.com/duplicateguid/golem
cd golem

task bootstrap     # installs or updates the compiler for the CLI
task build-cli     # writes artifacts/projects/golem/gol
task replace-cli   # optional: installs it as the production binary
```

Windows, specific versions, the toolchain and updates are covered in the
[installation guide](docs/content/docs/getting-started/installation.md).

## Quick start

In a git repository with something in `projects/`, `images/` or `helm-charts/`:

```bash
# give the repository a version, unless it has a version.yaml
[ -f version.yaml ] || printf 'major: 0\nminor: 1\npatch: 0\nname: dev\n' > version.yaml

gol generate taskfile    # write the build steps for what is in the repository
gol generate gitignore   # keep build output out of git
gol build --plan         # show what would run
gol build                # build projects, images and charts
```

`gol generate all` also writes the CI workflows and a docs site. `gol generate` lets you choose from a menu.

The [quickstart](docs/content/docs/getting-started/quickstart.md) goes from an empty folder to a running container.
The [repository layout](docs/content/docs/getting-started/repository-layout.md) lists what Golem detects.

## Using Golem in GitHub Actions

`gol generate ci` writes a short `ci.yaml` that calls Golem's pipeline:

```yaml
jobs:
  ci:
    uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1
```

The generated file also sets the permissions and the secret the call needs. The stages and actions
can be used on their own too. Start with the
[overview of the workflows and actions](docs/content/docs/ci-cd/_index.md).

## Documentation

**Get started**
- [Installation](docs/content/docs/getting-started/installation.md)
- [Quickstart](docs/content/docs/getting-started/quickstart.md)
- [Repository layout](docs/content/docs/getting-started/repository-layout.md): what Golem detects, and where
- [Languages](docs/content/docs/languages/_index.md): what a Go, Java, .NET, Blood, Python or pnpm project needs
- [Guides](docs/content/docs/guides/_index.md): how to get a task done, step by step
- [Troubleshooting](docs/content/docs/troubleshooting/_index.md)

**CI/CD**
- [Overview](docs/content/docs/ci-cd/_index.md): how the pieces fit together and which to use
- [The generated `ci.yaml`](docs/content/docs/ci-cd/single-entry-ci.md)
- [Reusable workflows](docs/content/docs/ci-cd/reusable-workflows.md): inputs, permissions and the `v1` tag
- [Composite actions](docs/content/docs/ci-cd/actions.md): `setup-golem`, `golem-version`, `golem-release`
- [Required tools and the preflight](docs/content/docs/ci-cd/mandatory-tool-preflight.md)
- [Zizmor](docs/content/docs/ci-cd/zizmor.md): check your repository's workflows

**Reference**
- [CLI commands and global flags](docs/content/docs/cli-reference/_index.md)
- [Customizing generated files with `gol eject`](docs/content/docs/cli-reference/eject.md)
- [Versioning and the release lifecycle](docs/content/docs/configuration/versioning.md)
- [`config.yaml`](docs/content/docs/configuration/config-yaml.md) and [clusters](docs/content/docs/configuration/cluster-config.md)
- [Plugins](docs/content/docs/plugins/_index.md)

**Contributing**
- [Development guide](docs/content/docs/contributing/development/_index.md)
- [Golem's own CI and releases](docs/content/docs/contributing/golem-own-ci.md)
- [Testing](docs/content/docs/contributing/development/testing.md)
- [Architecture decisions](docs/content/docs/contributing/adrs/_index.md)
- [Editing and previewing these docs](docs/README.md)

## Contributing

Open pull requests against `main`. These must pass first:

```bash
task build-cli                        # build the CLI
(cd projects/golem && go test ./...)  # unit tests
task integration:local                # integration and golden tests against that build
```

See the [development guide](docs/content/docs/contributing/development/_index.md) for setup.

## License

Golem is licensed under the [Apache License 2.0](LICENSE).
