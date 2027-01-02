+++
title = "gol deploy"
description = "Build, push, and install to a target cluster."
icon = "cloud_upload"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 230
+++

## Synopsis

```bash
gol deploy [command] [flags]
```

## Description

Runs the full deployment pipeline: **build → push container images → install Helm charts**. This pipeline is the same for every cluster.

The target cluster must be defined in `<config-dir>/config.yaml`. See
[configuration directory selection](../../configuration/config-yaml/#file-location)
and [Cluster Configuration](../../configuration/cluster-config/).

> **Cluster validation:** The CLI always validates the cluster configuration before running any
> pipeline steps. If `--cluster` is not provided, the `active-cluster` value from config is used.
> If neither is set, the command fails with a clear error:
> `no cluster specified — use --cluster or set active-cluster in config`.

### Pipeline Steps

1. **Build** — Full build pipeline (validate → build projects → Helm charts → container images). It generates no SBOM: run [`gol build sbom`](../build/#gol-build-sbom) for one
2. **Push** — Push container images to all registries defined for the cluster
3. **Install** — Run `task install-charts` to deploy Helm charts (skipped when no `helm-charts/` subdirectories are found)
4. **Test** — Run `task test-charts` to run Helm tests (only with `--run-helm-tests`; skipped when no charts)

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--cluster` | string | _(active-cluster)_ | Target cluster name (must exist in config.yaml). Required if `active-cluster` is not set in config. |
| `--skip-validation` | bool | `false` | Skip running validations before building |
| `--run-helm-tests` | bool | `false` | Run Helm tests after chart installation |
| `--timeline` | bool | `false` | Print a [chart](#timeline-chart) of when each step ran, at the end |
| `--plan` / `--dry-run` | bool | `false` | Print the resolved pipeline (built-in vs task per step) without executing |
| `--profile` | string | _(none)_ | Named override profile layered on top of the cluster's default overrides |
| `--namespace`, `-n` | string | _(kube-context)_ | Kubernetes namespace every chart is installed into, forwarded to `install-charts` (and to `test-charts` with `--run-helm-tests`) as `NAMESPACE_ARG` |
| `--create-namespace` | bool | `false` | Create the namespace if it does not exist, forwarded to `install-charts` as part of `NAMESPACE_ARG` |
| `--allow-context-mismatch` | bool | `false` | Proceed, with a warning, when kubectl's current-context is not the target cluster's `kube-context` |

### Namespace

`--namespace` and `--create-namespace` are accepted on `gol deploy`, `gol deploy charts`
and `gol deploy chart <name>`. The plural and root surfaces forward them to every
`gol deploy chart` the `install-charts` task runs, through the `{{.NAMESPACE_ARG}}` task
variable, so a whole chart set can target one namespace. With `--run-helm-tests`, `--namespace`
is also forwarded to `test-charts`, so the Helm tests look for the releases where they were
installed. Without `--namespace`, the namespace comes from the cluster's kube-context.

The namespace is never read from `config.yaml`: it is exactly what was given on the command
line, and the resolved target line printed before each install names it. A value that is not a valid
Kubernetes namespace (an RFC 1123 DNS label: at most 63 lowercase letters, digits and `-`,
starting and ending with a letter or digit) is rejected before any task runs.

An `install-charts` task generated before `NAMESPACE_ARG` existed does not forward it. Rather
than install into the kube-context's namespace, each `gol deploy chart` it runs checks that it
received the namespace flags its parent was given, and fails if it did not. The same check
guards `test-charts`: each `gol test chart` refuses to run if it did not receive the
`--namespace` its parent was given, rather than test a same-named release elsewhere. Add
`{{.NAMESPACE_ARG}}` after `{{.PROFILE_ARG}}` on each `gol deploy chart` line (and after
`{{.HELM_TIMEOUT_ARG}}` on each `test-charts` line), or run `gol update workspace`.

### Context guard

Golem resolves its deploy target from `--cluster` / `active-cluster`, while raw `kubectl` and `helm` — consumer Taskfiles and ejected steps — act on the kubectl **current-context**. When the two drift apart, a deploy can write to a different cluster than the one it reports. Every `gol deploy` form (root, `images`, `charts`, `chart`, `s3-assets`) therefore compares the target cluster's `kube-context` with the kubectl current-context before doing anything, right after the cluster itself is validated:

| State | Behaviour |
|-------|-----------|
| aligned | Proceeds silently. |
| drifted | **Refuses** with a non-zero exit, naming both contexts and the remedy (`gol cluster switch <cluster>`, or `kubectl config use-context <expected>`). `--allow-context-mismatch` downgrades the refusal to a warning on stderr. |
| unknown (kubectl missing, or no current-context) | Warns on stderr and proceeds. |
| not applicable (cluster has no `kube-context`) | Proceeds silently. |

`--plan` / `--dry-run` never execute, so they never refuse: a drifted context is reported as a warning only.

Check the state without deploying with [`gol cluster status`](../../plugins/cluster/#gol-cluster-status-name)
(from the cluster plugin).

### Plan preview

Every built-in deploy step is overridden by a user-owned Taskfile task of the
step's name when one is defined. `--plan` (alias `--dry-run`) previews the
resolved pipeline without executing. An overriding `install-charts` or
`test-charts` row shows the exact `task <name> VAR=…` invocation the run uses,
including `CLUSTER`, `CLUSTER_ARG`, `KUBE_CONTEXT_ARG`, `PROFILE_ARG`,
`HELM_TIMEOUT_ARG` and `VERBOSE_ARG` as they apply, and the taskfile that
defines the task. With no `--cluster` and no active cluster, the cluster shows
as `<cluster>`.

| Task name | Kind | Overriding-task invocation |
|-----------|------|----------------------------|
| `deploy-build` | built-in | `gol build` |
| `push-images` | built-in | `gol deploy images {{.CLUSTER_ARG}}` |
| `install-charts` | task | `gol deploy chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}}` |
| `test-charts` | task | `helm test {{.KUBE_CONTEXT_ARG}} {{.HELM_TIMEOUT_ARG}} {{.NAMESPACE_ARG}} --logs` |

**Sub-command scope.** `gol deploy --plan` previews the full pipeline, while a
sub-command previews only its step:

- `gol deploy chart --plan` → `install-charts`
- `gol deploy charts --plan` → `install-charts` (+ `test-charts`)
- `gol deploy images --plan` → `push-images`

```bash
gol deploy --plan                 # label each step: built-in vs task
gol deploy chart --plan           # preview only the chart-install step
```

`--plan` honours the same skip conditions as a real run: `install-charts` and
`test-charts` are skipped when there is no `helm-charts/` directory, and `test-charts`
is skipped unless `--run-helm-tests` is set. `--plan` never executes a deploy.

`--plan` does not *require* a `--cluster`, but it does validate the one it resolves —
from `--cluster` or from `active-cluster`, exactly as a run would. A plan for a cluster
that is not defined in `config.yaml` is an error, not a plan; the check is a lookup in
already-loaded configuration and contacts nothing. A cluster fault is reported ahead of a
profile fault, so a mistyped cluster name is not reported as a missing profile beneath it.

### Stage applicability

`--profile` is inert through build, image push and chart test — it applies only
where charts are installed. So that a profile which cannot do anything is visible
rather than assumed, `--plan` labels every previewed stage with what the profile
does there:

```bash
gol deploy --plan --cluster dev --profile qa-example-1
```

```text
Plan for: gol deploy
  1. Build           built-in   → gol build (full pipeline)               (profile: not applicable)
  2. Push images     built-in   → builder.PushAll                            (profile: not applicable)
  3. Install charts  built-in   → install Helm charts to the target cluster  (profile: qa-example-1 — applied)
  4. Test charts     skipped    (--run-helm-tests not set)                   (profile: not applicable)
