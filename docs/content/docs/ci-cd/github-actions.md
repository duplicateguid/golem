+++
title = "GitHub Actions"
description = "Integrate Golem with GitHub Actions for automated pipelines."
icon = "code"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-07-31T00:00:00+00:00"
draft = false
toc = true
weight = 410
+++

## Overview

Running `gol generate all` generates a `.github/workflows/` directory with GitHub Actions workflow files tailored to your project structure. The generated `ci.yaml` is **thin**: it owns the repository's `on:` triggers plus a single job that calls the orion-workflows CI meta-workflow with `secrets: inherit` and a union `permissions:` block. Detection, sequencing, leaf pinning and per-job permissions all live in that meta-workflow, which in turn uses [Task](https://taskfile.dev/) to run the build steps defined in the generated `taskfile.yml`.

See [Single-Entry CI Contract](../single-entry-ci/) for the full contract — the exact generated file, the `ci-schema=2` marker, the **Renovate prerequisite**, `gol eject ci`, and the fat→thin migration.

## Generated Workflows

After running `gol generate all`, you'll find:

- **`ci.yaml`** — the thin single entry point, calling `duplicateguid/orion-workflows/.github/workflows/golem-ci.yaml@<pin>`. The meta-workflow gates the build, validate and publish stages on the detected repo shape.
- **`documentation.yaml`** — generated as a standalone workflow when documentation publishing is enabled.

Behind the single entry point, the stages still do what they always did:

