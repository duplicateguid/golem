# Integration & Golden Test Coverage Tracker

> **Runtime:** about two minutes (`task integration:local`)

---

## Local validation

Run these in order from the repository root:

```bash
task build-cli
(cd projects/golem && go test ./...)   # unit tests
task integration:local                 # integration and golden tests
```

[`AGENTS.md`](../../../AGENTS.md#when-a-check-already-fails) says what to do when one already fails on the base branch.

`task integration:local` runs the suites against the worktree artifact
`artifacts/projects/golem/gol`, passed explicitly as `GOLEM_BIN` by
`tasks/integration.yml`. The shared `tests/harness` validator fails when that
variable is unset or unusable; it never falls back to PATH.

**Use `task build-cli`, not `task dev`.** `task dev` is `build-cli` +
`replace-cli`, and `replace-cli` overwrites the `gol` on your `PATH`, which is shared by
every worktree on the machine — so validating with it replaces the binary
underneath any other session mid-run. `task integration:local` has never read the
installed binary; it runs `artifacts/projects/golem/gol`, the artifact
`build-cli` just produced. The install step therefore buys validation nothing
while costing every neighbouring session its footing. Run `task dev` when you
want your build on your `PATH`, not when you want a result.

`task build-cli` compiles with the pinned bootstrap at `$GOLEM_BOOTSTRAP`
(default `${XDG_DATA_HOME:-~/.local/share}/golem/bootstrap/gol`). On a worktree that has never had one it
fails closed and names the fix; run `task bootstrap` once per machine.

Before writing "validated at `<sha>`" anywhere, run `task verify-artifact`. Two
exit codes do not identify the binary they were produced from.

`task integration:local` requires Go to be available on the host, at a version
at least matching the container toolchain. Use `task integration:run` when
validating in the repository's hardened Go container instead.

## Summary

| Metric                          | Count |
|---------------------------------|------:|
| Integration test functions      |    21 |
| Integration subtests            |    89 |
| Golden test functions           |     1 |
| Golden subtests                 |     7 |
| **Total test executions**       | **126** |
| Test source files               |     8 |
| Test code (lines)               | 1,726 |
| Fixture directories             |    13 |
| Fixture data files              |    32 |
| Golden baseline directories     |     7 |
| Golden baseline files           |    21 |

### Binary Coverage Instrumentation

Integration and golden tests invoke the golem binary as a subprocess (`os/exec`),
so standard `-coverpkg` can't track coverage of `cmd/` and `internal/` packages.
Instead, we use **Go binary coverage instrumentation** (Go 1.20+):

1. **Build** a coverage-instrumented binary: `go build -cover -covermode=atomic -o golem-cov ./`
2. **Run tests** with `GOCOVERDIR` pointing at a temp directory — the binary writes raw
   coverage counters on each exit. `GOCOVERDIR` propagates automatically because
   `runGolemWithExit()` and `runGolemWithStubs()` use `cmd.Env = append(os.Environ(), ...)`.
3. **Convert** raw data to Go's standard format: `go tool covdata textfmt -i=$GOCOVERDIR -o=coverage.out`

**CI**: The `build_golem` workflow produces `golem-cov` alongside the release binary.
The `integration_tests` workflow mounts it with `GOCOVERDIR` and converts the output
for SonarQube ingestion.

**Local**: Run `task integration:local-cover` to build the coverage binary and run both
integration and golden tests with coverage collection. Output goes to
`artifacts/test-results/coverage-{integration,golden}.out`.

> The coverage binary is **never shipped or installed** — it has ~2-5% runtime overhead,
> larger binary size, and writes files on exit.

### Coverage at a Glance

| Category                        | Covered | Total | % |
|---------------------------------|--------:|------:|--:|
| Root commands with ≥1 real test |       9 |    11 | 82% |
| Subcommands with ≥1 real test   |      19 |    36 | 53% |
| `--help` reachable (tree test)  |      47 |    47 | 100% |
| Commands with happy-path test   |      16 |    47 | 34% |
| Commands with error-path test   |      19 |    47 | 40% |
| Commands with stubbed-tool test |       9 |    47 | 19% |

---

## Test File Inventory

| File | Lines | Functions | Subtests | Covers |
|------|------:|----------:|---------:|--------|
| `cli_test.go` | 547 | 8 | ~45 | version, repo-version, init, build errors, help, edge cases, flags, error paths |
| `pipeline_test.go` | 402 | 7 | ~25 | build/validate/deploy/publish/test with stubs |
| `config_update_test.go` | 33 | 1 | 2 | update (flag conflict, missing gh) |
| `explain_test.go` | 41 | 1 | 3 | explain-errors flag |
| `tree_test.go` | 45 | 1 | 47 | every command `--help` |
| `framework_test.go` | 308 | — | — | helpers: scaffold, run, stubs, assertions |
| **golden/** `init_test.go` | 131 | 1 | 7 | init file-content comparison |
| **golden/** `framework_test.go` | 199 | — | — | golden helpers: diff, update |

---

## Fixture Inventory

| Fixture | Contents | Used by |
|---------|----------|---------|
| `full-repo` | Go project + chart + container + version.yaml | TestInit, TestInitGolden |
| `go-repo` | Go project + version.yaml | TestInit |
| `charts-only` | Chart + version.yaml | TestInit, TestInitGolden |
| `minimal-repo` | version.yaml only | TestInit |
| `java-repo` | Java project (pom.xml) + version.yaml | TestInit, TestInitGolden |
| `dotnet-repo` | .NET project (.csproj) + version.yaml | TestInit, TestInitGolden |
| `multi-project-repo` | Go + Java + chart + container + version.yaml | TestInit, TestInitGolden |
| `images-no-projects` | Container (Dockerfile) + version.yaml | TestInit, TestInitGolden |
| `images-with-deps` | Go project + container with COPY dep + version.yaml | TestInit |
| `existing-workflows` | Go project + pre-existing workflow files | TestInitEdgeCases |
| `existing-taskfile` | Go project + pre-existing taskfile.yml | TestInitEdgeCases |
| `prerelease-repo` | version.yaml with `name: alpha` | TestFlagBehaviors |
| `invalid-version` | Malformed version.yaml | TestBuildErrorPaths |

---

## Golden Baseline Inventory

| Baseline Directory | Fixture Used | Files Compared |
|--------------------|--------------|----------------|
| `init-full-pipeline` | full-repo | ci.yaml, taskfile.yml, .gitignore |
| `init-charts-only` | charts-only | taskfile.yml |
| `init-go-only` | go-repo | taskfile.yml, .gitignore |
| `init-java-only` | java-repo | ci.yaml, taskfile.yml, .gitignore |
| `init-dotnet-only` | dotnet-repo | ci.yaml, taskfile.yml, .gitignore |
| `init-multi-project` | multi-project-repo | ci.yaml, taskfile.yml |
| `init-containers-no-deps` | images-no-projects | ci.yaml |

---

## Command-by-Command Coverage

### Root commands

| Command | `--help` | Happy path | Error path | Stubbed tools | Golden | Notes |
|---------|:--------:|:----------:|:----------:|:-------------:|:------:|-------|
| `version` | [x] | [x] 2 subtests (plain, json) | — | — | — | |
| `repo-version` | [x] | [x] 2 subtests (plain, json) | [x] missing yaml | — | — | |
| `init` | [x] | [x] 10 subtests | — | — | [x] 7 golden | Most covered command |
| `build` | [x] | — | [x] no taskfile, no version.yaml, no buildable dirs | — | — | |
| `deploy` | [x] | — | [x] no cluster | — | — | |
| `validate` | [x] | — | — | — | — | Parent only, delegates to subcommands |
| `publish` | [x] | — | [x] mutual exclusion | — | — | |
| `test` | [x] | — | — | — | — | Parent only, delegates to subcommands |
| `update` | [x] | — | [x] flag conflict, no gh | — | — | |
| `config` | [x] | — | — | — | — | Parent only, delegates to subcommands |
| `completion` | [x] | [x] 4 shells | — | — | — | bash, zsh, fish, powershell |

### `build` subcommands

| Subcommand | `--help` | Happy path | Error path | Stubbed tools | Specific flags tested |
|------------|:--------:|:----------:|:----------:|:-------------:|----------------------|
| `build charts` | [x] | [x] docker stub exit 0 | [x] docker stub exit 1 | docker | — |
| `build images` | [x] | [x] docker+task stub exit 0 | [x] docker stub exit 1 | docker, task | — |
| `build projects` | [x] | [x] task stub exit 0 | [x] task stub exit 1 | task | — |
| `build go` | [x] | [x] 3 subtests (default, executable, library) | [x] invalid `--type` | docker, task | `--type` |
| `build java` | [x] | [x] smoke (exit code ignored) | — | docker, task | — |
| `build dotnet` | [x] | [x] smoke (exit code ignored) | — | docker, task | — |
| `build blood` | [ ] | [x] 7 subtests (executable, CI, CI with `--update-blood`, library, workspace member, workspace root, via `build projects`) | [x] no program written | docker, task | `--entry`, `--update-blood`, `--blood-dir`, `--skip-lint`, `--skip-validation` |
| `build sbom` | [x] | [x] syft+docker stub exit 0 | [ ] | syft, docker | — |
| `build sbom --repo` | [x] | [x] syft stub exit 0 (repo only) | [ ] | syft | `--repo` |
| `build sbom --images` | [x] | [x] syft+docker stub exit 0 (images only) | [ ] | syft, docker | `--images` |
| `build haul` | [x] | [ ] | [ ] | — | — |

#### `build` flags not yet tested

| Flag | Commands | Status |
|------|----------|:------:|
| `--generate-sbom` | all build | [ ] |
| `--skip-validation` | all build | [ ] |
| `--timeline` | build (aggregate) | [ ] |
| `--artifact-dir` | build go, build dotnet | [ ] |
| `--binary-name` | build go | [ ] |
| `--build-image` | build go, java, dotnet | [ ] |
| `--coverage-path-prefix` | build go | [ ] |
| `--project-dir` | build go, java, dotnet | [ ] |
| `--build-args` | build java | [ ] |
| `--container-mount-dir` | build java | [ ] |
| `--helm-image` | build charts | [ ] |
| `--pull-policy` | build charts | [ ] |
| `--container-dir` | build images | [ ] |
| `--output-dir` | build sbom | [ ] |
| `--container-dir` | build sbom | [ ] |
| `--clean` | build sbom | [ ] |
| `--component-file` | build haul | [ ] |
| `--output` | build haul | [ ] |
| `--store-dir` | build haul | [ ] |

### `deploy` subcommands

| Subcommand | `--help` | Happy path | Error path | Stubbed tools | Specific flags tested |
|------------|:--------:|:----------:|:----------:|:-------------:|----------------------|
| `deploy charts` | [x] | [ ] | [ ] | — | — |
| `deploy chart` | [x] | [ ] | [x] no cluster | — | — |
| `deploy images` | [x] | [ ] | [ ] | — | — |
| `deploy s3-assets` | [x] | [ ] | [ ] | — | Unit-covered credential paths: explicit flags, config credentials, and AWS default-chain fallback |

#### `deploy` flags not yet tested

| Flag | Commands | Status |
|------|----------|:------:|
| `--cluster` | all deploy | [ ] |
| `--run-helm-tests` | deploy, deploy charts | [ ] |
| `--skip-validation` | deploy | [ ] |
| `--timeline` | deploy | [ ] |
| `--timeout` | deploy, deploy chart | [ ] |
| `--profile` | deploy, deploy charts, deploy chart, deploy s3-assets | [x] |
| `--repo` | deploy chart | [ ] |
| `--version` | deploy chart | [ ] |
| `--container-dir` | deploy images | [ ] |
| `--skip-build` | deploy images | [ ] |
| `--s3-access-key` | deploy s3-assets | [ ] integration; [x] unit for `deploy s3-assets` precedence |
| `--s3-secret-key` | deploy s3-assets | [ ] integration; [x] unit for `deploy s3-assets` precedence |
| `--bucket` | deploy s3-assets | [ ] |
| `--delete` | deploy s3-assets | [ ] |
| `--exclude` | deploy s3-assets | [ ] |
| `--region` | deploy s3-assets | [ ] |
| `--source-dir` | deploy s3-assets | [ ] |
| `--target-prefix` | deploy s3-assets | [ ] |
| `--allow-context-mismatch` | deploy, deploy s3-assets | [ ] |

### `validate` subcommands

| Subcommand | `--help` | Happy path | Error path | Stubbed tools | Specific flags tested |
|------------|:--------:|:----------:|:----------:|:-------------:|----------------------|
| `validate charts` | [x] | [x] docker stub exit 0 | [x] docker stub exit 1 | docker | — |
| `validate security` | [x] | [ ] | [ ] | — | — |

#### `validate` flags not yet tested

| Flag | Commands | Status |
|------|----------|:------:|
| `--helm-image` | validate charts | [ ] |
| `--pull-policy` | validate charts | [ ] |
| `--skip` | validate charts | [ ] |

### `publish` subcommands

| Subcommand | `--help` | Happy path | Error path | Stubbed tools | Specific flags tested |
|------------|:--------:|:----------:|:----------:|:-------------:|----------------------|
| `publish images` | [x] | [x] docker stub + `--registry` | [x] no registry/cluster | docker | `--registry` |

#### `publish` flags not yet tested

| Flag | Commands | Status |
|------|----------|:------:|
| `--cluster` | all publish | [ ] |
| `--token` | all publish | [ ] |
| `--user` | all publish | [ ] |
| `--container-dir` | publish images | [ ] |

### `test` subcommands

| Subcommand | `--help` | Happy path | Error path | Stubbed tools | Specific flags tested |
|------------|:--------:|:----------:|:----------:|:-------------:|----------------------|
| `test charts` | [x] | [ ] | [x] no cluster | — | — |
| `test chart` | [x] | [ ] | [x] no cluster | — | — |

#### `test` flags not yet tested

| Flag | Commands | Status |
|------|----------|:------:|
| `--cluster` | all test | [ ] |
| `--timeout` | test chart | [ ] |

### `config` subcommands

| Subcommand | `--help` | Happy path | Error path | Stubbed tools | Notes |
|------------|:--------:|:----------:|:----------:|:-------------:|-------|
| `config edit` | [x] | [ ] | [ ] | — | Opens interactive editor; needs `EDITOR` override |

### `update` command

| Scenario | Status | Notes |
|----------|:------:|-------|
| `--latest-prerelease` with `--` conflict | [x] | Flag mutual exclusion |
| Missing `gh` CLI | [x] | Isolated PATH |
| Successful update flow | [ ] | Requires `gh` stub returning release JSON |
| `--latest-prerelease` happy path | [ ] | Requires `gh` stub |

### Global / cross-cutting flags

| Flag | Status | Tests |
|------|:------:|-------|
| `--explain-errors` (copilot missing) | [x] | TestExplainErrors |
| `--explain-errors` (success → skip) | [x] | TestExplainErrors |
| `--explain-errors` (failure → invoke) | [x] | TestExplainErrors |
| `--prerelease-name` (CLI flag) | [x] | TestFlagBehaviors |
| `--prerelease-name` (from version.yaml) | [x] | TestFlagBehaviors |
| `--json` (version) | [x] | TestVersion |
| `--json` (repo-version) | [x] | TestRepoVersion |

---

## Remaining Work by Priority

### P0 — Strengthen existing weak tests

- [ ] **`build java`**: Assert exit code (currently ignored), add failure stub test
- [ ] **`build dotnet`**: Assert exit code (currently ignored), add failure stub test

### P1 — Stubbed happy-path tests for untested pipeline commands

- [ ] `build haul` — stub `hauler`, verify exit 0
- [ ] `validate security` — stub `grype`, verify exit 0 and exit 1
- [ ] `deploy charts` — stub `helm` + `kubectl`, provide `--cluster` via temp config
- [ ] `deploy chart <name>` — stub `helm` + `kubectl`, provide `--cluster`
- [ ] `deploy images` — stub `docker`, provide `--cluster`
- [ ] `deploy s3-assets` — provide `--cluster` + `--source-dir` + `--target-prefix` + S3 flags; credential precedence is covered by unit tests
- [ ] `test charts` — stub `helm`, provide `--cluster`
- [ ] `test chart <name>` — stub `helm`, provide `--cluster`

### P2 — Flag permutation tests

- [ ] `build --skip-validation` bypasses validation step
- [ ] `build --generate-sbom` triggers syft invocation (stub `syft`)
- [ ] `validate charts --skip` exits 0 without running docker
- [ ] `deploy chart --timeout` passes to helm stub
- [x] `deploy chart --profile` resolves the ordered override layers
- [x] `deploy chart`/`deploy charts`/`deploy` yield identical `-f` sequences for one profile
- [ ] `deploy images --skip-build` skips docker build

### P3 — Config & update happy paths

- [ ] `config edit` with `EDITOR=true` env override
- [ ] `cluster switch <name>` writes to config, `cluster show` reads it back
- [ ] `update` with `gh` stub returning mock release JSON

### P5 — Error-path coverage for untested subcommands

- [ ] `build haul` without component-file
- [ ] `deploy s3-assets` without `--source-dir` or `--target-prefix`
- [ ] `validate security` without grype installed

---

## External Tool Stub Coverage

Which tools have stubs and where they're exercised:

| Tool | `stubTool` | `stubToolScript` | `stubToolWithOutput` | Used in tests |
|------|:----------:|:-----------------:|:--------------------:|---------------|
| `docker` | [x] | — | — | build charts/images, validate charts, publish images, build go/java/dotnet/blood |
| `task` | — | [x] `--list-all` handler | — | build images/projects, build go/java/dotnet/blood |
| `copilot` | [x] | — | [x] | TestExplainErrors |
| `gh` | — | — | — | (not yet stubbed) |
| `helm` | — | — | — | (not yet stubbed) |
| `kubectl` | — | — | — | (not yet stubbed) |
| `hauler` | — | — | — | (not yet stubbed) |
| `syft` | — | — | — | (not yet stubbed) |
| `grype` | — | — | — | (not yet stubbed — runs as native binary) |

---

## How to Run

> **Platform:** Tests are guarded by `//go:build ... && linux` build tags.
> `task integration:local` and the bare `go test` commands below only execute tests on Linux.
> On macOS/Windows, use `task integration:run` which runs tests inside a Linux Docker container.

```bash
# Build the binary, then run all integration + golden tests (Linux only)
task build-cli
task integration:local

# Run integration tests only
cd projects/golem
GOLEM_BIN="$PWD/../../artifacts/projects/golem/gol" \
  go test -v -race -count=1 -tags=integration ./tests/integration/...

# Run golden tests only
cd projects/golem
GOLEM_BIN="$PWD/../../artifacts/projects/golem/gol" \
  go test -v -count=1 -tags=golden ./tests/golden/...

# Regenerate golden baselines (review diff before committing)
task integration:update-golden

# Run a single test
GOLEM_BIN="$PWD/../../artifacts/projects/golem/gol" \
  go test -v -count=1 -tags=integration -run TestBuildGoSubcommand ./tests/integration/...
```

---

## Real-image Python build e2e tests (`tests/e2e`, tag `e2e`)

Opt-in, **non-hermetic** tests that exercise `gol build python` end to end
against the real `ghcr.io/duplicateguid/golem/build-python` image. Unlike the integration
suite (which stubs the `docker` binary), these run actual builds and assert that
real wheels, PyInstaller binaries, and JUnit/coverage XML are produced.

Committed fixtures live under `tests/e2e/testdata/python/`:

- `uv/`, `poetry/` — minimal dependency-free `demo` packages (source, a pytest
  test, a console-script entry point, and the per-mechanism manifest + lockfile).
  The `uv` fixture also registers a `smoke` pytest marker and a smoke-marked test
  for the `--pytest-marker` cases.
- `requirements/` — a **legacy** requirements project (a `requirements.txt` and
  the `demo` package, intentionally **no** `pyproject.toml`). Validation-only:
  the image rejects wheel/onefile here.
- `lint-dirty/` — a legacy requirements project with a deliberate ruff/pylint
  violation, driving the lint-gate cases.
- `lockless/`, `poetry-nolock/`, `mixed/` — negative fixtures that violate the
  image's lockfile-strict contract (bare pyproject with no lock, `[tool.poetry]`
  with no `poetry.lock`, and a `pyproject.toml`+`requirements.txt` combo).

Lock files were generated with the image's own `uv`/`poetry` and are pinned to
the image version; regenerate them only when a fixture manifest or the image
changes.

Test coverage (`tests/e2e/python_e2e_test.go`):

- `TestPythonE2E_Build` — (uv, poetry) × (validation, wheel, onefile) plus
  requirements validation-only.
- `TestPythonE2E_Negatives` — the lockfile-strict failures, each asserting the
  image's actionable error text (lockless auto, explicit uv/poetry with no lock,
  pyproject+requirements, and a wheel requested on the legacy requirements path).
- `TestPythonE2E_PytestMarker` — `--pytest-marker` match (runs only marked tests)
  and no-match (stays lenient, exit 0).
- `TestPythonE2E_VersionBump` — the resolved version (from `version.yaml`) is
  stamped into the produced wheel.
- `TestPythonE2E_OnefileBinary`, `TestPythonE2E_ExplicitBuildSystem`,
  `TestPythonE2E_LinterPylint`, `TestPythonE2E_LintGate`.

The suite **skips itself** unless `GOLEM_BIN` is set, the `docker` CLI is on
`PATH`, and the build image is present locally (it runs with `--pull never`).
This keeps it safe to compile in CI without making the image a hard dependency.

```bash
# Build the binary + run the real-image e2e suite (Linux only)
task integration:e2e

# Override the image (default: builder.DefaultPythonBuildImage)
GOLEM_PYTHON_E2E_IMAGE=registry.example.com/team/python:1.0.0 task integration:e2e

# Run directly (skips cleanly if the image is absent)
cd projects/golem
GOLEM_BIN="$PWD/../../artifacts/projects/golem/gol" \
  go test -v -count=1 -tags=e2e ./tests/e2e/...
```

---

## E2E images in CI and the Blood suite

The Python, pnpm and Blood e2e jobs in `.github/workflows/integration_tests.yml`
build their image from the commit under test
(`.github/scripts/ensure-build-image.sh --from-source`), so they never pull a
published one.

`tests/e2e/blood_e2e_test.go` covers both Blood installs the CLI can choose:

- `TestBloodE2E_Build` — CI builds use the Blood release baked into the image,
  with no network, and the suite checks that it is the `BLOOD_RELEASE` named in
  `images/build-blood/Dockerfile`.
- `TestBloodE2E_LocalInstall` — local builds use the developer's own Blood: a
  toolchain in `$HOME`, a pinned `BLOOD_VERSION`, and a `mise` install of which
  only a shim is on `PATH`. A stub `mise` hides any real one on the machine.

---

## Image smoke tests

`.github/workflows/build_docker.yml` tests every image a run builds before it
publishes any of them, in pull requests and on `main`:

- `.github/scripts/smoke-test-images.sh` runs `images/<name>/tests/smoke.sh` on
  the image just built. Every image except `golem-runner`, which has its own
  verify step, must have an executable one.
- `images/_shared/tests/blood-args.test.sh` tests how the Blood image chooses
  its compiler, including a failed install and never downgrading.

`tests/integration/smoke_images_test.go` covers the script and its place in the
workflow. To run the smoke tests locally:

```bash
task build-cli
artifacts/projects/golem/gol build images
.github/scripts/smoke-test-images.sh
```