```

`test-charts` is `not applicable` by design: `helm test` runs against what is
already installed, so an override profile has nothing left to do by then.

The labels are additive — the override-profile preview below still renders in
full. Sub-command scoping applies to labelling as it does to the rest of the
plan, so `gol deploy chart --plan` labels only the install step.

Labels appear whenever the override-profile preview would render — that is, when
`--profile` is given **or** any override file resolves. A plan with no profile
and no override files is unchanged, as is a plan for which no cluster can be
resolved.

### Override-profile preview

When the previewed scope installs charts, `--plan` also prints, per chart, the
ordered override files that would become `helm -f` arguments and the values
those files merge to:

```bash
gol deploy --plan --cluster dev --profile qa-example-1
```

```text
Override profile: qa-example-1 (cluster: dev)
  applied in order: chart-overrides/dev/default/ then chart-overrides/dev/qa-example-1/

  pki-stack-config
    override files (helm -f order):
      1. chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]
      2. chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml [profile]
    merged values:
      pkiMode: selfsigned
```

Golem resolves the paths; Helm does all of the merging. The section is printed
whenever `--profile` is given or any override file resolves.
`--cluster` falls back to `active-cluster` from config, and `--profile default`
is legal and resolves to the default layer alone.

A merged value shown as `key: null` means that key is **deleted** from the
chart's own defaults — see [Writing override files](#writing-override-files).
Rendering it is the point: an override that changes a mode without nulling the
block it replaces still deploys successfully, with the stale block intact.

The preview shows the **merged override layers** — what the `-f` files add up to.
It is not Helm's final `.Values`, because the chart's own `values.yaml` is
coalesced in afterwards by Helm and is not part of the override tree. That
distinction matters when reading a `key: null`: the plan shows the deletion
*instruction*, and Helm applies it to the chart defaults at install time.

The preview is strictly read-only.

### Writing override files

A profile file is a **delta**: it should contain what differs from the `default`
layer, not a copy of it. Everything `default` sets and the profile does not
mention survives into the deploy — which is the source of both footguns below.

Use `--plan` to confirm what actually ships before deploying. It is read-only and
is the only way to see the layers resolved in order without installing anything.

#### How layers combine

Golem passes the resolved files to Helm as ordered `-f` arguments and Helm does
all of the merging. Its rules are not symmetric between maps and lists:

| Value type | Behaviour when a later layer sets it |
|------------|--------------------------------------|
| Map | **Deep-merged** key by key; keys the later layer omits survive |
| List | **Replaced wholesale** — never concatenated, never merged element-wise |
| Scalar | Replaced |

Both behaviours in one example. Given a `default` layer:

```yaml
hosts:
  - a
  - b
  - c
