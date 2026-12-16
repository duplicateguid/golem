# Golem toolchain manifest

The exact versions of the external tools Golem works with, written as an
[aqua](https://aquaproj.github.io) configuration.

| File | What it is |
| --- | --- |
| `aqua.yaml` | The manifest: every managed tool, pinned to an exact version and tagged `required` or `optional`. A required package also carries the operations it is needed for (`build`, `test`, `sbom`, `scan`, `deploy`, `publish`, `version`) and, for a token-gated tool, the `private` marker. helm's `charts` tag is the selector `.github/scripts/provision-helm.sh` installs by. |
| `registry.yaml` | The Golem custom aqua registry (`golem`) for tools aqua's standard registry cannot resolve: mintaka and hauler. |
| `aqua-policy.yaml` | The aqua policy that allowlists the local `golem` registry. aqua v2 rejects it otherwise ("this package isn't allowed", code 002). |
| `aqua-version.txt` | The aqua version that installs this manifest — one `vX.Y.Z` line. It is the only aqua pin in the repository. |
| `aqua-min-version.txt` | The oldest aqua the `tools` plugin accepts on a user's machine — one `vX.Y.Z` line. The plugin never replaces an existing aqua; an older one gets an `aqua update-aqua` instruction. The reasoning is in `manifest.go`; `manifest_test.go` fails if `aqua-version.txt` is below it. |
| `manifest.go` | The Go package that embeds the files above into the `tools` plugin binary (`go:embed` cannot reach a parent directory, so the data dir is its own package). |

`aqua.yaml` and `aqua-policy.yaml` name the registry by a path relative to
themselves (`path: registry.yaml`), so the three YAML files must always be
installed together in one directory.

Every package carries exactly one tier tag:

| Tier | Tools | Meaning |
| --- | --- | --- |
| `required` | task, syft, grype, mintaka | Core's preflight checks them (core says "mandatory" in `gol preflight --list-mandatory`). |
| `optional` | docker, helm, kubectl, jq, yq, gh, hauler | Core does not check them. A command that needs docker, helm, kubectl, gh or hauler says so when it cannot run it. |

The runner image bakes both tiers, and `gol tools install` installs both.

docker is the one package the plugin never installs: it stays here so the
runner image bakes the CLI, but `gol tools` only checks it
(`externalPackages` in `manifest.go`).

## Who reads it

- **The `tools` plugin** ([`projects/golem-tools`](../README.md))
  embeds it and installs from it: `gol tools install`. See
  [the plugin docs](../../../docs/content/docs/plugins/tools.md).
- **The golem-runner CI image**
  ([`containers/golem-runner`](../../../containers/golem-runner/README.md))
  bakes it. The root taskfile's `stage-artifacts` task copies the three YAML
  files into the build context, and the image installs them under
  `/opt/aqua/config` with `AQUA_GLOBAL_CONFIG` and `AQUA_POLICY_CONFIG` pointing
  there. `containers/golem-runner/tests/verify-manifest-current.sh` fails
  any image whose baked files or aqua differ from this directory.
- **CI provisioning scripts** in `.github/scripts` read pins from it, so
  workflows install the same versions the image bakes: `task-version.sh`,
  `provision-helm.sh`, `provision-jq.sh`, `assert-security-tool-versions.sh`
  and `aqua-version.sh` (which reads `aqua-version.txt`).

## What core does not do

The `gol` CLI does **not** embed, sync or read these files, and it never
installs tools. Instead it declares, per required tool, the
**minimum** version it supports in
[`projects/golem/internal/preflight/toolreq`](../../golem/internal/preflight/toolreq/toolreq.go),
for example syft `>=1.46.0`. Its preflight checks the tools it finds on `PATH`
against those minimums; a newer tool is never flagged.

## How the two are kept in step

`projects/golem/tests/integration/guard_toolchain_manifest_ranges_test.go`
fails the build when any of these is not true:

- Every `required` pin here lies inside core's requirement for that binary.
- The set of `required` binaries equals the set of binaries in `toolreq`.
- Each tool has the same operations here and in `toolreq`.
- No `optional` package is scoped to one of core's operations.
- helm's `charts` tag selects helm alone.

The runner image's smoke test lists the optional public tools itself, because
core cannot list them; `runner_smoke_test.go` keeps that list equal to the
`optional`, non-`private` packages here.

A pin must stay at or above core's minimum for that binary; the image would
otherwise fail its own preflight.

## Changing a pin

Renovate proposes most bumps: every public package here, the standard registry
ref, `aqua-version.txt` and the runner image's annotated Dockerfile `ARG`s (see
`.github/renovate.json` and
[How pins get bumped](../../../docs/content/docs/ci-cd/aqua-manifest.md#how-pins-get-bumped)).
`golem` registry packages are bumped by hand. Either way:

1. Edit the version in `aqua.yaml` (and `registry.yaml` for a `golem` package).
   Keep the coupled syft/grype pair moving together.
2. If a standard registry ref bump makes a pinned package rely on a newer aqua
   feature (the aqua-registry release notes say "requires aqua vX"), raise
   `aqua-min-version.txt`.
3. If you bump aqua, edit `aqua-version.txt` and the `ARG AQUA_VERSION` line in
   `containers/golem-runner/Dockerfile` together.
   `.github/scripts/check-aqua-version-drift.sh` checks that they match.
4. Rebuild and republish golem-runner.
