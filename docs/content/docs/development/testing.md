+++
title = "Testing"
description = "Guide to Golem's integration and golden test suites — running, writing, and extending tests."
icon = "science"
date = "2026-03-27T00:00:00+00:00"
lastmod = "2026-03-27T00:00:00+00:00"
draft = false
toc = true
weight = 510
+++

Golem uses three test tiers to catch regressions at different granularities.

| Tier | What it tests | Build tag | Runner |
|------|--------------|-----------|--------|
| **Unit** | Individual functions and packages | _(none)_ | `go test ./...` |
| **Integration** | End-to-end CLI behavior via subprocess execution | `integration && linux` | `task integration:local` |
| **Golden** | Exact file output of `gol generate all` against baselines | `golden && linux` | `task integration:local` |

Unit tests live alongside production code (`*_test.go` in each package). Integration and golden tests live under `projects/golem/tests/`.

## Running Tests

### Unit Tests

```bash
cd projects/golem
go test ./...
```

In CI the unit tests run inside the pinned Go build image as part of `gol build go golem`. A local
`task build-cli` skips them.

### Integration & Golden Tests

Four task runner commands cover all scenarios:

| Task | Purpose |
|------|---------|
| `task integration:local` | Run integration + golden tests locally on Linux |
| `task integration:local-cover` | Same as above, but with binary coverage collection |
| `task integration:run` | Run in a hardened Docker container (mirrors CI) |
| `task integration:update-golden` | Regenerate golden baseline files for review |

**Local run (fastest feedback loop):**

```bash
task integration:local
```

This builds the CLI, then runs all integration and golden tests. Total runtime is roughly 12 seconds.

**Docker run (CI-like environment):**

```bash
task integration:run
```

This runs both tiers in the same hardened Go image used by CI, with the project
mounted at `/app/`. That image, which the CI build also compiles in, is
pinned once in `.github/go-build-image/Dockerfile` (an immutable tag that
Renovate bumps). Override it for one run with
`task integration:run GO_BUILD_IMAGE=<ref>`. It is not exact CI parity: local
runs use the worktree's artifact and resolved local Task binary; CI uses its
coverage artifact and manifest-pinned Task setup.

`integration:run` adapts its `docker run` flags to the host:

| Flag | When | Why |
|------|------|-----|
| `--pids-limit=-1` | Always | Podman's default limit of 2048 is too low for `go test -race` (`newosproc errno 11`) |
| `--userns=keep-id` | `docker --version` reports Podman | Rootless Podman otherwise maps your files to container uid 0 (git "dubious ownership", unwritable `/app`) |
| Read-only mount of the git common directory, at its host path | The checkout is a git worktree | A worktree's `.git` file points into the main checkout |

With Podman, `--userns=keep-id` assumes a rootless setup.

The task also creates the nested mount points (`projects/golem/.bin/golem`
and `projects/golem/.repo`) before starting the container, so the runtime does
not leave behind files that the tests, or you, cannot read.

The integration container needs real Task for the profile tests.
On non-Linux hosts, set `GOLEM_TASK_BIN` to the absolute path of a static Linux
Task binary compatible with the container. An explicit override is checked
only for an absolute, regular executable file on the host; it is never run
there, and an invalid path fails without falling back to another binary.
Without an override, `integration:run` tries `aqua which task` and PATH with a
host-side standalone check.

The selected binary is bind-mounted read-only. Before tests, the container
executes `/usr/local/bin/task --version` with an empty environment and PATH,
rejecting Aqua launchers and host-native or otherwise incompatible binaries.
The container check is authoritative; failures stop the run rather than
skipping profile tests. Nothing is installed globally, and the CI Task pin is
unchanged.

Both the CI integration job and `task integration:run` provision jq with
`.github/scripts/provision-jq.sh`. It downloads the official static Linux
asset at the embedded `jqlang/jq` manifest pin, verifies the release's SHA-256
checksum, and stages it in a temporary directory. The binary is mounted
read-only at `/usr/local/bin/jq`, and its version is checked inside the hardened
image before tests run. This requires curl, sha256sum, and access to GitHub
release assets on the host; it neither installs global tools nor reuses a
possibly dynamic host jq or Aqua proxy. Temporary files are removed on exit.
Host-only integration tasks continue to use the host's jq.

**Update golden baselines:**

```bash
task integration:update-golden
```

This passes the `-update` flag to golden tests, which overwrites the baseline files in `tests/golden/testdata/`. Always review the diff before committing updated baselines.