issuer:
  url: https://ca
  template: WebServer
```

and a profile layer:

```yaml
hosts:
  - z
issuer:
  template: Custom
```

Helm computes:

```yaml
hosts:
- z                      # list replaced — a, b and c are gone
issuer:
  template: Custom       # overridden
  url: https://ca        # survives; the profile never mentioned it
```

A list is therefore all-or-nothing: to add one entry to a list of five, the
profile must restate all six.

#### Deleting a value with `key: null`

⚠️ **This is the highest-risk part of the profile surface.** Because a profile is
layered on top of `default`, switching a mode without removing the block that
belongs to the old mode leaves that block in place. The deploy succeeds and exits
0 with a stale configuration.

Setting the key to `null` deletes it. Worked example, using the `pki-stack-config`
chart, whose own `values.yaml` ships an ADCS issuer block:

```yaml
# chart-overrides/dev/default/pki-stack-config-overrides.yaml
pkiMode: adcs
adcsIssuer:
  adcs:
    credentialsSecretRef: adcs-creds
```

```yaml
# chart-overrides/dev/selfsigned/pki-stack-config-overrides.yaml
pkiMode: selfsigned
adcsIssuer: null      # ← REQUIRED. Without this the stale block merges through.
```

Without the `null`, the values Helm computes still carry the ADCS block:

```yaml
adcsIssuer:
  adcs:
    credentialsSecretRef: adcs-creds   # stale — selfsigned mode does not use it
pkiMode: selfsigned
```

With it, the block is gone and only the intended mode remains:

```yaml
pkiMode: selfsigned
```

Nulls also work inside a map, to remove a single key rather than a whole block:

```yaml
adcsIssuer:
  url: null           # deletes only adcsIssuer.url; siblings survive
