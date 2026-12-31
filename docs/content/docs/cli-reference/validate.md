+++
title = "gol validate"
description = "Validate Helm charts and run security scans."
icon = "verified"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-26T00:00:00+00:00"
draft = false
toc = true
weight = 265
+++

## Synopsis

```bash
gol validate [command] [flags]
```

## Description

Run validation checks on your project. Without a subcommand, `gol validate`
runs all applicable validations: Helm chart validation followed by security
scans.

### Plan preview

Each validation step (`validate-charts`, `validate-security`) resolves to a
user-owned [Taskfile](https://taskfile.dev) task of the step's name when one is
defined (in the root `taskfile.yml` or a flattened include), else the built-in
default runs. `validate-charts` is shared with the build pipeline's pre-build
validation, so an override applies to both.

`--plan` (alias `--dry-run`) previews the resolution without executing: each
step is labelled **built-in** vs **task**, and overriding steps show the exact
`task <name>` invocation and the taskfile that defines the task.

```bash
gol validate --plan              # show built-in vs task per step (no run, no write)
gol validate security --plan     # preview only the security step
```

> `validate-charts` and `validate-security` are
> not `gol eject task` targets. To override one, define a task of that name
> yourself, in the root `taskfile.yml` or in a flattened include such as the
> [`gol eject`](../eject/) override file `golem-tasks.yaml`.

The plan flags are available on `validate` and each sub-command:

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--plan` / `--dry-run` | bool | `false` | Show whether each step runs a built-in default or an overriding task, then exit without executing |

## Subcommands

### `gol validate charts`

Validate all Helm charts using a Docker container that runs linting, template checks, and static analysis (Semgrep, kubeconform).

The command fails when a chart does not lint or render, when `kubeconform` rejects a rendered resource, or when a
Semgrep rule of severity ERROR matches the chart sources, the rendered resources (dependency subcharts included) or the
repository. INFO and WARNING findings are printed without failing,
even though Semgrep labels them "Blocking". The ERROR scans write JSON and SARIF reports to
`artifacts/semgrep/`. The rules, and how `.semgrepignore` applies to them, are described in the
[golem-helm-build README](https://github.com/duplicateguid/golem/blob/main/images/golem-helm-build/README.md#what-fails-validate).

```bash
gol validate charts
gol validate charts --helm-image my-registry/golem-helm-build:latest
gol validate charts --helm-image golem-helm-build:local --pull-policy never
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--helm-image` | string | *(built-in default)* | Docker image used to validate Helm charts |
| `--pull-policy` | string | `always` | Docker pull policy for the golem-helm-build image (`always`, `missing`, `never`) |
| `--skip` | bool | `false` | Skip chart validation entirely |

When `--helm-image` is omitted, validation uses the default image with its host
replaced by `registries.pull`, including when run through `gol validate` or
the build pipeline. An explicit `--helm-image` is used unchanged, even when it
names the original built-in default.

---

### `gol validate security`

[Scan for vulnerabilities](../../guides/scan-for-vulnerabilities/) shows how to read, fix and ignore what it finds.

Run security scans using the locally-installed [Grype](https://github.com/anchore/grype) binary. Results are written in SARIF format.

The scan reads `artifacts/sboms/`, and which cataloguer it uses depends on what that directory reports:

| SBOM directory | Behaviour |
|----------------|-----------|
| Contains SBOMs | Each SBOM is scanned individually, through its [scan SBOM](#which-file-grype-reads) when usable |
| Empty, or does not exist | Falls back to scanning the filesystem |
| Exists but cannot be listed (permission error, not a directory, I/O error) | **Fails.** Nothing is scanned |

The filesystem scan leaves out the `scan.exclude` paths of your
[`config.yaml`](../../configuration/config-yaml/#scan-exclusions) (by default `.git/` and the
reports) and of the repository, linked worktrees, `test-results/` folders, stale build output
and a project's [pnpm store](../build/#the-pnpm-store) when it only caches what is installed
elsewhere in the repository, the same as the repository SBOM does: see
[what a repository scan skips](../build/#what-a-repository-scan-skips). An `exclude:` list in
`.grype.yaml` is replaced by these paths, so move its entries to
[`scan.exclude`](../../configuration/golem-yaml/#scan-exclusions). A scan of SBOMs excludes
nothing: the paths were left out when each SBOM was built.

The last row is deliberate. A filesystem scan makes Grype catalogue the tree with its *own embedded* Syft rather than the pinned Syft that produces SBOMs, so falling back on a directory that could not be read would silently change the cataloguer while still reporting success. An unreadable directory is a configuration error, and it is reported as one.

Both outcomes log the mode that ran — and, when falling back, the reason.

```bash
gol validate security
gol validate security --record-dir ./scan-records
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--record-dir` | string | *(`scans` in the config directory)* | Directory to save the [record of the scan](#the-saved-record) in, also in CI |

Output location: `artifacts/sarif/security/`

#### The saved record

What the scan found is also saved, as one line per scan in a file for the repository, which
[Scan Files](../../configuration/scan-files/) describes. The scan in `gol validate` is saved too.

| | Saved in |
|---|---|
| On your machine | `scans` in the config directory, unless [`save-stats`](../../configuration/config-yaml/#fields) is `false` |
| In CI | Nowhere |
| With `--record-dir <dir>` | `<dir>`, in CI and with `save-stats: false` too |

For this, Grype also writes its JSON report, which is deleted after it was read. The table, the
SARIF reports and the exit code stay the same. The JSON reports take disk space, so when a scan
does not finish while it is being saved, `gol` deletes them and runs that scan again without one.
The result of the second run counts, and that target is not saved. This happens to a scan that
fails for any other reason than its findings too, and a filesystem scan then prints its output
twice. A scan that fails because of `fail-on-severity` in `.grype.yaml` is saved too. When the
record cannot be saved, the scan goes on, and `--verbose` shows why.
A scan that you stop, with Ctrl+C for example, is neither run again nor saved.

#### Which file grype reads

SBOMs are discovered among the files directly in `artifacts/sboms/`; the `scan/` folder below it
is not searched. For each `<stem>.spdx.json`, grype reads
`artifacts/sboms/scan/<stem>.syft.json`, the [scan SBOM](../build/#the-scan-sbom) written beside
it, which lets grype drop Go advisories for code that is not linked in (syft 1.48.0 or newer and
grype 0.116.0 or newer).

The scan SBOM is used only when it lists the same package ids, each with the same package URL
(purl), as the SPDX file. When it is missing, cannot be read or does not match, grype reads the
SPDX file instead and the scan logs a warning that Go findings may include vulnerable code that is
never reached. The SARIF report is named after the SPDX file either way.

A Go finding from a scan SBOM is located at the binary it was found in.

#### Scan provenance in every SARIF report

The log expires with the job; the SARIF does not. So every report also records which cataloguer produced its findings, in the SARIF run's property bag (`runs[].properties.golemScanProvenance`):

```bash
jq '.runs[].properties.golemScanProvenance' artifacts/sarif/security/*.sarif
```

| Field | Meaning |
|-------|---------|
| `schemaVersion` | Version of this record's shape (currently `1`) |
| `golemVersion` | Version of the `gol` that ran the scan, or `unknown` |
| `scanMode` | `sbom` or `filesystem` |
| `cataloguer` | `syft` (the SBOM names syft as its producer), `grype-embedded-syft` (filesystem mode: the syft compiled into grype, whose version follows the grype release in `runs[].tool.driver.version`), or `unknown` (the SBOM does not name syft; see `sbomCreators`) |
| `fallbackReason` | Filesystem mode only: why the scan fell back |
| `exclusions` | Filesystem mode only: `applied` says whether paths were left out of the scan, `count` how many files and folders, and `userAdded` how many of those were left out only because you added them to `scan.exclude` in your own [`config.yaml`](../../configuration/config-yaml/#scan-exclusions), so a scan elsewhere may report findings in them. They are `false`, `0` and `0` when nothing was excluded, including when grype ignores exclusions because of the repository path |
| `sbom` | SBOM mode only: the discovered (SPDX) SBOM, relative to the repository root |
| `scannedSbom` | SBOM mode only: the file grype read, relative to the repository root: the scan SBOM, or the same file as `sbom` on fallback |
| `sbomCreators` | SBOM mode only: the SBOM's SPDX `creationInfo.creators`, verbatim |
| `syftVersion` | SBOM mode only: the syft version that produced the SBOM, or `unknown` if the SBOM does not name it |
| `pinnedSyftVersion` | The minimum syft this Golem supports (the lower bound of `supportedSyftRange`, e.g. `1.46.0`), for comparison with `syftVersion`. |
| `supportedSyftRange` | The syft version range this Golem supports, e.g. `>=1.46.0` (a minimum only, with no upper bound) |

An SBOM produced by a syft outside `supportedSyftRange` (or one that does not say which syft produced it) is scanned, but logged as a warning and recorded as such. If the record cannot be written into a report — grype's output is not valid SARIF, or the SBOM cannot be read — the scan **fails**; it never leaves an unattributed report behind a green run.

## Examples

### Validate Helm Charts

```bash
gol validate charts
```

### Run Security Scan

```bash
gol validate security
```

### Skip Validation (useful in build pipeline)

```bash
gol build --skip-validation
```

## See Also

- [`gol build`](../build/) — Full build pipeline (includes validation)
- [`gol build charts`](../build/) — Build Helm charts (includes validation)
