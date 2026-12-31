+++
title = "Helm test profiles"
description = "Lay out override profiles for QA scenarios, deploy one with --profile, and run your tests against it."
icon = "fact_check"
date = "2026-09-24T00:00:00+00:00"
lastmod = "2026-09-24T00:00:00+00:00"
draft = false
toc = true
weight = 190
+++

An **override profile** is a named set of Helm value overrides for one cluster.
It is layered on top of that cluster's `default` layer, so it only needs to say
what the scenario changes.

Use one profile per test scenario. For example: a smoke run with debug logging,
a self-signed PKI mode, or a heavier nightly configuration. You lay the
scenarios out once as folders. After that, setting up the cluster for a scenario
is one flag: `--profile <name>`.

This page is the task-oriented walkthrough. The rules themselves are documented
once, in the [`gol deploy` reference](/docs/cli-reference/deploy/#override-profiles),
and this page links to them rather than repeating them.

## The convention

Every override file lives at exactly one path:

```text
chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml
```

Golem works out each file's role from its path. There is no manifest and no
index file.

| Segment | What it must be | Checked against |
|---------|-----------------|-----------------|
| `chart-overrides/` | The fixed root directory, at the repository root | — |
| `<cluster>` | The target cluster's name, exactly as it is defined in `config.yaml`. It comes from `--cluster`, or from `active-cluster` in config when `--cluster` is omitted | The clusters in `config.yaml`. An undefined cluster is an error, even for `--plan` |
| `<profile>` | `default` for the layer that always applies, or the scenario name you pass to `--profile`. It must be a single path segment: no `/` or `\`, and not `.` or `..` | The directories under `chart-overrides/<cluster>/`. A name with no matching directory is an error that lists the profiles that do exist |
| `<chart>-overrides.yaml` | The chart's name, exactly as it appears as a subdirectory of `helm-charts/`, followed by the literal suffix `-overrides.yaml` | The subdirectories of `helm-charts/` (the *known charts*). `--plan` rejects any other file in a layer directory. The error lists the known charts, and for a near-miss name it also suggests the chart you probably meant |

Two consequences are worth knowing before you start:

- **Profiles are per cluster.** `chart-overrides/dev/qa-smoke/` has no effect on
  `prod`. If a scenario should run on both clusters, give each cluster its own
  `qa-smoke/` directory.
- **A profile does not have to cover every chart.** A chart that has no file in
  the profile directory gets its `default` file only. A profile directory must
  contain at least one override file, though, so an empty one is an error.

## A worked example

This repository has two charts and two clusters. `dev` has a `default` layer and
three QA scenarios. `prod` has a `default` layer and one scenario.

```text
.
├── helm-charts/
│   ├── pki-stack-config/                        # known chart
│   └── pki-stack-operator/                      # known chart
└── chart-overrides/
    ├── dev/
    │   ├── default/                             # always applied first
    │   │   ├── pki-stack-config-overrides.yaml
    │   │   └── pki-stack-operator-overrides.yaml
    │   ├── qa-smoke/                            # touches ONE chart only
    │   │   └── pki-stack-operator-overrides.yaml
    │   ├── qa-selfsigned/                       # switches PKI mode
    │   │   └── pki-stack-config-overrides.yaml
    │   └── qa-nightly/                          # touches both charts
    │       ├── pki-stack-config-overrides.yaml
    │       └── pki-stack-operator-overrides.yaml
    └── prod/
        ├── default/
        │   ├── pki-stack-config-overrides.yaml
        │   └── pki-stack-operator-overrides.yaml
        └── qa-smoke/
            └── pki-stack-operator-overrides.yaml
```

Every file name in this tree is a `helm-charts/` subdirectory name followed by
`-overrides.yaml`. That match is what connects a file to the chart it
configures.

Here is what each `dev` scenario applies, per chart. The files are listed in the
order they are passed to Helm:

| `--profile` | `pki-stack-config` | `pki-stack-operator` |
|-------------|--------------------|----------------------|
| _(none)_ or `default` | `default` | `default` |
| `qa-smoke` | `default` | `default`, then `qa-smoke` |
| `qa-selfsigned` | `default`, then `qa-selfsigned` | `default` |
| `qa-nightly` | `default`, then `qa-nightly` | `default`, then `qa-nightly` |

### The `default` layer

`default` holds the cluster's normal configuration. Every deploy to `dev` starts
from these files, whether or not a profile is named.

```yaml
# chart-overrides/dev/default/pki-stack-config-overrides.yaml
pkiMode: adcs
adcsIssuer:
  url: https://adcs.dev.example.com/certsrv
  template: WebServer
  adcs:
    credentialsSecretRef: adcs-creds
certificate:
  dnsNames:
    - pki.dev.example.com
    - pki-api.dev.example.com
```

```yaml
# chart-overrides/dev/default/pki-stack-operator-overrides.yaml
replicaCount: 1
logLevel: info
resources:
  limits:
    memory: 256Mi
```

### A pure delta: `qa-smoke`

The smoke scenario only wants debug logging from the operator. So it contains
that one key, and nothing else:

```yaml
# chart-overrides/dev/qa-smoke/pki-stack-operator-overrides.yaml
logLevel: debug
```

Maps deep-merge, so `replicaCount` and `resources` from `default` survive
unchanged. `qa-smoke` has no `pki-stack-config` file, so that chart deploys with
its `default` file alone. Do not copy the whole `default` file into the profile.
If you do, the scenario silently stops following later changes to `default`.

### A list restated in full: `qa-nightly`

The nightly scenario adds one DNS name to the certificate. Helm replaces lists
wholesale instead of merging them, so the profile must repeat the two entries
from `default` as well as adding the new one:

```yaml
# chart-overrides/dev/qa-nightly/pki-stack-config-overrides.yaml
certificate:
  dnsNames:
    - pki.dev.example.com            # restated from default
    - pki-api.dev.example.com        # restated from default
    - pki-nightly.dev.example.com    # the actual change
```

```yaml
# chart-overrides/dev/qa-nightly/pki-stack-operator-overrides.yaml
replicaCount: 2
resources:
  limits:
    memory: 512Mi
```

If you list only `pki-nightly.dev.example.com`, the other two names are dropped. See
[How layers combine](/docs/cli-reference/deploy/#how-layers-combine).

### A mode switch that needs `key: null`: `qa-selfsigned`

The self-signed scenario switches `pki-stack-config` away from ADCS. Changing
`pkiMode` is not enough. Without the `null`, the ADCS block from `default`
merges straight through, and the deploy still succeeds:

```yaml
# chart-overrides/dev/qa-selfsigned/pki-stack-config-overrides.yaml
pkiMode: selfsigned
adcsIssuer: null      # deletes the ADCS block that default sets
```

See [Deleting a value with `key: null`](/docs/cli-reference/deploy/#deleting-a-value-with-key-null)
for the full rule. That section also covers
[the case where a later layer cancels a null](/docs/cli-reference/deploy/#a-null-is-cancelled-by-any-later-mention-of-the-key).

## The QA workflow

### 1. Preview the scenario

Always run `--plan` first. It is read-only, it contacts nothing, and it shows
exactly which files each chart gets and the values they merge to:

```bash
gol deploy --plan --cluster dev --profile qa-selfsigned
```

```text
Plan for: gol deploy
  1. Build           built-in   → gol build (full pipeline)               (profile: not applicable)
  2. Push images     built-in   → builder.PushAll                            (profile: not applicable)
  3. Install charts  built-in   → install Helm charts to the target cluster  (profile: qa-selfsigned — applied)
  4. Test charts     skipped    (--run-helm-tests not set)                   (profile: not applicable)

Override profile: qa-selfsigned (cluster: dev)
  applied in order: chart-overrides/dev/default/ then chart-overrides/dev/qa-selfsigned/

  pki-stack-config
    override files (helm -f order):
      1. chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]
      2. chart-overrides/dev/qa-selfsigned/pki-stack-config-overrides.yaml [profile]
    merged values:
      adcsIssuer: null
      certificate:
        dnsNames:
          - pki.dev.example.com
          - pki-api.dev.example.com
      pkiMode: selfsigned

  pki-stack-operator
    override files (helm -f order):
      1. chart-overrides/dev/default/pki-stack-operator-overrides.yaml [default]
    merged values:
      logLevel: info
      replicaCount: 1
      resources:
        limits:
          memory: 256Mi