## Binary Coverage

### The Problem

Integration and golden tests invoke `gol` as a **subprocess** via `os/exec`. Standard `go test -coverpkg` only instruments code running inside the test process, so subprocess execution is invisible to the coverage tool.

### The Solution

Go 1.20 introduced binary-level coverage instrumentation:

1. **Build** a coverage-instrumented binary:
   ```bash
   go build -cover -covermode=atomic -o golem-cov ./
   ```
2. **Run** with the `GOCOVERDIR` environment variable set — the binary writes raw coverage counters on every exit:
   ```bash
   export GOCOVERDIR=/tmp/covdata
   mkdir -p "$GOCOVERDIR"
   ./golem-cov version   # writes counters to GOCOVERDIR
   ```
3. **Convert** the raw data to standard Go coverage format:
   ```bash
   go tool covdata textfmt -i="$GOCOVERDIR" -o=coverage.out
   ```

The task runner handles all of this automatically:

```bash
task integration:local-cover
```

In CI, the `build_golem` workflow produces the `golem-cov` binary. The `integration_tests` workflow collects coverage and uploads it for SonarQube analysis.

{{< alert context="info" >}}
The coverage binary is never shipped. It has roughly 2–5% runtime overhead and is only used during test runs.
{{< /alert >}}

### Reading SonarQube New-Code Coverage

SonarQube does not count Go statements. It turns each block in a coverage
profile into source lines. Its Go analyser (`sonar-go`) marks **every non-blank
line** from a block's start line to its end line with that block's hit count,
and skips only the braces at either edge. It never looks at what the lines
contain. That is why comment lines can show up in `new_lines_to_cover`:

- **With the pinned toolchain (Go 1.27):** coverage blocks stop before a run of
  comment lines, so a comment usually isn't counted at all. There is one
  exception. When a block ends at column 1 of the next line (for example
  `765.2,767.1`), Sonar counts that next line too. So **the first line of a
  comment that directly follows a statement** is counted, and so is the `}` that
  closes a branch. Either one gets the hit count of the statement just above it.
- **With Go 1.26 and earlier:** a block covered a straight run of statements
  together with the comments between them. Every comment line inside the block
  was counted with the block's hit count.

With either toolchain, **a comment line is uncovered only when the statements
in the same block are uncovered too**. Comments add lines to the denominator of
code that is already uncovered. They never turn covered code into uncovered
code. On a small diff this can pull `new_coverage` under the gate by a line or
two.

Nothing can be configured about this. `sonar-go` has no option to leave
non-executable lines out of Go coverage, and `sonar.coverage.exclusions` works
only on whole files. The behaviour comes from `sonar-go` itself: its
`FileCoverage.findEndIgnoringBrace` treats an end column of 1 as column 0, and
never checks that line for a brace or an end of line.

When a small diff's `new_coverage` counts comment lines:

- **Never move or delete an explanatory comment to satisfy the gate.** The
  comment isn't the gap. The uncovered statement next to it is.
- Cover that statement if a test can reach it. If none can, say so in the PR
  body, and list the comment lines Sonar counted so reviewers don't read them as
  untested code.

## Writing Integration Tests

### File Setup

Integration tests live in `projects/golem/tests/integration/`. Every file must start with the build tag:

```go
//go:build integration && linux

package integration
```

### Docs-agreement guards

A guard that asserts a docs page agrees with the pin or name it cites belongs in
`projects/golem/tests/integration/docsagreement/`, not in the `integration`
package. `ci.yaml` ignores `docs/**`, so only the `doc-agreement` job in
`docs-link-check.yml` runs on a docs-only pull request, and it runs that package
without a Golem binary. Tests there must not need `GOLEM_BIN`: no `TestMain`,
nothing that execs the CLI. Resolve the repository root with `harness.RepoRoot`.

### Test Structure

Follow the table-driven pattern with parallel subtests:

```go
func TestMyCommand(t *testing.T) {
    tests := []struct {
        name           string
        args           []string
        wantExit       int
        outputContains []string
    }{
        {
            name:           "basic invocation",
            args:           []string{"my-command"},
            wantExit:       0,
            outputContains: []string{"expected output"},
        },
        {
            name:     "missing required flag",
            args:     []string{"my-command"},
            wantExit: 1,
        },
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            t.Parallel()
            dir := t.TempDir()
            out, exitCode := runGolemWithExit(t, dir, tt.args...)
            assertExitCode(t, exitCode, tt.wantExit)
            for _, s := range tt.outputContains {
                assertOutputContains(t, out, s)
            }
        })
    }
}
```

