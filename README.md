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

This repository holds two things:

- **The `gol` CLI**, which builds Go, Java, .NET, Python and Node.js projects, container images and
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

You need [Docker](https://docs.docker.com/get-docker/), Git, [Task](https://taskfile.dev/) and the
[GitHub CLI](https://cli.github.com/). Golem downloads and verifies releases with `gh`, so run
`gh auth login` once.

### From a release

```bash
gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
chmod +x gol
sudo mv gol /usr/local/bin/

gol version
```

Then install the plugin that computes versions, which most commands need, and check your tools:

```bash
gol plugin install semver
gol preflight
```

### Building from source

```bash
git clone https://github.com/duplicateguid/golem
cd golem

task bootstrap     # one-time: installs the compiler for the CLI
task build-cli     # writes artifacts/projects/golem/gol
task replace-cli   # optional: installs it as the production binary
```

Windows, specific versions, the toolchain and updates are covered in the
[installation guide](docs/content/docs/getting-started/installation.md).

## Quick start

```bash
cd your-repo
gol generate       # detect the repository and write its taskfile and CI workflows
gol build          # build projects, images and charts
gol build --plan   # or only show what would run
```

Golem looks for `projects/`, `images/` and `helm-charts/`. See the
[repository layout](docs/content/docs/getting-started/repository-layout.md) for what it detects and
the [quickstart](docs/content/docs/getting-started/quickstart.md) for a full walkthrough.

## Using Golem in GitHub Actions

`gol generate ci` writes a short `ci.yaml` that calls Golem's pipeline:

```yaml
jobs:
  ci:
    uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1
```

The generated file also sets the permissions and the secret the call needs. The stages and actions
can be used on their own too. Start with the
[overview of the workflows and actions](docs/content/docs/reusable-workflows/_index.md).

## Documentation

**Get started**
- [Installation](docs/content/docs/getting-started/installation.md)
- [Quickstart](docs/content/docs/getting-started/quickstart.md)
- [Repository layout](docs/content/docs/getting-started/repository-layout.md): what Golem detects, and where
- [Helm test profiles](docs/content/docs/getting-started/helm-test-profiles.md)
- [Troubleshooting](docs/content/docs/troubleshooting/_index.md)

**Reusable workflows and actions**
- [Overview](docs/content/docs/reusable-workflows/_index.md): how they fit together and which to use
- [Reusable workflows](docs/content/docs/reusable-workflows/workflows.md): inputs, permissions and the `v1` tag
- [Composite actions](docs/content/docs/reusable-workflows/actions.md): `setup-golem`, `golem-version`, `golem-release`
- [Zizmor](docs/content/docs/reusable-workflows/zizmor.md): the security check on all of them, and how to add it to your repository

**CI/CD**
- [The generated `ci.yaml`](docs/content/docs/ci-cd/single-entry-ci.md)
- [Golem's own CI and releases](docs/content/docs/ci-cd/golem-own-ci.md)
- [Required tools and the preflight](docs/content/docs/ci-cd/mandatory-tool-preflight.md)

**Reference**
- [CLI commands and global flags](docs/content/docs/cli-reference/_index.md)
- [Customizing generated files with `gol eject`](docs/content/docs/cli-reference/eject.md)
- [Versioning and the release lifecycle](docs/content/docs/configuration/versioning.md)
- [`config.yaml`](docs/content/docs/configuration/config-yaml.md) and [clusters](docs/content/docs/configuration/cluster-config.md)
- [Plugins](docs/content/docs/plugins/_index.md)

**Working on Golem**
- [Development guide](docs/content/docs/development/_index.md)
- [Testing](docs/content/docs/development/testing.md)
- [Architecture decisions](docs/content/docs/adrs/_index.md)
- [Editing and previewing these docs](docs/README.md)

## Contributing

Open pull requests against `main`. These must pass first:

```bash
task build-cli                        # build the CLI
(cd projects/golem && go test ./...)  # unit tests
task integration:local                # integration and golden tests against that build
```

See the [development guide](docs/content/docs/development/_index.md) for setup.

## License

Golem is licensed under the [Apache License 2.0](LICENSE).

The Kubernetes rules in
[`community-kubernetes.yaml`](images/golem-helm-build/semgrep-rules/k8s/community-kubernetes.yaml)
are not covered by it. They come from Semgrep and stay under the
[Semgrep Rules License](https://semgrep.dev/legal/rules-license).
