# Golem 🐕️

**A convention-based build orchestrator for CI/CD pipelines.**

Golem is a CLI tool that auto-detects your project structure and provides commands to build, validate, publish, and deploy software — ensuring consistency between local development and CI environments.

## Commands

| Command             | Description                                                                    |
|---------------------|-------------------------------------------------------------------------------|
| `gol generate`   | Generate project files — interactively (no args) or non-interactively (subcommands) |
| `gol build`      | Build projects, container images, or Helm charts                              |
| `gol deploy`     | Build, push, and install to a target cluster                                  |
| `gol publish`    | Publish container images                                                      |
| `gol validate`   | Validate Helm charts or run security checks (`charts`, `security`)            |
| `gol test`       | Run Helm tests against a target cluster                                       |
| `gol eject`      | Take ownership of Golem-managed files so you can customize them              |
| `gol update`     | Check for and install CLI updates (`gol update workspace` reconciles drift) |
| `gol config`     | Manage Golem CLI configuration — `edit`, `remote`                            |
| `gol plugin`     | Manage Golem plugins                                                         |
| `gol ci`         | CI helpers consumed by generated and meta workflows                          |
| `gol preflight`  | Verify the Golem toolchain and report tool provenance and shadowing         |
| `gol repo-version` | Compute the repository version (forwards to the `semver` plugin)            |
| `gol completion` | Generate shell completion scripts                                            |
| `gol version`    | Display the Golem CLI version                                                |

`gol cluster` is provided by the `cluster` plugin, which lives in
`duplicateguid/golem-plugins`: `gol plugin install cluster`.

### Overriding validate steps

`gol validate` runs a fixed pipeline of built-in steps (`validate-charts`,
`validate-security`). Either step can be overridden by a user-owned
[Taskfile](https://taskfile.dev) task of the same name, so you can replace the
default without forking Golem. These two steps are not `gol eject task`
targets. Define
the task yourself, in the root `taskfile.yml` or in any flattened include such
as `golem-tasks.yaml`, the managed override file `gol eject task` writes:

```yaml
# taskfile.yml
tasks:
  validate-security:
    cmds:
      - gol validate security   # the built-in, plus whatever you add
```

```bash
gol validate --plan              # show built-in vs task per step (no run)
```

Once the task exists, `gol validate` runs it in place of the built-in;
`--plan` labels the step `task` and shows the file that defines it.
`validate-charts` is shared with the build pipeline's pre-build validation, so
overriding it overrides both. See
[`gol validate`](../../docs/content/docs/cli-reference/validate.md) and
[`gol eject`](../../docs/content/docs/cli-reference/eject.md) for the full
reference.

### config remote

Manage helm and docker remotes stored in your `config.yaml`.

| Subcommand                                   | Description                                      |
|----------------------------------------------|--------------------------------------------------|
| `gol config remote add`                   | Interactive wizard to add a helm or docker remote |
| `gol config remote list`                  | List all configured remotes                       |
| `gol config remote list helm`             | List only helm remotes                            |
| `gol config remote list docker`           | List only docker remotes                          |
| `gol config remote show <type> <name>`    | Display details of a specific remote              |
| `gol config remote remove <type> <name>`  | Remove a remote from config                       |

No remotes are configured by default. The `remotes` section in `config.yaml` looks like this:

```yaml
remotes:
  helm:
    internal:
      url: https://helm.example.com
  docker:
    internal:
      url: registry.example.com
```

### deploy chart

The `deploy chart` command resolves registry URLs from the `remotes` config section via the `--repo` flag:

- If `remotes.helm.<name>` exists, `helm repo add` is called automatically.
- If `remotes.docker.<name>` exists, `--set global.registry=<url>` is injected into the helm install.

```bash
gol deploy chart collab-api --repo internal --version 1.0.0 --cluster staging
```

## Development

```bash
# One-time: install the pinned release that compiles the CLI
task bootstrap

# Build the CLI (output: artifacts/projects/golem/gol)
task build-cli

# Install the built binary as the production `gol`
task replace-cli

# Run unit tests
(cd projects/golem && go test ./...)
```