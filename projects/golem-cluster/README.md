# golem-cluster

The `cluster` plugin: a kube-context switcher over the `clusters` section of
Golem's `config.yaml`. A cluster is a name, a kubectl context and an optional
list of container registries.

## Usage

```bash
gol plugin install cluster
gol cluster add                  # wizard on a terminal
gol cluster add --non-interactive --name prod --kube-context prod \
  --registries registry.example.com --set-active
gol cluster switch prod
gol cluster show [name]          # the active cluster when no name is given
gol cluster status [name] --json
gol cluster delete prod
```

Golem answers `--help` itself, from `plugin.yaml`, without running the plugin.
It lists the Golem global flags but not a subcommand's own flags, so those are
documented here.

`add` takes `--name`, `--kube-context`, `--registries` (comma-separated),
`--set-active` and `--non-interactive`. A value given as a flag is not prompted
for. Without a terminal, in CI (`CI` set to anything but `0`, `false`, `no` or
`off`) or with `--non-interactive`, nothing is prompted for: `--name` and
`--kube-context` are required, and the cluster is made active only with
`--set-active`. `ACCESSIBLE=1` switches the wizard to plain line prompts.

`switch` runs `kubectl config use-context` first and records `active-cluster`
only if that worked. `add --set-active` records the cluster, then switches the
context if it can and warns if it cannot. `delete` leaves the kubectl context
in the kubeconfig. `show` warns on stderr when the cluster shown is the active
one and kubectl is on another context.

`switch` and `status` need `kubectl` on `PATH` (`gol tools install
kubectl`); `KUBECONFIG` is honoured.

### `status`

| State | Exit | Meaning |
| --- | --- | --- |
| `aligned` | 0 | The current-context is the cluster's kube-context. |
| `not-applicable` | 0 | The cluster has no kube-context to compare. |
| `drifted` | 1 | The current-context is a different context. |
| `unknown` | 1 | The current-context, or the cluster, could not be read. |
| `no-active-cluster` | 1 | No name was given and no cluster is active. |

`--json` writes `cluster`, `expected_context`, `current_context`, `state`,
`aligned`, `remedy` and `error` to stdout, whatever the state. A usage error or
a `config.yaml` that cannot be read produces no JSON.

### Exit codes

`0` success, `1` failure, `2` usage error (unknown flag, wrong number of
arguments), `3` unknown subcommand. Golem passes these through, and after a
non-zero exit it also reports `plugin "cluster" exited with code N` on stderr.

This differs from Golem core commands, which exit `1` for a usage error too.
An unknown `gol cluster` subcommand is rejected by Golem before the plugin
runs, so it exits `1`; `3` is seen only when the binary is run directly.

## The config file

The plugin reads and writes `$GOLEM_CONFIG_DIR/config.yaml`, which the host
sets when it runs a plugin. `--config <dir>` overrides it wherever it appears on
the command line. The other Golem global flags (`--verbose`, `--no-sudo`,
`--prerelease-name`, `--fail-on-drift`, `--skip-preflight`) are accepted and
ignored.

```yaml
active-cluster: prod
clusters:
  prod:
    kube-context: prod-admin@kubernetes
    registries:
      - registry.example.com
```

Only `clusters.<name>` and `active-cluster` are changed. Other keys and
comments are kept; indentation and blank lines may be normalised. Names are
stored in lower case and match without regard to case, as in Golem core.

`add`, `delete` and `switch` take an exclusive lock on `config.yaml.lock`,
beside the file, so concurrent commands do not lose each other's changes. Golem
core takes the same lock. The lock file is left in place. Nothing is written if
`config.yaml` changed after it was read, for example because it was edited by
hand; run the command again. The file is replaced
atomically, keeps its mode (and is restricted to `0600` when it holds a
password, secret, token or credential), and a symlinked `config.yaml` stays a
symlink. A read-only file is not overwritten. S3 access and secret keys are
never printed.

## Layout

| Path | What it is |
| --- | --- |
| `main.go` | Entry point; calls `cmd.Execute`. |
| `cmd/` | The cobra/fang command tree and the `add` wizard. The terminal, environment and kubectl are fields of `app`, so tests run the real commands against fakes. |
| `internal/config` | Comment-preserving reads and edits of `config.yaml`. |
| `internal/kube` | `kubectl config` calls and the context alignment check. |
| `internal/validate` | Cluster name and registry validation. |
| `internal/ident` | The host CLI's names. |
| `internal/ui` | Styling (NO_COLOR-aware). |

## Build and test

```bash
task build-golem-cluster        # from the repo root: gol build plugin cluster
```

`gol build plugin cluster` produces
`artifacts/projects/golem-cluster/golem-plugin-cluster-<os>-<arch>.tar.gz`
containing `bin/golem-cluster`. Tests are hermetic: each uses its own config
directory and a fake kubectl.