```

Check three things in this output:

- `pki-stack-operator` lists only its `default` file, because `qa-selfsigned`
  has no file for it.
- `adcsIssuer: null` is the deletion instruction. Helm applies it to the chart's
  own values at install time.
- The labels confirm that `--profile` affects only the install stage. It has no
  effect on build, image push or chart test. See
  [Stage applicability](/docs/cli-reference/deploy/#stage-applicability).

`--plan` checks every file name in the layer directories against `helm-charts/`, and
so does a real deploy. `gol deploy`, `gol deploy charts` and
`gol deploy chart <name>` fail with the same error, before anything is built,
pushed or installed. The one exception is `deploy chart --repo`, whose chart is
not in `helm-charts/`. `--plan` still shows you the problem without deploying. See
[Override-profile errors](/docs/cli-reference/deploy/#override-profile-errors).

### 2. Deploy the scenario and run the Helm tests

To install every chart with the profile and then run their Helm tests:

```bash
gol deploy charts --cluster dev --profile qa-selfsigned --run-helm-tests
```

[`gol deploy charts`](/docs/cli-reference/deploy/#gol-deploy-charts) installs
the chart archives in `artifacts/charts/`. It builds a chart's archive only when the
archive for the current version is missing. It never builds projects or images and never
pushes images. If the code has changed, run the full pipeline instead.
It builds, pushes the images, installs the charts with the profile, and then
runs the Helm tests:

```bash
gol deploy --cluster dev --profile qa-selfsigned --run-helm-tests
```

Both commands install the charts through the `install-charts` Taskfile task. The
current generated task runs `gol deploy chart` once per chart and passes the
profile on as `{{.PROFILE_ARG}}`. Check that every `gol deploy chart` line in
your `install-charts` task includes `{{.PROFILE_ARG}}`. A customized task may
not, and `gol generate taskfile` leaves an existing task alone.
Without it, `--profile` is silently ignored: the deploy still succeeds, and
`--plan` still shows the profile as applied. Add `{{.PROFILE_ARG}}` after
`{{.HELM_TIMEOUT_ARG}}` on each existing line. If you accept the
`gol update workspace` suggestion instead, delete the old lines it leaves
behind; otherwise each chart is installed twice, once without the profile.

Each `gol deploy chart` run prints the override files it passes to Helm and
the target it resolved, like this (abbreviated):

```text
Using override file: chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]
Using override file: chart-overrides/dev/qa-selfsigned/pki-stack-config-overrides.yaml [profile]
Target: cluster dev (kube-context dev-admin@kubernetes, namespace from kube-context)
```

The Helm tests run against what was just installed. They do not take the
profile into account. To re-run them later without re-deploying, use
[`gol test charts`](/docs/cli-reference/test/#gol-test-charts):

```bash
gol test charts --cluster dev
gol test chart pki-stack-config --cluster dev --filter name=smoke-tests
```

### 3. Switch to another scenario

To switch scenarios, deploy again with a different profile name. Preview it
first:

```bash
gol deploy --plan --cluster dev --profile qa-nightly
gol deploy charts --cluster dev --profile qa-nightly --run-helm-tests
```

Each install passes `default` followed by the new profile, so the previous
scenario's files are not part of it. To return to the cluster's normal
configuration, omit `--profile`. Passing `--profile default` resolves the same
files, but it is validated like any named profile: it fails if
`chart-overrides/<cluster>/default/` is missing or empty, where omitting
`--profile` does not. Prefer omitting it.

{{< callout type="info" >}}
In this example, every chart on both clusters has a `default` file that sets at
least one key, so every install passes Helm some values. Suppose a chart has no
override file in either layer, or its files are all empty. Then the install
passes Helm no values, and `helm upgrade` reuses the values from the previous
release, which may include the last scenario's values. If you switch scenarios
on the same cluster, give each chart a `default` file that sets at least one
key.
{{< /callout >}}

To see which profiles a cluster has, and which charts each one touches, list
them:

```bash
gol deploy profiles list --cluster dev
```

A profile exists only for the cluster whose directory it is in. With the tree
above, `--cluster prod --profile qa-selfsigned` is an error:

```text
profile "qa-selfsigned" not found for cluster "prod"
  expected: chart-overrides/prod/qa-selfsigned/
  available: default, qa-smoke