### Naming Convention

- Function: `Test[CommandNamePascal]` with optional suffix — e.g. `TestVersion`, `TestBuildGoSubcommand`
- Subtests: descriptive names via `t.Run("descriptive name", ...)`

### Framework Helpers

The test framework in `framework_test.go` provides these helpers:

| Helper | Purpose |
|--------|---------|
| `runGolemWithExit(t, dir, args...)` | Execute the binary with a 60-second timeout. Returns combined output and exit code. |
| `runGolemWithStubs(t, dir, stubDirs, args...)` | Same, but prepends stub directories to `PATH` for tool mocking. |
| `assertExitCode(t, got, want)` | Assert exit code equality. |
| `assertOutputContains(t, output, substr)` | Assert output contains a substring. |
| `assertNoPanic(t, output)` | Detect panic or runtime error markers in output. |
| `assertFilesExist(t, dir, paths)` | Bulk file existence check. |
| `assertFileContains(t, path, substr)` | Assert a file contains a substring. |

### Repo Fixtures

Use `repoFixture` to scaffold a temporary git repository for tests that need project context:

```go
fixture := repoFixture{
    versionYAML: `version: "1.0.0"`,
    dirs:        []string{"projects/my-app"},
    files: map[string]string{
        "projects/my-app/main.go": "package main",
    },
    tag: "v1.0.0",
}
dir := fixture.scaffold(t)
out, exitCode := runGolemWithExit(t, dir, "repo-version")
```

`scaffold()` creates a temp directory, initialises a git repo, commits the specified files, and tags it.

### Tool Stubs

When a command invokes external tools (e.g. `docker`, `helm`, `task`), use stubs to avoid real tool dependencies:

| Helper | Purpose |
|--------|---------|
| `stubTool(t, dir, name, exitCode)` | Create a shell script that exits with the given code. |
| `stubToolWithOutput(t, dir, name, exitCode, stdout)` | Stub that prints to stdout then exits. |
| `stubToolScript(t, dir, name, body)` | Stub with a custom shell script body. |

Stubs are injected via `runGolemWithStubs()`, which prepends the stub directories to `PATH`.

## Writing Golden Tests

Golden tests live in `projects/golem/tests/golden/`. They verify that `gol generate` produces **exact** file content by comparing output against committed baseline files.

### Build Tag

```go
//go:build golden && linux

package golden
```

### Test Pattern

```go
var goldenGenerateAllTests = []struct {
    name       string
    fixture    repoFixture
    goldenDir  string
    checkFiles []string
}{
    {
        name:       "full pipeline",
        fixture:    repoFixture{/* ... */},
        goldenDir:  "generate-all-full-pipeline",
        checkFiles: []string{"taskfile.yml", ".github/workflows/ci.yaml", ".gitignore"},
    },
}

func TestGenerateAllGolden(t *testing.T) {
    for _, tt := range goldenGenerateAllTests {
        t.Run(tt.name, func(t *testing.T) {
            t.Parallel()
            dir := tt.fixture.scaffold(t)
            _, exitCode := runGolemWithStubs(t, dir, nil, "generate", "all")
            if exitCode != 0 {
                t.Fatalf("gol generate all exited with %d", exitCode)
            }

            for _, file := range tt.checkFiles {
                actual := readFileBytes(t, filepath.Join(dir, file))
                goldenPath := filepath.Join("testdata", tt.goldenDir, file)

                if *update {
                    writeGolden(t, goldenPath, actual)
                    return
                }

                expected := readFileBytes(t, goldenPath)
                if diff := diffText(string(expected), string(actual)); diff != "" {
                    t.Errorf("mismatch in %s:\n%s", file, diff)
                }
            }
        })
    }
}
```

Per-subcommand golden coverage (`generate taskfile`, `generate ci`, `generate sonar`, …)
lives alongside in `TestGenerateGolden`; `TestGenerateAllGolden` exercises the
non-interactive `generate all` batch across every language and multi-artifact
fixture. The pure in-memory render API (`generators.RenderPlan`) is covered by
unit tests in `internal/generators/render_plan_test.go`, which assert zero
filesystem writes and correct per-file `WriteMode`/`Owned`.

### Drift and Eject Golden Tests

Golden coverage is not limited to `generate`. Two further suites exercise the
reconciliation half of the spine:

