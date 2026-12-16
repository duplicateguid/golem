+++
title = "Toolchain manifest (aqua.yaml)"
description = "The aqua.yaml that pins the exact toolchain the tools plugin installs and the golem-runner image bakes, guarded to stay inside the version ranges Golem core supports."
icon = "checklist"
date = "2026-08-14T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 421
+++

The **toolchain manifest** is the [aqua](https://aquaproj.github.io) `aqua.yaml`
that pins the **exact versions** of the tools Golem works with. It is what gets
*installed*: the opt-in `tools` plugin installs from it on a workstation, and the
[CI runner image](../ci-runner-image/) bakes from it.

Golem **core does not read it**. Core holds only a table of
**minimum supported versions** (for example mintaka `>=1.2.0`; there is no
upper bound) for the few tools it cannot work without, and checks whatever is on
`PATH` against them — see
[mandatory tool preflight](../mandatory-tool-preflight/#supported-versions).
For each of those the manifest picks one version at or above the minimum; a guard
keeps it there.

| Concern | Owner |
| --- | --- |
| Which tools core requires, and which versions are supported (ranges) | Golem core — `internal/preflight/toolreq` |
| Which exact version gets installed (pins) | This manifest |
| Installing on a workstation | The [`tools` plugin](/docs/plugins/tools/) (`gol plugin install tools && gol tools install`), which embeds this manifest and merges it into the user's aqua global config |
| Installing in CI | The [golem-runner image](../ci-runner-image/), at build time |

- **Directory:** `projects/golem-tools/manifest/`
  - `aqua.yaml` — this manifest
  - `registry.yaml` — the [Golem aqua registry](https://github.com/duplicateguid/golem/blob/master/projects/golem-tools/manifest/README.md)
  - `aqua-policy.yaml` — the aqua policy that allowlists that registry
  - `aqua-version.txt` — the aqua version its consumers install (`v2.66.1`); see
    [aqua onboarding](../aqua-onboarding/#which-aqua-version-gets-installed)
  - `aqua-min-version.txt` — the oldest aqua the `tools` plugin accepts on a
    workstation (`v2.47.0`: the first that can verify every pinned package,
    for example the cosign bundles of syft and yq). The plugin never replaces
    an existing aqua; an older one is told to run `aqua update-aqua`.
    `aqua-version.txt` may never be below it. Raise it when a standard registry
    ref bump starts relying on a newer aqua.
- **Owners:** the `tools` plugin and the golem-runner image.

## Registries

```yaml
registries:
  - type: standard
    ref: v4.583.0        # aqua's public standard registry
  - type: local
    name: golem
    path: registry.yaml  # Golem custom registry, next to aqua.yaml
```

The `local` registry is resolved relative to `aqua.yaml`, so `aqua.yaml`,
`registry.yaml` and `aqua-policy.yaml` are always installed together — into
`/opt/aqua/config/` in the runner image. On a workstation the `tools` plugin
writes `registry.yaml` as `golem-registry.yaml` beside the user's aqua global
config instead, and adds a `golem` entry naming it to the global config and the
aqua policy.

## Tiers

Every package carries exactly one tier tag, using aqua's native `tags` field:

| Tier | Tools | Meaning |
| --- | --- | --- |
| `required` | task, syft, grype, mintaka | Core's preflight checks them against its own minimums. |
| `optional` | docker, helm, kubectl, jq, yq, gh, hauler | Core does not check them. A command that needs docker, helm, kubectl, gh or hauler [says so](../mandatory-tool-preflight/#missing-binary-at-execution-time) when it cannot run it. |

The runner image bakes both tiers (mintaka in its own, token-gated step), and
`gol tools install` installs every installable package of both into the
user's aqua global config. `docker` stays in the manifest, so that the runner
image bakes its CLI, but is **check-only** for the plugin: it is never installed
on a workstation, and a missing docker is pointed at the
[Docker Engine/Desktop install docs](https://docs.docker.com/engine/install/).

Nothing in the manifest is left for you to opt into. Core's
`gol preflight --list-mandatory` flag lists the required tools (see
[ADR: core checks required tools and never installs them](../../adrs/required-tools-are-checked-not-installed/)).

## Operations

Every required package additionally carries one or more *operation* tags
(`build`, `test`, `sbom`, `scan`, `deploy`, `publish`, `version`) saying which
units of Golem work need it. Like tiers, they ride in aqua's `tags` field and
are ignored by aqua itself. An optional package carries none. helm also carries
a `charts` tag, which is not an operation: it is the selector
`.github/scripts/provision-helm.sh` installs helm by.

Core's [operation scoping](../mandatory-tool-preflight/#operation-scoping)
does **not** read these tags any more: the operations each tool is required for
are declared in core's own `toolreq` table, next to its range. The tags here are
kept identical to that table by the guard described under
[Pins and minimums](#pins-and-minimums).

### Current membership

| Package | Registry | Tier | Operations |
| --- | --- | --- | --- |
| `go-task/task` | standard | required | build, test, deploy, publish |
| `anchore/syft` | standard | required | sbom |
| `anchore/grype` | standard | required | scan |
| `mintaka@v1.2.0` | Golem | required (also tagged `private`) | version |
| `docker/cli` | standard | optional | — |
| `helm/helm` | standard | optional (also tagged `charts`) | — |
| `kubernetes/kubernetes/kubectl` | standard | optional | — |
| `jqlang/jq` | standard | optional | — |
| `mikefarah/yq` | standard | optional | — |
| `cli/cli` (gh) | standard | optional | — |
| `hauler-dev/hauler` | Golem | optional | — |

> **mintaka checksum/cosign is intentionally OFF.** `duplicateguid/mintaka`
> is an **internal** (non-public) repo, so aqua downloads the asset through the
> authenticated GitHub API (`AQUA_GITHUB_TOKEN`) but fetches the checksum/cosign
> **sidecars** over the *unauthenticated* public URL, which returns an HTML login
> page (re-verified at v1.2.0: `aqua update-checksum` fails with "error during
> PEM decoding"). aqua-native verification is therefore inert for now; the
> manifest carries **no `checksum:` block** for mintaka (aqua's default-off).
> The cosign metadata lives in `registry.yaml`, correct and ready, and switches
> on automatically once the release assets are public/auth-fetchable (tracked
> as a separate follow-up). See the inline comment
> in `aqua.yaml` — do not silently enable it before the assets go public.
>
> mintaka also carries an extra non-tier **`private`** tag (ignored by tier
> resolution). It exists so the [CI runner image](../ci-runner-image/) build can bake
> the public tools of both tiers without a token
> (`aqua install --all --exclude-tags private`) and attempt the
> private mintaka separately. The optional `aqua_github_token` secret is also
> used by the public install when present, to authenticate
> `gh attestation verify` and avoid GitHub API rate-limit 403s; builds
> without it still work.

## Pins and minimums

Versions here are pinned **exactly**, so an install is deterministic. Core does
not enforce these pins: for the tools it checks it enforces the **minimum** each
pin sits at or above. A developer whose `syft` is `1.50.0` meets the minimum
(`>=1.46.0`) and is not asked to move to the pin; a `syft` `1.45.0` is below it
and is.

Three rules hold the manifest and core together, and a repository guard
(`tests/integration/guard_toolchain_manifest_ranges_test.go`, no network)
enforces them:

1. **Every required pin is at or above core's minimum** for that tool. The image
   can therefore never bake, and the plugin never install, a version this CLI
   rejects.
2. **The required tier's binaries are exactly core's required set.** A tool
   cannot be checked by core without being pinned here, or pinned in the
   required tier without being checked.
3. **Each required tool declares the same operations** here and in core's
   table, and no optional package is scoped to one.

So bumping a pin to any version at or above the minimum is a manifest-only
change. Pinning a required tool below the minimum fails the guard until core's
minimum moves too — which is a change to what Golem supports, and belongs in a
Golem release.

{{% alert context="info" %}}
A minimum is the oldest version that works, not a pin: mintaka's minimum is **1.2.0**, the first
release without background auto-update, which in 1.1.x overwrote aqua's pinned
copy. gh is not one of core's tools, but `gol update` still needs
**2.66.0** or newer: every earlier
release panics in `gh attestation verify` on the bundles GitHub's API now
returns. The updater enforces that floor itself, and a unit test keeps it from
being lowered.
{{% /alert %}}

### Why core checks at runtime at all

Because an install from this manifest is only one of the ways a tool reaches
`PATH`. The check exists for every other way — a baked CI image built from an
older manifest, a developer's `~/.local/bin`, an ARC pod image shipping whatever
version is current. And in CI nothing is ever installed at gate time, so only
the runtime check protects the one environment where it hard-fails.

### syft and grype: one pin, written in several places

The security tooling is the one part of this manifest that CI *also* pins, and
for a long time the two pins disagreed. The manifest pinned `anchore/syft@v1.18.1`
and `anchore/grype@v0.87.0` while four workflows installed and asserted syft
`1.46.0` — 28 minor versions apart, both sides internally consistent, both green,
and nothing comparing the two numbers.

The published SBOM was therefore produced by a syft the shipped binary does not
pin, and a developer running `gol build sbom` locally got a different package
set from the same tree. The grype half was worse than "different matching logic":
`v0.87.0` reports `Supported DB Schema: 5`, and Anchore end-of-lifed the v5
vulnerability feed on **2026-03-06**. `grype db update` still exits 0 against it,
returning a database built 2026-03-09 and saying nothing. Measured on the Golem
tree itself, the old pin found **0** vulnerabilities where the current one found
**1**. It did not report differently; it reported clean.

**These two pins move together.** grype consumes syft's SBOM and links a specific
syft release, which `grype version` reports as `Syft Version:`. A mismatched pair
does not error — it reads the newer document through an older model and resolves
fewer packages. If the pair cannot be satisfied, escalate rather than converging
halfway. Core keeps the coupling in its ranges too: the syft and grype minimums
are the pair above.

Where the version is written, and what keeps each copy honest:

| Site | How it gets the version |
| --- | --- |
| `projects/golem-tools/manifest/aqua.yaml` | The pin — **the source of truth**. |
| `build_golem.yml`, `build_docker.yml` | Installer input is a literal (an Actions `with:` cannot read a file); verification reads the manifest via `.github/scripts/assert-security-tool-versions.sh`. |
| `golem-build-docker.yaml`, `golem-build-projects.yaml` | One `SYFT_VERSION` env var per file, feeding both the installer and the check. These are called by other repositories, so `actions/checkout` fetches the *caller's* tree and the manifest is not on disk. |

Because those literals are unavoidable, a guard enforces agreement rather than
requesting it in a comment:

- **`.github/scripts/assert-security-tool-versions.sh`** compares the binary
  `PATH` actually resolves against the manifest pin, and for grype additionally
  asserts that the syft it embeds is the pinned syft. It reports the resolved
  path, because both tools are invoked by **bare name** — pinning the installer
  and running the pinned binary are different claims, and only the second one
  matters to the SBOM. `--tool` is mandatory: an absent tool is a failure, not a
  skip.
- **`tests/integration/guard_security_tool_pins_test.go`** parses the manifest
  and every workflow and fails when any declared pin disagrees, when a workflow
  asserts against a hardcoded version instead of a declared one, or when a
  workflow that *can* read the manifest doesn't.

To bump syft or grype: move **both** entries here, update the `syft-version` /
`SYFT_VERSION` literals in the workflows, and check that the pinned
`aqua-registry` ref still resolves the new versions on a clean environment — an
unverified bump breaks `aqua install` where nobody is watching. The guards will
tell you if you forget a site, or if the new pin falls below core's minimum. Renovate
proposes the pair, with the workflow literals, as one pull request (see
[How pins get bumped](#how-pins-get-bumped)). Its group cannot invent a
counterpart that does not exist yet, so a syft-only proposal is the cue to
check the pair, not to merge.

## How pins get bumped

Renovate proposes the bumps. Custom regex managers in `.github/renovate.json`
track every pin of the toolchain and of the runner image:

| Site | What is tracked | Pull request |
| --- | --- | --- |
| `aqua.yaml` `packages:` | Every public `owner/repo@<version>` package. jq's `jq-` tag prefix is kept. | `toolchain` group (majors separate) |
| `aqua.yaml` `registries:` | The standard registry `ref:`, annotated `# renovate: depName=aquaproj/aqua-registry` | `toolchain` group (majors separate) |
| `containers/golem-runner/Dockerfile` | Every `ARG NAME=<version> # renovate: depName=<owner/repo>` line | See below |
| `projects/golem-tools/manifest/aqua-version.txt` | aqua's version | `toolchain` group; aqua majors with `ARG AQUA_VERSION` |
| `.github/workflows/*.yml` | The `syft-version:` / `SYFT_VERSION:` literals | `toolchain` group; syft majors with grype |

Toolchain pins leave the org-wide "all dependencies" group and share one
`toolchain` pull request for minor, patch, digest and pin updates. Major
updates are never part of it: each stays a separate pull request, except that
three small group rules keep the pins that must move together in step when a
major lands:

- **syft and grype**, with the workflows' syft literals.
- **aqua**: `aqua-version.txt` and the Dockerfile's `ARG AQUA_VERSION`, which
  `check-aqua-version-drift.sh` requires to match.
- **aqua-installer**: the Dockerfile's `ARG AQUA_INSTALLER_VERSION` and the
  workflows' `aquaproj/aqua-installer` action.

Renovate does not bump the `go` (or `toolchain`) directive in any `go.mod`: it
must follow the Go build image in `.github/go-build-image/Dockerfile`, and a
directive newer than that image breaks CI.

**The `golem` registry's packages are bumped by hand.** mintaka is private, and they have no `owner/` prefix, so the managers never
extract them. hauler is public, but its definition is the hand-written
`registry.yaml` entry, whose asset templates must be re-verified against each
release, so a package rule disables it.

Renovate proposes; the guards decide. A proposal that falls below core's minimum
for a required tool fails `guard_toolchain_manifest_ranges_test` (see
[Pins and minimums](#pins-and-minimums)). Moving a minimum is a change to what
Golem supports, so it belongs in a Golem release, not in a Renovate merge. The
org configuration disables major updates. A bump of the registry `ref:` can change a package's asset templates, so
for that one the runner image build and its
[smoke test](../ci-runner-image/#smoke-test) are the check. Every merged bump means a
[runner image rebuild](../ci-runner-image/#rebuild-procedure).

`tests/integration/toolchain_renovate_test.go` applies the managers' own regexes
to these files the way Renovate does. It fails when a pin is not tracked, is
tracked twice, or when a `golem`-registry package is left enabled. It also fails when
coupled pins would land in different pull requests. A regex manager fails
silently otherwise: a pin it stops matching drops off the Dependency Dashboard
and ages.

## Adding a new tool

Pick the tier first. A tool is `required` only when Golem core cannot work
without it; a tool that some commands need is `optional`.

Either way, pin it in `aqua.yaml` at an **exact** version, using the package's
*canonical* registry name (kubectl is `kubernetes/kubernetes/kubectl`; the alias
`kubernetes/kubectl` makes aqua miss its registry cache). An internal package
gets `registry: golem` and is first declared in
[`registry.yaml`](https://github.com/duplicateguid/golem/blob/master/projects/golem-tools/manifest/README.md).
Add the binary to the expectations in `manifest/manifest_test.go`, extend the
membership table above and rebuild the
[runner image](../ci-runner-image/#rebuild-procedure).

For an `optional` tool:

1. Tag it `optional`, with no operation tag.
2. If it is public, list its binary in `OPTIONAL_PUBLIC_CMDS` in
   `containers/golem-runner/tests/smoke.sh`, so the image is checked to run it.
3. If a Golem command runs it, give it a remedy in
   `internal/toolexec/toolexec.go` and pass the failure of the call through
   `toolexec.Explain`.

For a `required` tool, which changes what Golem supports and so starts in core:

1. Add a row to the table in `internal/preflight/toolreq/toolreq.go`: the
   binary, the operations that need it, `Min` (the only bound: there is no upper
   limit, and a newer version is never flagged), and the upstream repository, tag
   format and release-asset pattern the remediation hint renders.
2. Add a version probe for the binary to `toolVersionProbes` in
   `internal/preflight/toolversion.go`. Tools agree on neither the flag nor the
   output shape, so each one needs a documented strategy. A test fails the build
   when a required tool has no probe.
3. If the tool is needed by a command that is not yet mapped, add or refine its
   entry in `commandOperations` (`cmd/preflight_operations.go`); see
   [mandatory tool preflight](../mandatory-tool-preflight/#operation-scoping).
4. Tag it here `required` plus its operations, at a version at or above the new
   minimum:
   ```yaml
   - name: owner/repo@v1.2.3
     tags:
       - required
       - build
       - test
   ```
5. Document the minimum in
   [mandatory tool preflight](../mandatory-tool-preflight/#what-it-checks).

The manifest-range guard fails until steps 1 and 4 agree, operations included.
`projects/golem-tools/manifest/README.md` summarises the same rules next to the
files.