```

### 4. Run your other tests

Once the install returns, the cluster is set up and Golem's part is done. Run
any other suite (end-to-end, API or load tests) against the same target. The
`Target:` line names the kube-context the charts were installed through. That is
the `clusters.dev.kube-context` value in `config.yaml`, so point your suite at
the same context. To check which values a release is running with, ask Helm
directly:

```bash
helm get values pki-stack-config --kube-context dev-admin@kubernetes
```

Each release has the same name as its chart. Add `--namespace <ns>` if the
charts were installed into a namespace other than the kube-context's default.

## Common mistakes

Run `gol deploy --plan --cluster <c> --profile <p>` before every new or edited
scenario. It catches every item below that Golem can detect.

| Mistake | What happens | Reference |
|---------|--------------|-----------|
| Typo in a file name (`pki-stak-config-overrides.yaml`) or the wrong extension (`.yml`) | `--plan` fails, naming the file and listing the known charts. For a near-miss name it also suggests the chart you probably meant. A real deploy fails with the same error before it installs anything | [Override-profile errors](/docs/cli-reference/deploy/#override-profile-errors) |
| Typo in the profile name, or a profile that only exists on another cluster | Hard error on both `--plan` and deploy, listing the profiles that do exist for the cluster | [Override-profile errors](/docs/cli-reference/deploy/#override-profile-errors) |
| An empty profile directory | Hard error. A profile must contribute at least one override file | [Override-profile errors](/docs/cli-reference/deploy/#override-profile-errors) |
| Copying `default` into the profile instead of writing a delta | Nothing fails, but the scenario stops following later changes to `default` | [Writing override files](/docs/cli-reference/deploy/#writing-override-files) |
| Adding one list entry without restating the others | The list is replaced, and the entries you left out are gone | [How layers combine](/docs/cli-reference/deploy/#how-layers-combine) |
| Switching a mode without `key: null` | The old mode's block stays in place, and the deploy still succeeds | [Deleting a value with `key: null`](/docs/cli-reference/deploy/#deleting-a-value-with-key-null) |
| A profile name containing `/` or `\`, or a name that is `.` or `..` | Hard error: the name must be a single path segment. Keep names to one plain directory name, such as `qa-selfsigned` | [Override Profiles](/docs/cli-reference/deploy/#override-profiles) |

## Moving an existing setup

If your existing setup is scripts, loose values files or CI jobs, see
[Migrating Helm tests to profiles with AI](/docs/guides/migrating-helm-tests-to-profiles/).
It gives you a prompt that has an AI assistant do the move and check it.