| Test | Covers |
|------|--------|
| `TestUpdateWorkspaceDriftGolden` | `generate` → hand-edit → `gol update workspace`, across the full drift matrix. |
| `TestEjectScopesGolden` / `TestEjectCIGolden` | Every `gol eject` scope and target. |

The drift suite is table-driven over `updateDriftCase`, whose `expectation`
field selects the whole-tree assertion — this is usually a stronger check than
comparing a handful of named files:

| Expectation | Assertion |
|---|---|
| `treeGolden` | The named `checkFiles` match `testdata/<goldenDir>/`. |
| `treeRestored` | The whole tree is byte-identical to the **post-generate** snapshot: update undid the hand edit exactly. |
| `treeUntouched` | The whole tree is byte-identical to the **post-mutation** snapshot: update wrote nothing. |

Cases that apply changes also set `wantIdempotent`, which re-runs the same
command and requires a byte-identical tree. That is the cheapest possible guard
against a reconciler that never converges, and it is what catches bugs of the
never-converging-reconciler class.

Two rules for these suites:

- **Set `GOLEM_BIN`.** The `TestMain` of **all three** opt-in suites —
  `integration`, `e2e` and `golden` — **fails the package** when `GOLEM_BIN` is
  unset, set to the empty string, or set to a path that is not an executable
  regular file. That is deliberate: a suite that skips itself still prints `ok`
  and exits 0, which makes an inert run indistinguishable from a passing one at
  the only signal scripts and skim-readers consume. `task integration:local`
  sets the variable; if you invoke `go test` by hand, set it yourself. Skipping
  on a non-`linux` host remains a genuine skip — it is enforced by the
  `//go:build <tag> && linux` constraint, not by `TestMain`.

  The validation is shared, in `projects/golem/tests/harness`. It lived only in
  the golden suite until it was extracted, at which point `integration` and `e2e` had spent
  a long time contradicting the paragraph above by exiting 0 with zero
  tests run. One copy per suite is one contract per suite; the divergence was
  silent because the fail-open branch never executes in a correctly configured
  run. `TestSuiteHarnessRefusesUnusableGolemBin` (in `tests/integration`) pins
  the behaviour for all three by running them as subprocesses and asserting on
  the specific diagnosis, not merely on a non-zero exit.
- **Keep eject cases eject-scoped.** Do not run `update workspace` after an
  eject in a golden test: eject and update do not yet agree on unit-level
  ownership, so that path would fail for reasons unrelated to the case under
  test.

### Golden File Helpers

| Helper | Purpose |
|--------|---------|
| `readFileBytes(t, path)` | Read file content; fatals on error. |
| `writeGolden(t, path, data)` | Write output to golden file, creating parent directories. |
| `diffText(expected, actual)` | Produce a unified diff for clear failure messages. |
| `snapshotTree(t, root)` | Read the whole working tree into a path→content map. |
| `assertTreeEqual(t, label, want, got)` | Diff two snapshots, reporting added, removed and modified paths. |
| `runGolemEnv(t, dir, stubDirs, extraEnv, args...)` | Run the binary with extra environment (e.g. `CI=true`) appended last. |

### Updating Golden Baselines

When `gol generate` output changes intentionally:

1. Run `task integration:update-golden` — this regenerates all baseline files.
2. Review the diff: `git diff tests/golden/testdata/`
3. Verify the changes are correct and intentional.
4. Commit the updated baselines alongside the code change.

### Baseline Directory Structure

Golden baselines live in `tests/golden/testdata/`, with one directory per fixture scenario (`generate-*` for per-subcommand cases, `generate-all-*` for the batch, `update-*` for drift reconciliation, and `eject-*` for eject scopes). Each contains the generated files checked for that scenario (typically `taskfile.yml`, `.github/workflows/ci.yaml`, `.gitignore`, `sonar-project.properties`).

## Writing Test Instruments

A *test instrument* is a helper that decides whether a test passes: a tree
snapshot, a comparison, or an extractor that picks the thing to compare. When an
instrument is blind, every test built on it passes on the axis it can't see.
Coverage can't tell you this, because the blind lines still run.

The same instruments keep being rewritten in this repo, and the obvious way to
write them is the wrong one. See the
[Test Tiers and Isolation From the Machine ADR]({{< ref "/docs/adrs/test-tiers-and-isolation" >}})
for the decision. In short:

