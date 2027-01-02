+++
title = "gol test"
description = "Run Helm tests against charts deployed on a target cluster."
icon = "science"
date = "2026-03-12T00:00:00+00:00"
lastmod = "2026-09-30T00:00:00+00:00"
draft = false
toc = true
weight = 255
+++

## Synopsis

```bash
gol test [command] [flags]
```

## Description

`gol test` runs Helm tests against charts that have already been deployed to a target cluster. It complements `gol deploy` by letting you run tests independently, without performing a full re-deploy.

When run without a subcommand, `gol test` tests all charts (equivalent to `gol test charts`). Use `gol test chart <name>` to test a single chart.

The target cluster must be defined in `<config-dir>/config.yaml`. See
[configuration directory selection](../../configuration/config-yaml/#file-location)
and [Cluster Configuration](../../configuration/cluster-config/).

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--cluster` | string | _(active-cluster)_ | Target cluster name (must exist in config.yaml). Required if `active-cluster` is not set in config. |
| `--namespace`, `-n` | string | _(kube-context)_ | Namespace the releases were installed into, forwarded to the `test-charts` task as `NAMESPACE_ARG`. Must be a valid Kubernetes namespace (RFC 1123 DNS label). |

## Subcommands

### `gol test chart <name>`

Run `helm test` for a single chart on the target cluster. This is the atomic unit for chart
testing — the `test-charts` task calls this command for each chart.

The chart must already be deployed (e.g. via `gol deploy`) before running tests. The
`--cluster` flag determines which cluster's `kube-context` is passed to Helm; if omitted,
the cluster resolves from `active-cluster` in config. Either way the resolved cluster's
`kube-context` is passed to Helm and the target is printed before the tests run, so
`helm test` never falls back to the ambient kubeconfig context. A resolved cluster with no
`kube-context` configured is refused rather than tested against an unknown target.

Test logs are collected by Golem rather than `helm test --logs`, which only finds a pod
named exactly like the test hook and so cannot fetch the logs of a Job-based hook. After
`helm test` finishes — whether it passed or failed — Golem reads the release's test hooks
(`helm get hooks`), applies the same `--filter` selection, and prints the logs of every test
pod under a `POD LOGS: <pod>` header: the pod itself for a `Pod` hook, and every pod of the
Job (found via the `job-name` label) for a `Job` hook, including each shard of an indexed or
parallel Job. `kubectl` must be on `PATH`. Failing to collect logs — for example when the
hook-delete-policy already removed a Job's pods — only prints a warning; the command's exit
status is always the `helm test` result.

```bash
gol test chart my-chart                              # test using default cluster
gol test chart my-chart --cluster staging               # test on staging cluster
gol test chart my-chart --timeout 10m                # custom timeout
gol test chart my-chart --filter name=smoke-tests    # select one Helm test hook
gol test chart my-chart --namespace my-ns            # release installed into my-ns
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--timeout` | string | `5m` | Helm test timeout (e.g. 5m, 10m, 30m) |
| `--filter` | string slice | _(all hooks)_ | Repeatable Helm test-hook filter, forwarded as `helm test --filter` (for example, `name=smoke-tests`) and also applied to log collection. |
| `--namespace`, `-n` | string | _(kube-context)_ | Namespace the release was installed into. Passed to `helm test` and `helm get hooks`, and used for log collection unless a hook names its own namespace. |
| `--cluster` | string | _(inherited)_ | Target cluster (determines `--kube-context` for Helm) |

---

### `gol test charts`

Run Helm tests for all charts on the target cluster via the `test-charts` task.

The generated `test-charts` task calls `gol test chart` for each chart except library charts. Charts must
already be deployed (e.g. via `gol deploy`) before running tests.

```bash
gol test charts                             # test all charts on default cluster
gol test charts --cluster staging           # test all charts on staging
gol test charts -n my-ns                    # releases installed into my-ns
```

`--namespace` is forwarded to the task as `{{.NAMESPACE_ARG}}`, which the generated task passes
to each `gol test chart`. `gol deploy --run-helm-tests --namespace <ns>` forwards it the
same way. A `test-charts` task generated before `NAMESPACE_ARG` existed drops it; each
`gol test chart` it runs then refuses to test, rather than run `helm test` against a
same-named release in the kube-context's namespace. Add `{{.NAMESPACE_ARG}}` after
`{{.HELM_TIMEOUT_ARG}}` on each line, or accept the `gol update workspace` suggestion.

---

## Integration with Deploy

Helm tests are not run by default as part of the `gol deploy` pipeline. Pass `--run-helm-tests` to execute Helm tests after chart installation (Step 4). Use `gol test` when you want to run tests separately, for example after a manual patch or configuration change.

```bash
# Deploy and run Helm tests
gol deploy --run-helm-tests

# Or run tests separately when ready
gol test charts
```

## See Also

- [`gol deploy`](../deploy/) — Full deploy pipeline including optional Helm tests
- [Cluster Configuration](../../configuration/cluster-config/) — Configure target clusters