- **Version** — Run `mintaka repo-version` to determine the next version (version resolution belongs to the [mintaka](https://github.com/duplicateguid/mintaka) CLI)
- **Build** — Run `gol build` to build containers, projects, and Helm charts
- **Validate** — Run `gol validate` for Helm chart and security checks
- **Publish** — Run `gol publish` to push container images to registries

`gol generate all` does not scaffold pass-through wrapper workflows such as `build_projects.yaml`, `build_docker.yaml`, `build_helm.yaml`, `publish_helm.yaml`, or `publish_release.yaml`.

## Example Workflow

The following example is a **hand-written** pipeline showing how to drive the Golem CLI directly from GitHub Actions. It is not what `gol generate` emits — see [Single-Entry CI Contract](../single-entry-ci/) for that — but it is a useful reference when wiring Golem into a pipeline you own.

```yaml
name: Build and Publish

on:
  push:
    branches: [main, master]
  pull_request:
    branches: [main, master]

jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@de0fac2e4500dabe0009e67214ff5f5447ce83dd # v6
        with:
          fetch-depth: 0

      - name: Install Golem
        run: |
          gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
          chmod +x gol
          sudo mv gol /usr/local/bin/
        env:
          GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}

      - name: Install Task
        uses: arduino/setup-task@b91d5d2c96a56797b48ac1e0e89220bf64044611 # v2

      - name: Get Version
        run: mintaka repo-version

      - name: Build
        run: gol build

      - name: Upload Artifacts
        uses: actions/upload-artifact@043fb46d1a93c77aae656e7c1c64a875d1fc6a0a # v7
        with:
          name: build-artifacts
          path: artifacts/

  publish:
    runs-on: ubuntu-latest
    needs: build
    if: github.ref == 'refs/heads/main' || github.ref == 'refs/heads/master'
    steps:
      - uses: actions/checkout@de0fac2e4500dabe0009e67214ff5f5447ce83dd # v6
        with:
          fetch-depth: 0

      - name: Install Golem
        run: |
          gh release download --repo duplicateguid/golem --pattern 'gol' --output gol
          chmod +x gol
          sudo mv gol /usr/local/bin/
        env:
          GH_TOKEN: ${{ secrets.GITHUB_TOKEN }}

      - name: Install Task
        uses: arduino/setup-task@b91d5d2c96a56797b48ac1e0e89220bf64044611 # v2

      - name: Login to Registry
        uses: docker/login-action@v3
        with:
          registry: ${{ secrets.DOCKER_REGISTRY }}
          username: ${{ secrets.REGISTRY_USER }}
          password: ${{ secrets.REGISTRY_PASSWORD }}

      - name: Publish
        run: gol publish --registry ${{ secrets.DOCKER_REGISTRY }} --user ${{ secrets.REGISTRY_USER }} --token ${{ secrets.REGISTRY_PASSWORD }}
```

`gol publish` publishes container images only. To publish Helm charts, add your
own step, for example
`helm push ./artifacts/charts/<chart>-<version>.tgz oci://<registry>/<repository>`.

## Secrets and Variables

Configure in your repository settings (Settings > Secrets and Variables > Actions):

| Secret / Variable | Type | Description |
|-------------------|------|-------------|
| `DOCKER_REGISTRY` | Secret | Docker registry URL |
| `REGISTRY_USER` | Secret | Registry username |
| `REGISTRY_PASSWORD` | Secret | Registry password |

## Customizing Workflows

The generated `ci.yaml` is `golem:keep`-marked and user-owned, so you can edit its triggers freely — nothing regenerates over them. Customizing the *pipeline* itself is a different decision: the stages live in the meta-workflow, so adding jobs or changing sequencing means running [`gol eject ci`](../../cli-reference/eject/) and taking ownership of the full inline orchestration. See [Single-Entry CI Contract](../single-entry-ci/#gol-eject-ci) for the trade-off.

Workflows you write yourself can freely:

- Add additional jobs (linting, integration testing)
- Change trigger conditions
- Add environment-specific deployments
- Configure caching for faster builds

> **Tip:** Keep customizations in separate workflow files where you can. A new workflow beside `ci.yaml` keeps the single-entry pipeline upgradeable via the Renovate-tracked pin.

## SHA-Pinned Action References

All generated workflows use SHA-pinned action references (e.g. `actions/checkout@de0fac2e...`) instead of mutable tags (e.g. `@v6`). This is a supply-chain security best practice — SHA refs are immutable and protect against tag-hijacking attacks. A comment after the SHA indicates the corresponding version tag for readability.

## Integration & Golden Tests in CI

> **The rest of this page describes the Golem repository's own pipeline**, which
> runs the full inline orchestration (the shape [`gol eject ci`](../../cli-reference/eject/)
> produces) rather than the thin single-entry `ci.yaml` that `gol generate`
> emits for consumers. Read it as a worked example of an owned pipeline, not as
> a description of generated output.

The Golem CI pipeline includes a dedicated `integration_tests` workflow that exercises the CLI end-to-end inside a hardened Go container. This workflow runs after `build_golem` and feeds coverage data into SonarQube via the `sonar` job.

### CI Job Dependency Graph

```text
gate ──────────────────────────────────────────────────────────────────────────────┐
  │                                                                                │
  └─→ build_golem → integration_tests ──────────────────────────────────────┐    │
                   → build_plugin_manager ──────────────────────────────────┐ │   │
                   → build_update_branches ─────────────────────────────────┤ │   │
                   → build_repo_health ─────────────────────────────────────┤ │   │
                   → build_setup_dev ───────────────────────────────────────┤ │   │
                   → build_report ─────────────────────────────────────────┤ │   │
                                                                           ↓ ↓   │
                                                                          sonar   │
                                                                           │ │    │
                                                   (if: !cancelled()) ─────┘ │    │
                                                              ↓              │    │
                                                      sonar_gate_guard       │    │
                                                                    ┌────────┘    │
                                                                    ↓             ↓
                                                               build_docker  (publish input)
                                                                    │
                                                                    ↓
                                                               publish_release   (gate.publish == true)
```

> **`sonar_gate_guard` runs even when `sonar` does not.** `SonarQube Code Analysis` is the
> sole required status check on the gated branches and is posted by the SonarQube GitHub
> App, not by Actions — so when `sonar` is skipped the required check is never posted at
> all, and GitHub treats a never-posted required check as permanently *pending* rather than
> failed. The guard posts it as **failing** so the block is visible instead of silent. It
> can never post a successful conclusion. See
> [Required-Check Safety Net](../required-check-safety-net/).

> **`publish_release` runs after `build_docker`, not alongside it.**
> `build_docker` is the only producer of the `sbom-images` artifact that
> `publish_release` attaches to the release, so the dependency is a correctness
> requirement rather than an ordering preference.

> **Only `master` publishes.** The `gate` job computes the publish decision
> once and forwards it as a job output. See [Publish Path](#publish-path) below.

### What the Workflow Does

The `integration_tests` job runs on the `ubuntu-latest` runner with a 20-minute timeout. It performs the following steps:

1. **Checkout and setup** — Checks out the repository and installs Golem.
2. **Download `golem-cov`** — Retrieves the coverage-instrumented binary produced by the `build_golem` job.
3. **Run integration tests** — Executes `go test -v -tags=integration -race -count=1 ./tests/integration/...` inside a Go container. The coverage binary is mounted read-only at `/app/.bin/gol`.
4. **Convert integration coverage** — Runs `go tool covdata textfmt` to produce a text-format coverage file.
5. **Run golden tests** — Executes `go test -v -tags=golden -count=1 ./tests/golden/...` (without `-race`).
6. **Convert golden coverage** — Produces a second text-format coverage file from the golden test run.
7. **Upload artifacts** — Uploads coverage files (for SonarQube ingestion) and test results.

### Coverage-Instrumented Binary (`golem-cov`)

Integration tests invoke `gol` as a subprocess. Standard Go test coverage cannot track code executed in a separate process, so the pipeline uses **binary coverage instrumentation**:

1. The `build_golem` job runs `task build-cli-cover`, which compiles the binary with `-cover -covermode=atomic`. The result is uploaded as the `golem-cov` artifact.
2. During integration tests the binary is mounted into the container. Each invocation writes coverage counters to the directory specified by `GOCOVERDIR`.
3. After the tests finish, `go tool covdata textfmt` converts the raw counter files into a text coverage report that SonarQube can ingest.

This approach gives full line-level coverage visibility for CLI code paths that are only reachable through end-to-end test scenarios.

### Environment Variables

| Variable | Value | Purpose |
|----------|-------|---------|
| `GOLEM_BIN` | `/app/.bin/gol` | Path to the coverage binary inside the container |
| `GOCOVERDIR` | `/app/.covdata` | Directory where the binary writes coverage counters |

## Publish Path

The Golem CI pipeline publishes artifacts from `master` only, on a `push` or a
manual `workflow_dispatch`. Pull requests, forks and pushes to other branches
never publish.

### The `gate` Job

The publish condition is evaluated **once** by the `gate` job and surfaced as a
boolean job output (`publish`). Downstream jobs consume it rather than
duplicating the branch/event check:

```yaml
gate:
  runs-on: ubuntu-latest
  outputs:
    publish: ${{ steps.g.outputs.publish }}
  steps:
    - id: g
      shell: bash
      run: |
        if [ "${{ github.ref }}" = "refs/heads/master" ] && \
           { [ "${{ github.event_name }}" = "push" ] || \
             [ "${{ github.event_name }}" = "workflow_dispatch" ]; }; then
          echo "publish=true" >> "$GITHUB_OUTPUT"
        else
          echo "publish=false" >> "$GITHUB_OUTPUT"
        fi
```

This keeps the "what triggers a publish" rule in one place. Adding a publish
branch in the future requires a single-line change in `gate`, not edits
scattered across multiple workflow files.

### `publish` Input on Reusable Workflows

Both `build_docker.yml` and `build_golem.yml` declare a `publish` boolean
`workflow_call` input (default `false`). Steps that push to the registry or
generate SBOMs are guarded with `if: inputs.publish`. `ci.yaml` passes
`publish: ${{ needs.gate.outputs.publish == 'true' }}` to both workflows and
routes `build_docker` and `publish_release` through the `sonar`/`gate` pair.
`publish_release` additionally depends on `build_docker`, which produces the
`sbom-images` artifact it downloads:

```yaml
build_docker:
  needs: [sonar, gate]
  uses: ./.github/workflows/build_docker.yml
  with:
    publish: ${{ needs.gate.outputs.publish == 'true' }}
  secrets: inherit

publish_release:
  needs: [sonar, gate, build_docker]
  if: needs.gate.outputs.publish == 'true'
  uses: ./.github/workflows/publish_release.yml
  secrets: inherit
  permissions:
    contents: write
```