```

#### A null is cancelled by any later mention of the key

A `null` deletes a key only if **no later layer mentions that key**. A later map
replaces the null outright during the `-f` merge, so no deletion instruction ever
reaches Helm — and the chart's own defaults for that block are restored, even
though no override file names them.

With `adcsIssuer: null` in `default` and this in the profile:

```yaml
adcsIssuer:
  url: https://profile-ca
```

Helm computes:

```yaml
adcsIssuer:
  adcs:
    credentialsSecretRef: adcs-creds   # back, from the chart's own values.yaml
  url: https://profile-ca
pkiMode: adcs
```

`credentialsSecretRef` appears in **neither** override file, so an operator reading
both files sees nothing that explains the deployed result. If a profile needs both
a deletion and a replacement in the same block, null the block in the **profile**
layer rather than relying on a null in `default`.

`--plan` warns about this case. Whenever a later layer sets a nulled key, or
anything beneath it, the chart's section names the key and both files:

```text
    warning: adcsIssuer is set to null in chart-overrides/dev/default/pki-stack-config-overrides.yaml
      but set again in chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml, which cancels the deletion:
      Helm restores the chart's own defaults beneath adcsIssuer
```

The last line depends on the later value. A map brings the chart's defaults
back, as above. A scalar or a list replaces the key outright, so nothing beneath
it returns, and the warning says only that the key is replaced rather than
deleted.

It is a warning, not an error, because the configuration is legal and may be
what you meant. `--plan` cannot say *which* defaults come back, because the chart's
own `values.yaml` is outside what it resolves. The warning does not appear on a
real deploy, so run `--plan` before deploying a profile that uses `null`.

> The merge behaviour described in this section was verified against **Helm
> v4.3.1** — the version the [toolchain manifest](https://github.com/duplicateguid/golem/blob/main/toolchain/aqua.yaml)
> pins, and therefore the version the runner image ships and CI tests against —
> and against **Helm v3.16.3**, the oldest version the equivalence was verified
> against (Golem does not check or enforce a helm version). Both agree on every
> case above, including `key: null` deletion.
>
> Golem's `--plan` merge is checked against the real `helm` binary by the
> equivalence tests in `internal/chartprofile`, and CI runs them against the
> pinned version on every build, so a future Helm change that altered these
> semantics fails those tests rather than silently invalidating this page. Those
> tests previously skipped wherever `helm` was absent — including CI — which made
> this guarantee decorative. Run them yourself with
> `task helm-equivalence`.
>
> **The tier is deliberately not part of `task build-cli`.** CI enforces it
> strictly — a skip there is a failure, not a pass — so local validation does not
> also pay for a Helm container on every build. Its absence from the local
> validation path is a decision, not an oversight: do not re-add it on the
> assumption that it is unchecked. Run `task helm-equivalence` on demand if you
> are changing merge semantics, and let CI be the gate.

### Override-profile errors

The override tree is validated before anything is resolved, so these are hard
errors that surface ahead of any Helm invocation — never a warning and never a
silently skipped file.

**A profile that does not exist** names both identifiers and enumerates the
profiles that do exist for the cluster, so the profile names are discoverable at
the moment you are looking for one:

```text
profile "qa-exmaple-1" not found for cluster "dev"
  expected: chart-overrides/dev/qa-exmaple-1/
  available: default, weekly, selfsigned
```

**A profile that contributes nothing** — a directory that exists but holds no
override file for any known chart — is an error too. Naming a profile is a claim
that it does something.

**A file that belongs to no chart** is an error naming the file, with the chart
it was probably meant to be:

```text
override file "chart-overrides/dev/qa-example-1/pki-stak-config-overrides.yaml"
does not match any known chart (did you mean "pki-stack-config"?)
  known charts: other-chart, pki-stack-config