- **Tree snapshots:** copy `internal/chartprofile.snapshotTree` or
  `cmd/deploy.snapshotRepo`, which record the mode of every entry, directories
  included, plus size and sha256 for regular files. `if info.IsDir() { return nil }` in a snapshot helper is
  a finding on sight.
- **Token or version comparisons:** extract the token and compare it with `==`,
  or use `harness.ContainsWholeToken` (`tests/harness/repofiles.go`). A bare
  `strings.Contains` or `grep -q` against a version or identifier is a finding on
  sight: `v3.16.3` matches `v3.16.30`.
- **Copies are audited as a set.** If a helper you're fixing has siblings
  elsewhere in the tree, check all of them.
- **Prove an instrument by mutation.** Break the production behaviour it guards,
  watch the test go red, then revert. If no production path exercises the axis
  yet, record it as "not currently load-bearing on axis X", and say what should
  trigger a re-check.

## Fixtures

Pre-built repo fixtures live in `projects/golem/tests/fixtures/`:

| Fixture | Purpose |
|---------|---------|
| `full-repo` | Complete project with all features |
| `go-repo` | Go-only project |
| `java-repo` | Java project |
| `dotnet-repo` | .NET project |
| `charts-only` | Helm charts without application code |
| `multi-project-repo` | Multiple projects in one repo |
| `minimal-repo` | Bare minimum structure |
| `containers-no-projects` | Container definitions without project dirs |
| `containers-with-deps` | Containers with dependency ordering |
| `existing-workflows` | Repo with pre-existing CI workflows |
| `existing-taskfile` | Repo with a pre-existing taskfile |
| `prerelease-repo` | Repo tagged with a prerelease version |
| `invalid-version` | Repo with a malformed version.yaml |

## CI Filesystem Safety

{{< alert context="warning" >}}
Integration tests run inside a **read-only** Docker container at `/app/` in CI. Any test that writes files outside a temp directory will fail with "permission denied" in CI even if it passes locally.
{{< /alert >}}

**Rules:**

- **Always** use `t.TempDir()` for any writable path — artifact directories, config files, build output.
- **Never** rely on the working directory being writable.
- Fields like `ArtifactDir` that default to CWD-relative paths must be set explicitly to a temp directory.

```go
// ✅ Correct
dir := t.TempDir()
out, exitCode := runGolemWithExit(t, dir, "build")

// ❌ Will fail in CI
out, exitCode := runGolemWithExit(t, ".", "build")
```

### Never Resolve the Real Config Directory

In a test binary, every config-directory resolver in `internal/config`
(`DefaultConfigDir`, `UserConfigDir` and the paths under the
home directory) panics when the directory it resolves lies outside the
temp dir. A test that resolved the real `~/.config/golem`, `~/.golem` or
`/etc/golem` could read or overwrite the developer's live
configuration. Release binaries are unaffected.

- A package whose tests resolve the config directory runs them isolated:
  `func TestMain(m *testing.M) { os.Exit(config.RunIsolated(m)) }`. It points
  `HOME`, `XDG_CONFIG_HOME` and `XDG_DATA_HOME` at a fresh temp directory,
  unsets `GOLEM_CONFIG_DIR` and redirects `/etc/golem`, for the whole binary
  and any `gol` child process it starts.
- A test that starts `gol` itself sets `XDG_CONFIG_HOME` (or
  `GOLEM_CONFIG_DIR`) as well as `HOME`; `HOME` alone leaves the config
  directory at the real `$XDG_CONFIG_HOME/golem`.

### Do Not Use chmod to Create a Failure

CI runs the unit tests as uid 0, and permission bits do not constrain root. A test that uses `os.Chmod` (or a `0o000`/`0o444`/`0o555` create mode) to make an operation fail therefore passes locally but either passes vacuously or fails in CI.

- **Prefer path nesting**, which fails for every uid: put a regular file where a directory component must be (`ENOTDIR`), put a directory where a file is read or written (`EISDIR`), or use a missing parent.
- **Or inject the failure** through an existing function-variable seam.
- **If a permission test is unavoidable**, skip explicitly under root, before the chmod, so the missing coverage is visible:

```go
if os.Geteuid() == 0 {
	t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
}
```

Every uid-0 check in a test is recorded, by file and function, in the ledger in `tests/harness/rootskip_ledger_test.go`. `TestRootSkipLedger` scans the module and fails when a check is added, moved or removed without the ledger changing with it, so the set of assertions a root CI run does not make is counted and changes only in review. When the unit suite runs as uid 0, the test also logs every entry, so a verbose CI log names the tests that stood down. Add a ledger entry only when chmod is unavoidable; when you remove a check, remove its entry.

