+++
title = "Cluster"
description = "The cluster plugin: add, delete, show, check and switch cluster entries."
aliases = ["/docs/cli-reference/cluster/"]
icon = "dns"
date = "2026-03-25T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 6
+++

`gol cluster` is a first-party plugin, not part of the core binary. Install it from the Golem
release that matches your CLI (see [First-party Distribution](../distribution/#first-party-distribution)):

```bash
gol plugin install cluster
```

Without it, `gol cluster ...` fails and prints that command. The plugin reads and writes the
same `config.yaml` as Golem, so existing cluster entries need no changes. `gol deploy`, `test`
and `publish` read those entries themselves and do not need the plugin.

## Synopsis

```bash
gol cluster [command]
```

`gol cluster <command> --help` is answered by Golem from the plugin's manifest. It lists the
Golem global flags but not the subcommand's own flags, which are documented below.

## Description

Manage the cluster entries in `config.yaml`. A cluster is a name, the kubectl context to use for
it and an optional list of container registries that image-pushing commands push to. Golem does
not create, connect to or download kubeconfigs: the context must already be in your kubeconfig.
No clusters are configured by default.

See [Cluster Configuration](../../configuration/cluster-config/) for the entry format, including
the optional `s3` block.

> Keys the entry format does not list are ignored; see
> [Unrecognised keys](../../configuration/cluster-config/#unrecognised-keys).

## Subcommands

### `gol cluster add`

Add a cluster entry, with an interactive wizard or entirely from flags.

```bash
gol cluster add
gol cluster add --name staging --kube-context staging-admin@kubernetes
gol cluster add --non-interactive --name prod --kube-context prod \
  --registries registry.example.com --set-active
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--name` | string | | Cluster name, used as the key in `config.yaml`. Letters, digits and hyphens, starting and ending with a letter or digit. |
| `--kube-context` | string | | kubectl context to use for the cluster |
| `--registries` | string list | | Comma-separated container registries, each a host or `host:port` (bracket IPv6 literals). Optional. |
| `--set-active` | bool | `false` | Set the cluster as active after adding it, and switch the kubectl context |
| `--non-interactive` | bool | `false` | Never prompt. `--name` and `--kube-context` are then required. |

Without `--non-interactive`, the wizard prompts for every value not supplied as a flag, and asks
whether to make the cluster active unless `--set-active` was given. A name that already exists is
an error; change an existing entry with [`gol config edit`](../../cli-reference/config/). If switching the
kubectl context fails, the command warns and keeps the new entry.

A cluster without registries can be deployed to, but commands that push images to the cluster's
registries fail until you add some.

### `gol cluster delete <name>`

Remove a cluster entry from `config.yaml`, clearing `active-cluster` if it named that cluster.
The kubectl context stays in your kubeconfig; the command prints the
`kubectl config delete-context` command that removes it.

```bash
gol cluster delete staging
```

### `gol cluster show [name]`

Print a cluster's kube-context, registries, S3 bucket and S3 region. Without a name, shows the
active cluster. An entry with no `kube-context` is refused with an error; `status` reports it as
`not-applicable`. S3 access and secret keys are never printed. A warning is written to stderr when
the shown cluster is active and the kubectl current-context has drifted from it.

```bash
gol cluster show
gol cluster show staging
```

### `gol cluster status [name]`

Report whether Golem's `active-cluster` and the kubectl current-context agree. Golem keys its own operations off `active-cluster` in `config.yaml`, while raw `kubectl` and `helm` key off `current-context` in kubeconfig (honouring `KUBECONFIG`). When they drift apart, commands can act on a different cluster than the one Golem reports.

Without arguments, checks the active cluster. With a name argument, checks that cluster. The report is written to **stdout** even when the exit code is non-zero.

#### Flags

| Flag | Description |
|------|-------------|
| `--json` | Output the status as JSON |

#### States and exit codes

| State | Meaning | Exit code |
|-------|---------|-----------|
| `aligned` | kubectl's current-context is the cluster's `kube-context` | 0 |
| `not-applicable` | The cluster has no `kube-context` to compare | 0 |
| `drifted` | kubectl's current-context is a different context. The remedy is `gol cluster switch <cluster>` (or `kubectl config use-context <expected>`) | 1 |
| `unknown` | The current-context could not be determined (kubectl missing, or no current-context set). Assertions fail closed | 1 |
| `no-active-cluster` | No name was given and no `active-cluster` is set | 1 |

#### JSON schema

Every key is always present:

| Key | Type | Description |
|-----|------|-------------|
| `cluster` | string | Cluster checked (empty for `no-active-cluster`) |
| `expected_context` | string | The cluster's configured `kube-context` |
| `current_context` | string | kubectl's current-context (empty when unknown) |
| `state` | string | One of the states above |
| `aligned` | bool | `true` only for `aligned` |
| `remedy` | string | Suggested fix; non-empty only for `drifted` |
| `error` | string | Failure detail; empty when the cluster was checked |

```json
{
  "cluster": "staging",
  "expected_context": "staging-admin@staging",
  "current_context": "dev-admin@kubernetes",
  "state": "drifted",
  "aligned": false,
  "remedy": "run: gol cluster switch staging (or: kubectl config use-context staging-admin@staging)",
  "error": ""
}
```

```bash
gol cluster status
gol cluster status staging --json
```

#### Consumer usage

Gate a Taskfile on alignment with the exit code instead of parsing `cluster show` with `awk`:

```yaml
tasks:
  assert-cluster-aligned:
    desc: Fail unless active-cluster and the kubectl context agree
    cmds:
      - gol cluster status
```

Or read a field with `jq`:

```bash
gol cluster status --json | jq -r .current_context
```

`gol deploy` performs the same check automatically; see the [deploy context guard](../../cli-reference/deploy/#context-guard).

---

### `gol cluster switch <name>`

Switch the kubectl context to the cluster's `kube-context`, then set it as the active cluster.

```bash
gol cluster switch staging
```

The kubectl context is switched first, so a failure leaves `active-cluster` unchanged. A cluster
that is not defined, or has no `kube-context`, is an error.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | Failure, including an unknown subcommand and the failing `status` states above |
| `2` | Usage error: an unknown flag or the wrong number of arguments |

Code `2` differs from Golem core commands, which exit `1` for a usage error too. After a non-zero
exit Golem also reports `plugin "cluster" exited with code N` on stderr, leaving stdout as the
plugin wrote it.

## See Also

- [Cluster Configuration](../../configuration/cluster-config/) — the entry format
- [`gol deploy`](../../cli-reference/deploy/) — build, push and install to a cluster
- [`gol config`](../../cli-reference/config/) — inspect and edit `config.yaml`