```

This last one is why the first two are not enough. One transposed character
makes that file match no chart, so it is skipped — while the profile still
applies to every *other* chart. The deploy succeeds, exits 0, and leaves
`pki-stack-config` on its own values, with the typo sitting in a file name
nobody re-reads. Every file in a layer directory must therefore resolve to a
known chart, including in `chart-overrides/<cluster>/default/` when no
`--profile` is given at all.

The known charts are the subdirectories of `helm-charts/`.

A real deploy runs the same validation as `--plan` and fails with the same error,
before anything is built, pushed or installed. This covers `gol deploy`,
`gol deploy charts` and `gol deploy chart <name>`. The one exception is
`gol deploy chart <name> --repo`. A chart installed from a Helm repository is
not in `helm-charts/`, so the known-charts check would reject its override file even
though the file is correct. That path therefore only checks that the named
profile directory exists and is not empty.

> **The whole tree is validated.** Every surface that installs from `helm-charts/`
> validates the whole override tree, not just the file for the chart it installs.
> A tree that also holds override files for charts installed with `--repo` (for
> example `chart-overrides/dev/default/collab-api-overrides.yaml` when `collab-api`
> is not in `helm-charts/`) fails `gol deploy`, `gol deploy charts` and
> `gol deploy chart <local-chart>`, exactly as it fails `--plan`. Such a file is
> indistinguishable from a typo.

To take ownership of a step, use the [`gol eject`](../eject/) subcommands.

### Progress Display

On a terminal, `gol deploy` shows its steps as a tree that updates in place: what is done, what is running and for how long, and what is still to come. The top line has the overall progress, and the last lines of output are shown below the tree. When the command ends, a summary with one line per step stays in the scrollback.

In CI, when the output is piped, and with `--verbose`, the output is printed line by line instead.

Errors that Golem logs during a deploy, including those from its build step, are printed with the rest of the output and saved in the [log file](#command-logging). In the tree view they appear in the lines below the tree. `--verbose` also shows warnings and debug messages.

Press `Ctrl+C` to stop. Golem waits for the running commands to end. Press it again to stop them at once.

#### When a Step Fails

Golem shows what failed, the file and line when the tool names them, the lines of code around it, the command that retries only the failed part, and the path of the full log:

```
  ✗ Build container images  3.0s · 3 of 4 images
    ├─ ✓ api                1.5s
    ├─ ✓ base               1.5s
    ├─ ✗ web                2.7s
    ╰─ ✓ worker             1.5s