## Removed-Command Vocabulary Guard

Two guards keep removed commands from re-entering text a user reads:

- `internal/generators/removed_vocabulary_test.go` (unit suite) sweeps the **rendered output of every generator**. Generated text may never name a removed command.
- `tests/integration/docsagreement/removed_vocabulary_source_test.go` (integration tier) sweeps **every hand-written text file in the repository**: Go source, docs pages, Dockerfiles, workflows, and taskfiles. It reads the repository root, which is why it is not a unit test. It lives in the `docsagreement` package, which needs no Golem binary, so `docs-link-check.yml` runs it on docs-only and root `*.md` pull requests that `ci.yaml` skips.

Hand-written text sometimes has to name a removed command, for example in a migration note, an ADR, a read-only backward-compatibility anchor, or a guard test. Those uses opt out in place with a marker instead of a path list:

| Marker | Scope | Use for |
|--------|-------|---------|
| `removed-vocabulary:allow-file` | The whole file | Migration guides, ADRs, frozen legacy fixtures, and guard tests |
| `removed-vocabulary:allow` | Its own line and every following line up to the next blank line. A line holding only `//`, `#`, or `>` counts as blank | A single migration note or backward-compatibility comment |

A marker only counts when it begins a comment (`//`, `#`, or `<!--`), so prose that mentions a marker, like this page, does not exempt itself. In Markdown, put the marker in an HTML comment on its own line directly above the paragraph:

```markdown
<!-- removed-vocabulary:allow -->
> **Migration note.** `gol init` was removed.
```

The sweep also fails on a marker that exempts nothing, so a marker has to be removed once the text it covers goes away.

## Retired-Name Guard

`.github/scripts/assert-no-banned-terms.sh` fails when a retired vendor or feature name, or the name this tool had before, appears in file contents, file names or commit messages. Every term is checked against the working tree, the index and every commit of a range. The term tables are at the top of the script. The only exception is the former tool name in the content of `projects/golem/internal/generators/previous_name.go` and `projects/golem/internal/generators/testdata/previous_name_workspace.txtar`, which the workspace name migration needs; those two files are still checked for every other term. Checksum files (`go.sum`, lock files) are matched on everything except their hash columns. `tests/integration/guard_banned_terms_test.go` runs it against the repository.

```bash
.github/scripts/assert-no-banned-terms.sh               # working tree
.github/scripts/assert-no-banned-terms.sh --staged      # the index
.github/scripts/assert-no-banned-terms.sh main..HEAD    # every commit in a range
```

A term retired after history that contains it was committed goes in `LATE_TERMS`. The working tree and the index are always checked for those, but a commit range checks them only in `LATE_TERMS_SINCE` and its descendants, because older history is not rewritten. If that commit is not part of `HEAD`'s history (a rewritten or shallow clone), every commit is checked for every term. A rebase or squash that replaces the commit needs the constant updated.

Binary files are scanned too. A large compressed asset can match by chance; re-encode it until it does not.

## Environment Variables

These are set automatically by the task runner, but are useful to know for debugging:

| Variable | Purpose |
|----------|---------|
| `GOLEM_BIN` | Path to the Golem binary under test (required) |
| `GOLEM_REPO_ROOT` | Repository root, so the guard tests can reach `.github/scripts/` and sweep hand-written files (see [Removed-Command Vocabulary Guard](#removed-command-vocabulary-guard)). The unit suite runs in a container with only `projects/golem` mounted, which is why those tests live in the integration suite; they **fail** rather than skip when the root cannot be resolved, since a guard test that skips itself is indistinguishable from a guard that passes |
| `GOCOVERDIR` | Directory for binary coverage data output |
| `NO_COLOR=1` | Disables colored output for stable test assertions |
| `HOME` / `GOLEM_CONFIG_DIR` | `HOME` points at the fixture temp dir and `GOLEM_CONFIG_DIR` at its `.golem/` subdirectory, overriding platform defaults so config reads and writes stay isolated (never `/etc`) |

## Coverage Tracker

For a full command-by-command breakdown of what is and isn't covered by integration tests, see [`INTEGRATION_TEST_TASKS.md`](https://github.com/duplicateguid/golem/blob/main/projects/golem/tests/INTEGRATION_TEST_TASKS.md) in the test directory.