╭─ web failed ───────────────────────────────────────────────╮
│ images/web/src/App.tsx:4:9                                 │
│ TS2322: Type 'string' is not assignable to type 'number'.  │
│                                                            │
│   3 │ export function App() {                              │
│ ▸ 4 │   const n: number = 'five'                           │
│     │         ^                                            │
│   5 │   return <p>{n}</p>                                  │
╰────────────────────────────────────────────────────────────╯

  Retry  gol build images web
  Log    logs/deploy-failure.log
```

Run [`gol explain`](../explain/) for an AI explanation of the failure.

#### Timeline Chart

`--timeline` prints a chart at the end that shows when each step ran, which helps to find what makes a deploy slow:

```bash
gol deploy --timeline --cluster staging
```

```
  Build projects          ━━━━━━━━━━━━━━━━━━━━━━━ 4.8s
    core                  ▆▆▆▆▆▆▆▆▆▆▆ 2.4s
    site                             ▆▆▆▆▆▆▆▆▆▆▆ 2.4s
  Build container images                         ━━━━━━━━━━━━━━ 3.1s
    base                                         ▆▆▆▆▆▆▆ 1.5s
    api                                                 ▆▆▆▆▆▆▆ 1.5s
                          0s        2s        4s        6s
```

To always print it, set `always-show-timeline: true` in your [config.yaml](../../configuration/config-yaml/).

## Subcommands

### `gol deploy images [name...]`

Push container images to all registries associated with the target cluster. When names are given, only those images are pushed. Without arguments, all discovered container images are pushed.

```bash
gol deploy images                        # push all
gol deploy images my-app                 # push only 'my-app'
gol deploy images my-app sidecar         # push 'my-app' and 'sidecar'
gol deploy images team/base/go           # push a nested image
gol deploy images --skip-build my-app    # push without rebuilding
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--container-dir` | string | `./images` | Path to the container directory |
| `--skip-build` | bool | `false` | Skip building; push previously built images only |

---

### `gol deploy chart <name>`

Install a single Helm chart to the target cluster via `helm upgrade --install`. This is the
atomic unit for chart deployment — the `install-charts` task calls this command for each chart.

#### Local Chart Deploy (default)

By default the chart archive is resolved from `artifacts/charts/<name>-<version>.tgz` using
the version computed from the current Git state.

When that archive does not exist yet, the repository's charts are built first — the same
packaging `gol build charts --skip-validation` performs — so a fresh checkout can deploy
in one step, just as `gol deploy images` builds before it pushes. The build only runs when
`helm-charts/<name>` exists, after the profile and cluster have been validated, and the command
fails if the build does not produce the expected archive. An existing archive is installed
as-is. Pass `--skip-build` to install a previously built archive only; a missing archive is
then reported as an error instead of built.

#### Remote Repository Deploy (`--repo`)

Use `--repo` and `--version` to install a chart directly from a configured Helm repository
instead of from local artifacts. The chart reference becomes `<repo>/<name>` and Helm fetches
it from the named repo.

The `--repo` name resolves from the [`remotes`](../../configuration/config-yaml/#remote-registries) section in `config.yaml`.
No remotes are configured by default. Use
[`gol config remote`](../config-remote/) to add, list, or remove remotes.

When deploying from a remote repository the CLI automatically:

1. **Registers the Helm repo** — if `remotes.helm.<name>` exists in config, runs
   `helm repo add <name> <url>` before installing (idempotent if already registered).
2. **Sets the Docker registry** — if `remotes.docker.<name>` exists in config, injects
   `--set global.registry=<url>` so the chart pulls images from the configured registry.
3. **Retries on stale index** — if Helm reports the chart version is not found in the local
   repo index, the CLI runs `helm repo update <repo>` and retries the install once.

#### Override Profiles

Override values are resolved from the profile tree under `chart-overrides/`, keyed by the
target cluster and the profile named with `--profile`:

```text
chart-overrides/<cluster>/<profile>/<name>-overrides.yaml
```

`<cluster>` comes from the `--cluster` flag or the `active-cluster` setting in config.
Two layers are resolved, in this order:

| Layer | Path | When |
|-------|------|------|
| `default` | `chart-overrides/<cluster>/default/<name>-overrides.yaml` | always |
| `<profile>` | `chart-overrides/<cluster>/<profile>/<name>-overrides.yaml` | when `--profile` names a profile other than `default` |

Each resolved file is passed to Helm as a separate `-f` argument, in that order. Golem
resolves paths; **Helm does all of the merging**. A profile file is a delta on top of the
default layer, not a copy of it. A chart that has no override file **in** a profile is
skipped and the deploy continues — the CLI prints each file it does apply, tagged with its
layer.

The override tree is validated before any Helm invocation, with the same errors
`--plan` reports for the same input (see
[Override-profile errors](#override-profile-errors)): an unknown profile, including the
`available:` enumeration; a profile with no override file for any known chart; and a
file that belongs to no chart. With `--repo`, only the profile **directory** is checked:
it must exist and must not be empty.

Maps deep-merge and lists are replaced wholesale, and removing a value inherited from
`default` requires an explicit `key: null`. See
[Writing override files](#writing-override-files) for the rules and worked examples.

See the [Helm test profiles guide](../../guides/helm-test-profiles/) for a complete
worked example: a repository tree with QA scenario profiles, previewed and deployed with
`--run-helm-tests`.

| Scenario | Files applied |
|----------|---------------|
| `--cluster dev` | `chart-overrides/dev/default/<name>-overrides.yaml` |
| `--cluster dev --profile qa-example-1` | the `default` file, then `chart-overrides/dev/qa-example-1/<name>-overrides.yaml` |
| `--cluster dev --profile default` | `chart-overrides/dev/default/<name>-overrides.yaml` (naming `default` is a no-op) |
| No cluster and no profile | No overrides applied |

Put ad-hoc values in `chart-overrides/<cluster>/<profile>/` and select them with
`--profile`.

```bash
# Local chart deploy
gol deploy chart my-chart --cluster dev                        # default layer only
gol deploy chart my-chart --cluster dev --profile qa-example-1  # default, then qa-example-1
gol deploy chart my-chart --timeout 10m                # custom timeout
gol deploy chart my-chart --namespace my-ns             # install into specific namespace
gol deploy chart my-chart --namespace my-ns --create-namespace  # create namespace if missing
gol deploy chart my-chart --skip-build                  # never build; archive must already exist

# Remote repository deploy
gol deploy chart collab-api --repo internal --version 1.0.0-alpha.22 --cluster dev
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--profile` | string | _(inherited)_ | Named override profile layered on top of the cluster's `default` layer |
| `--timeout` | string | `5m` | Helm install timeout (e.g. 5m, 10m, 30m) |
| `--repo` | string | | Helm repository name. Resolves from [`remotes`](../../configuration/config-yaml/#remote-registries) in config. Requires `--version`. |
| `--version` | string | | Chart version to install. Required when `--repo` is set. |
| `--skip-build` | bool | `false` | Do not build charts when the local chart archive is missing. Cannot be combined with `--repo`. |
| `--namespace`, `-n` | string | | Kubernetes namespace for Helm installation. Passed as `--namespace` to `helm upgrade --install`. |
| `--create-namespace` | bool | `false` | Create the namespace if it does not exist. Passed as `--create-namespace` to Helm. |
| `--cluster` | string | _(inherited)_ | Target cluster (determines override file and `--kube-context` for Helm). Defaults to `active-cluster`; the `--kube-context` follows the resolved cluster either way. |

Before installing, the command prints the target it resolved:

```text
Target: cluster dev (kube-context dev-admin@kubernetes, namespace from kube-context)
```

The `--kube-context` is passed whenever a cluster resolves — not only when `--cluster` is
typed — so an install can never take its override files from one cluster and its API
target from whatever the ambient kubeconfig happens to select. A resolved cluster with no
`kube-context` configured is refused rather than installed against an unknown target.

---

### `gol deploy charts`

Install all charts to the target cluster via the `install-charts` task. Helm tests are not
run by default. Pass `--run-helm-tests` to execute Helm tests after installation.

If no `helm-charts/` subdirectories are found the command prints a skip message and returns
successfully without invoking the task runner.

The generated `install-charts` task calls `gol deploy chart` for each chart except library charts, forwarding
`--cluster`, `--profile`, `--namespace` and `--create-namespace` to every invocation. `deploy charts` therefore resolves override
files exactly as the singular form does — it is the same code path, reached once per chart —
so a profile applies uniformly across the whole chart set. For the same reason a chart whose
archive does not exist yet is built first, as `gol deploy chart` does (see
[`gol deploy chart <name>`](#gol-deploy-chart-name)).

```bash
gol deploy charts                             # install all charts
gol deploy charts --cluster staging           # install all to staging
gol deploy charts --cluster dev --profile qa-example-1  # install all with a profile
gol deploy charts --run-helm-tests                 # install and run Helm tests
gol deploy charts -n my-ns --create-namespace      # install all into my-ns
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--run-helm-tests` | bool | `false` | Run Helm tests after chart installation |
| `--profile` | string | _(inherited)_ | Named override profile, forwarded to each `gol deploy chart` invocation |
| `--namespace`, `-n` | string | _(kube-context)_ | Namespace forwarded to each `gol deploy chart` invocation (and to `test-charts`) as `NAMESPACE_ARG` |
| `--create-namespace` | bool | `false` | Create the namespace if it does not exist, forwarded to each `gol deploy chart` invocation |

---

### `gol deploy profiles list`

List every override profile defined for a cluster — each directory under
`chart-overrides/<cluster>/` — with the number and names of the charts it has an override file
for. `default` is listed first and marked as always applied; every other profile is a delta
layered on top of it with `--profile`.

The cluster comes from `--cluster`, or `active-cluster` from config. A cluster that is not
defined in `config.yaml` is an error, as it is for a deploy. The command only reads the override
tree in the current directory and contacts nothing.

```bash
gol deploy profiles list                  # profiles for the active cluster
gol deploy profiles list --cluster dev    # profiles for a named cluster
```

```text
Override profiles for cluster "dev" (chart-overrides/dev/):

  default      3 charts   (pki-stack-config, pki-stack-crds, pki-stack-operator) [always applied]
  selfsigned   1 chart    (pki-stack-config)
  weekly       2 charts   (pki-stack-crds, pki-stack-operator)
```

---

### `gol deploy s3-assets`

Sync a local directory to the cluster's S3 bucket.

```bash
# Bucket and region are read from the cluster's s3-config ConfigMap
gol deploy s3-assets --cluster staging \
  --source-dir artifacts/s3-staging/content-core/ \
  --target-prefix airflow-dags/content-core/

# With an explicit bucket and an extra exclude
gol deploy s3-assets --cluster staging \
  --source-dir artifacts/s3-staging/content-core/ \
  --target-prefix airflow-dags/content-core/ \
  --bucket my-bucket \
  --exclude '*.pyc'
```

The bucket is `--bucket`, then `clusters.<name>.s3.bucket`, then the `S3_BUCKET` key of the
`s3-config` ConfigMap. The region is `--region`, then `clusters.<name>.s3.region`, then the
`AWS_REGION` key of the same ConfigMap, then the AWS default chain.

| Order | Credential source |
|------:|-------------------|
| 1 | `--s3-access-key` / `--s3-secret-key` |
| 2 | `clusters.<name>.s3.access-key` / `.secret-key` |
| 3 | AWS default credential chain (environment, SSO and other SDK defaults) |

The access key and secret key must be supplied together; supplying only one is an error.
`*.dist-info/*`, `.lock` and `__pycache__/*` are always excluded.

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--source-dir` | string | _(required)_ | Local directory to sync |
| `--target-prefix` | string | _(required)_ | S3 key prefix |
| `--bucket` | string | _(resolved as above)_ | S3 bucket name |
| `--region` | string | _(resolved as above)_ | AWS region |
| `--exclude` | string list | | Additional exclude patterns (repeatable) |
| `--delete` | bool | `true` | Remove S3 objects that are not present locally |
| `--s3-access-key` | string | _(cluster config)_ | S3 access key |
| `--s3-secret-key` | string | _(cluster config)_ | S3 secret key |

## Examples

### Deploy to Active Cluster

```bash
# Uses the active-cluster from config.yaml
gol deploy
```

### Deploy to a Specific Cluster

```bash
gol deploy --cluster staging
```

### Deploy Without Validation

```bash
gol deploy --skip-validation --cluster production
```

### Deploy and Run Helm Tests

```bash
gol deploy --run-helm-tests --cluster staging
```

## Cluster Configuration

```yaml
clusters:
  staging:
    kube-context: staging-admin@kubernetes
    registries:
      - registry.example.com
```

See [Cluster Configuration](../../configuration/cluster-config/) for the full format.

## Command Logging

Every `gol deploy` invocation (including subcommands) automatically saves its full output to a log file in the `./logs/` directory. Two files are maintained per invocation:

| File | Description |
|------|-------------|
| `logs/deploy-success.log` | Output from the last **successful** deploy |
| `logs/deploy-failure.log` | Output from the last **failed** deploy |

Each log file includes a header block:

```
=====================================
Golem Deploy Log
Command: gol deploy --cluster staging
Status:  SUCCESS
Date:    2026-03-12T23:30:00Z
=====================================
```

The `logs/` directory is added to `.gitignore` by `gol generate all`.

## See Also

- [`gol build`](../build/) — Run just the build pipeline
- [`gol test`](../test/) — Run Helm tests independently
- [`gol publish`](../publish/) — Publish artifacts without deploying
- [Cluster Configuration](../../configuration/cluster-config/) — Configure target clusters
