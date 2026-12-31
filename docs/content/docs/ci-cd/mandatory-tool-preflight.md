+++
title = "Mandatory tool preflight"
description = "How Golem checks the required toolchain against minimum supported versions on preflight: fail-fast in CI, warn with a copy-pasteable fix locally. Golem never installs tools."
icon = "verified"
date = "2026-08-14T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 430
+++

Golem's preflight is a **check-only** gate. On (almost) every command it
verifies that every **required** tool the command needs is present on `PATH`
and reports a version at or above the minimum this CLI supports. There is no
upper bound: a newer tool is never flagged. It reacts to anything missing or
below the minimum with a deliberately different strictness in CI and on a
workstation.

- **Go packages:** `internal/preflight` (`ToolCheck`) and
  `internal/preflight/toolreq` (the table of required tools and their minimum
  supported versions).

{{% alert context="info" %}}
**Golem core never installs tools.** It does not bootstrap aqua,
does not run `aqua install`, does not copy a manifest into its config dir, does
not export aqua's configuration variables and does not edit your shell profile.
aqua is no longer required by core. To install the toolchain, opt in to the
`tools` plugin:

```bash
gol plugin install tools && gol tools install
```

See the [`tools` plugin](/docs/plugins/tools/) for its wizard, commands and
where it puts files. CI images built from [golem-runner](../../contributing/ci-runner-image/)
already carry every required tool and need no action.
{{% /alert %}}

## What it checks

Each required tool has a **minimum supported version** and one or more
**operations** it is needed for. Both live in the `toolreq` table compiled into the CLI:

| Binary | Supported version | Operations |
| --- | --- | --- |
| `task` | `>=3.40.0` | build, test, deploy, publish |
| `syft` | `>=1.46.0` | sbom |
| `grype` | `>=0.115.0` | scan |

Versions come from the `semver` plugin rather than from a tool on `PATH`, so it
is not a row of this table; the preflight checks it separately (see
[semver plugin check](#semver-plugin-check)).

`gol preflight --list-mandatory` prints the same table for scripts; see
[`gol preflight`](/docs/cli-reference/preflight/#listing-the-mandatory-tier---list-mandatory).

These are the only tools core cannot work without. **docker, helm, kubectl, gh
and hauler** are needed by some commands only, so the preflight does not check
them, has no minimum version for them and never asks for them up front: the
command that runs one reports it when it cannot (see
[Missing binary at execution time](#missing-binary-at-execution-time)).

### Operation scoping

The check is **scoped to the operation the running command performs**. `gol build go` compiles with `task`; it never generates an SBOM
or scans one, so demanding `syft` and `grype` would be enforcement without purpose
— and it wedged CI on a runner image that legitimately lacks them. Scoping asks
for the right tools; it does not relax the policy below, which still applies in
full to whatever is in scope.

Note that the `semver` plugin is required by more than `repo-version`: build,
deploy, publish and validate all resolve the artifact version through it
(`Deps.ResolveVersion`), so they declare `version` too. The scoping is therefore
honest about that dependency and reports it in the preflight rather than deep
inside the builder. `gol test` resolves no version, so it does not declare it.

Commands are mapped to operations by **command path** in
`cmd/preflight_operations.go`. Resolution walks the cobra parent chain from the
leaf towards the root and takes the first match, so a parent entry covers its
whole subtree (`build` covers `build go`) and a child entry refines it
(`build sbom` needs syft, not the build toolchain). Paths, not leaf names:
two commands named `detect` or `list` under different parents are different
commands.

Worked examples:

| Command | Operations | Demanded |
| --- | --- | --- |
| `gol build go <project>` | build, version | `task`, `semver` plugin |
| `gol repo-version --json` | version | `semver` plugin |
| `gol build sbom` | sbom, version | `syft`, `semver` plugin |
| `gol publish images` | publish, version | `task`, `semver` plugin |
| `gol deploy chart` | deploy, version | `task`, `semver` plugin |
| `gol deploy profiles list` | *(none)* | *(none — it only reads `chart-overrides/`)* |
| `gol config` | *(none)* | *(none — the toolchain checks are skipped)* |

Two safety properties keep the scoping from becoming a hole in the gate:

- A command that maps to **nothing** falls back to the *entire* table, so
  forgetting to map a new command can only over-check, never under-check.
- Every row of the table declares at least one operation, and a test enforces
  it, so a tool can never be added to the table and then quietly excluded from
  every command.

The semver plugin check is gated on the same scoping (the `version` operation),
so a command that needs no version does not run it.

Presence is resolved on **`PATH`** (`exec.LookPath`), exactly as your shell
resolves it. Golem does not care how a tool got there — a package manager, a
manual download, the `tools` plugin or a baked image all count. Whichever copy
resolves first is the one that is checked, and the one Golem runs.

## Supported versions

Every row has an inclusive minimum (`Min`), rendered as a range such as
`>=1.0.0`. **There is no upper bound**: a version newer than the minimum is
never flagged, however many majors ahead it is, so a newer system copy (a
syft 2, say) is never reported and never replaced:

- **A pre-release of a minimum is below it** (`1.2.0-rc1` does not satisfy
  `>=1.2.0`).
- **syft and grype stay coupled through their minimums**. grype links a
  specific syft and reads its SBOMs, so the two minimums move together.
- **The semver plugin's contract major is checked separately.** The
  [semver plugin check](#semver-plugin-check) is what rejects a major the CLI's
  repo-version JSON contract cannot parse.

Core holds **minimums, not pins**. The exact versions that get installed live in
the [toolchain manifest](../../contributing/aqua-manifest/), which the `tools` plugin and the
golem-runner image consume. A repository guard keeps the pin of every tool core
checks at or above the minimum declared here, so the image can never bake a tool
that this CLI rejects. No version literal appears in the checking code itself.

## Verdicts

Each in-scope tool gets exactly one of **five** verdicts. `out-of-range` is a
first-class one — never folded into `missing`, which would tell you to install
something you already have:

| Verdict | Meaning |
| --- | --- |
| `in-range` | Present on `PATH`, and the version it reports is at or above `Min`. The only satisfied verdict. |
| `out-of-range` | Present, but the version it reports is below `Min`. |
| `missing` | Not on `PATH` at all. |
| `unrecognized` | Present, and the version probe **completed cleanly but its output was not recognised**. |
| `unverifiable` | Present, but the version probe **did not complete** — exec error, timeout, wedged binary. |

The last two both mean "the range is currently unenforced for this tool", but
they are kept apart because they have opposite causes and therefore opposite
verdicts in CI. `unverifiable` is an **environmental** fault and is transient,
so a flaky probe must never block a release. `unrecognized` is a defect in
**this repo's probe table** — either the tool changed its output format upstream
or the anchor was wrong — and it is not transient: the range stops being
enforced while everything reports green. A control that keeps reporting success
after it has stopped verifying anything must not pass in the environment that
gates the release, so in CI that verdict is fatal, and the error names the tool,
the anchor that failed and the raw output so the one-line fix is obvious.

Unreadable output is never rounded to a version. If the anchored pattern finds
nothing — or finds two *different* versions — the probe fails closed rather than
adopting whichever token appeared first. Guessing which number identifies the
tool is precisely the defect this check exists to prevent.

### Per-tool version resolution

There is no generic `--version` parser, because tools agree on neither the flag
nor the output shape. Each required binary therefore has a documented strategy in
`toolVersionProbes` (`internal/preflight/toolversion.go`):

| Tool | Probe | Notes |
| --- | --- | --- |
| `task` | `--version` | Bare version on newer releases, `Task version: vX.Y.Z` on older ones. |
| `syft`, `grype` | `--version` | `<name> X.Y.Z`. |

Adding a required tool without a probe fails a test, so a tool can never join
the table with an unenforceable range.

### Cost

Version resolution is the only part of the preflight that must **execute** the
tools it checks, so it is confined to the **cache-miss path**: the preflight
runs its checks only when no success stamp covering the running command is
present or fresh (24h by default), exactly like the semver plugin
check. The cache-hit path — every other invocation — still
performs a single small file read and nothing else, and a perf-budget test
counts the version-resolution seam so a regression onto the hot path fails the
build.

Within the cache-miss path the phase is bounded twice: probes run concurrently
(so the cost is roughly the slowest tool, not the sum), and the whole phase
shares one 10s deadline, so a wedged binary degrades to `unverifiable` instead
of hanging the CLI. Operation scoping shrinks it further — `gol build go`
probes the one tool it needs, not all three.

## Policy: CI vs. local

| Situation | Behaviour |
| --- | --- |
| **Every in-scope tool `in-range`** | Zero output, **no network**. A correctly provisioned machine or image is a silent no-op. |
| **Local + `missing`** | **Warn and continue**, with the [remediation hint](#the-remediation-hint). No stamp is written, so the warning repeats on every command until the tool is fixed. |
| **Local + `out-of-range`** | Warn and continue, naming the version found, the copy that resolved and the supported range, with the hint. No stamp. |
| **Local + `unrecognized`** | Warn and continue. The defect is in this repo's probe table, not the developer's machine. No stamp. |
| **CI (`CI=true`) + `missing`** | **Fail fast.** Non-zero exit, **no install attempt**; the error names every missing tool, prints the hint and the runner-image line. |
| **CI (`CI=true`) + `out-of-range`** | **Fail fast.** The error reports the version found, the supported range and the copy that resolved. |
| **CI (`CI=true`) + `unrecognized`** | **Fail fast.** The error names the tool, the failing anchor and the raw output. |
| **`unverifiable`**, CI or local | Warn and continue. The fault is environmental and transient, and the check never asserts a version it could not observe. |

**Why locally a missing tool warns rather than blocks.** A command's operation
scope is a conservative over-approximation — an unmapped command falls back to
every operation — so blocking would stop commands that never execute the tool.
Instead the warning repeats on every run until the environment is fixed (no
success stamp is written), and the command that eventually needs the
tool fails with the same hint (see
[Missing binary at execution time](#missing-binary-at-execution-time)).

**Why CI fails fast.** CI images are expected to be pre-provisioned. Installing
at runtime — slow, network-dependent, non-deterministic — is never attempted
there, and a pipeline running against a tool this CLI does not support must not
report green. [`gol preflight --check`](/docs/cli-reference/preflight/) keeps
the same gating semantics everywhere.

Operation scoping is unchanged by any of this: the policy applies only to
the tools the running command needs.

### The remediation hint

Every warning and error about a `missing` or `out-of-range` tool ends with the
same copy-pasteable fix. It is rendered once and shared by the local warning,
the CI error, [`gol preflight --json`](/docs/cli-reference/preflight/#machine-readable-output---json)
and the error when `task` is missing at execution time, so they can never disagree.
On linux/amd64:

```text
⚠️  preflight: 1 required tool missing:
    • syft (supported: >=1.46.0)
    → gol plugin install tools && gol tools install syft
      or download manually: gh release download v1.46.0 --repo anchore/syft --pattern 'syft_1.46.0_linux_amd64.tar.gz' (then extract `syft` onto your PATH)
```

The hint has a fixed shape:

```text
→ gol plugin install tools && gol tools install <bins>
  or download manually: gh release download <tag-of-Min> --repo <repo> --pattern '<asset>' (then extract `<bin>` onto your PATH)
```

- **One plugin line** names every affected tool; then there is **one manual line
  per tool**.
- **The manual line is a download starting point, not an install.** It only
  fetches the release archive of the **minimum** version into the current
  directory — deterministic and always supported — and does nothing else. The
  note in parentheses says what is left to you: extract the binary from the
  archive onto your `PATH`. Nothing is extracted or placed on `PATH` for you;
  that is what the plugin line does
  ([ADR: core checks required tools and never installs them](../../contributing/adrs/required-tools-are-checked-not-installed/)).
- **The plugin line is safe to re-run.** If the `tools` plugin is already
  installed and enabled at the version this Golem ships, `gol plugin install tools`
  succeeds without changing anything, so the `&&` reaches `gol tools install`.
  It stops there in three cases: the installed copy is another version (run
  `gol plugin update tools` first), it is disabled (run `gol plugin enable tools`),
  or it was installed some other way. See [`gol plugin install`](/docs/cli-reference/plugin/).
- **On platforms other than linux/amd64** the prebuilt `tools` plugin is not
  published, so the plugin line is omitted and the first manual line starts
  `→ download manually: `. Asset names follow the platform (for example
  `syft_1.46.0_darwin_arm64.tar.gz`).
- **In CI** a final line is appended:
  `  → in CI: bake it into images/golem-runner (CI never installs tools at runtime)`.

### Missing binary at execution time

The preflight warns; it does not stop a local command. If the command then
actually needs a tool that is not on `PATH`, the failure is still actionable
rather than a bare "executable file not found".

For a required tool:

- **`task`:** the error carries the same [hint](#the-remediation-hint) as the
  preflight warning.

Without the `semver` plugin, a command that resolves a version fails with
``the semver plugin is not installed: install it with `gol plugin install semver` ``.

For a tool the preflight does not check, `internal/toolexec` turns the failed
call into an error that names the tool, the Golem command that needs it and how
to get it, for example
``helm not found on PATH: `gol deploy chart` needs it; install it with `gol tools install helm` (needs the tools plugin: `gol plugin install tools`)``:

| Tool | Remedy the error gives |
| --- | --- |
| `helm`, `kubectl`, `hauler` | `gol tools install <tool>`, which needs the [`tools` plugin](/docs/plugins/tools/). |
| `gh` | Install it from <https://cli.github.com/>, or `gol tools install gh` once the plugin is installed. Golem downloads plugins with `gh`, so the plugin cannot be the only route. |
| `docker` | **Golem never installs docker.** Install [Docker Engine](https://docs.docker.com/engine/install/) or [Docker Desktop](https://docs.docker.com/desktop/) yourself. |

A docker command that runs and fails also asks the daemon whether it answers
(`docker version`, 10s timeout). When it does not, the error reads
`docker daemon unreachable` and tells you to start Docker and check
`DOCKER_HOST`. A command that succeeds is never probed.

## semver plugin check

Golem takes repository versions from the `semver` plugin (golem-semver). The
check runs for commands that resolve a version. It reads the installed plugin's
manifest (it runs no subprocess) and verifies its version is inside the range
this CLI accepts, `^1.0.0`: the
[range](/docs/plugins/writing/self-description/#version-ranges) of the `semver`
requirement, built from the `@v1` repo-version JSON contract
(`semverplugin.CompatibleMajor`):

| Situation | Behaviour |
| --- | --- |
| **Version inside the range** | Silent. |
| **Not installed or unusable, a command that resolves a version** | **Fail**, locally and in CI, with the install command. |
| **Not installed or unusable, a command not in the operation map** | Warn and continue. Such a command is checked for every operation, and a warning never blocks the command that installs the plugin. |
| **Outside the range, local** | Warn and continue. |
| **Outside the range, CI** | **Fail fast** (non-zero exit). |
| **Version unparseable** | Warn and continue (a skew cannot be proven). |

This check is the only part of a command's preflight that reports `semver` as
absent: commands that resolve no version say nothing about it. The
[`gol preflight`](/docs/cli-reference/preflight/) report still lists it.

Install the plugin with `gol plugin install semver` (see
[`gol plugin install`](/docs/cli-reference/plugin/)). For a version outside the
range, the warning gives the command that installs one inside it,
`gol plugin install 'semver@^1.0.0' --force`; or use a Golem release that
supports the version you have. A [workspace lock](/docs/plugins/workspace/) that
pins `semver` decides which installed version is checked inside that workspace.

The installed plugin version, and whether it is compatible, is also shown in the
[`gol preflight`](/docs/cli-reference/preflight/) report, alongside the CLI
version, the reusable CI ref the generated workflows call (`v1`), and each
plugin's declared Golem versions. A plugin whose
[`golemVersion` range](/docs/plugins/writing/self-description/#golemversion-and-golemmajor)
(or, without one, `golemMajor`) does not include the CLI is warned about,
report-only: `plugin "x" supports Golem >=1.4.0 but this CLI is 1.2.0 — it may be
incompatible (report-only; not disabled)`.

## Output

The satisfied path is **completely silent** so CI logs stay clean. Findings are
printed to stderr, grouped by verdict, each followed by the
[hint](#the-remediation-hint) where one applies:

```text
⚠️  preflight: 1 required tool outside the supported range:
    • task 3.12.0 at /usr/local/bin/task (supported: >=3.40.0)
    → gol plugin install tools && gol tools install task
      or download manually: gh release download v3.40.0 --repo go-task/task --pattern 'task_linux_amd64.tar.gz' (then extract `task` onto your PATH)
```

## Caching

Verification runs on a **cache miss** only. A successful run writes a
`preflight-ok` stamp in the config dir recording **what that run verified**, and
a later run is a no-op only while a stamp *covering it* is fresh
(`preflight.cacheTTL`, default 24h). The stamp is written **only when every
check verified its requirement as satisfied**, so a failed CI check re-runs next
time. Bypass the whole preflight with `GOLEM_SKIP_PREFLIGHT=1` or
`--skip-preflight` (debugging only).

A command that verifies no tools, or that only previews (`--plan`,
`--dry-run`), writes the stamp only into a config dir that already exists; it
never creates one.

### Warnings are not stamped

Every "warn and continue" outcome in the [policy table](#policy-ci-vs-local) —
a tool that is missing or out of range, an unrecognised or incomplete version
probe, a missing semver plugin, a skewed major or a version that could not be read — lets the command run but writes **no**
stamp (`preflight.ErrTolerated`). Something in scope was not verified as
satisfied, so the next invocation checks again and warns again, until the
environment is fixed. Before this, the warning printed once and then fell
silent for the whole TTL.

Re-checking is cheap: the version probes run concurrently under a short budget,
and nothing is ever installed.

### What the stamp records, and when it is honoured

The stamp is a JSON document:

```json
{
  "format": 4,
  "stampedAt": "2026-10-02T12:25:40Z",
  "cliVersion": "1.0.0",
  "requirementsDigest": "sha256:…",
  "strict": true,
  "operations": ["build", "version"],
  "semverVersion": "1.0.0"
}
```

A cache hit requires **all** of the following, and every recorded field is
compared:

| Field | Honoured when |
| --- | --- |
| `format` | equal to the format this build writes — an unreadable claim is re-earned, not guessed at |
| `stampedAt` | within `preflight.cacheTTL`, and not in the future (a backwards clock voids it) |
| `cliVersion` | equal — a different build ships different checks |
| `requirementsDigest` | equal — a digest of the required-tool table, so a range change means what was verified is no longer what is required |
| `strict` | the recorded policy is at least as strict as the current one: a CI stamp satisfies a local run, a local stamp never satisfies CI |
| `operations` | a **superset** of the current command's scope |
| `semverVersion` | equal to the installed `semver` plugin's manifest version, for a command scoped to `version`: installing another version, or removing or disabling the plugin, re-runs the check |

The operation subset rule is the important one. It is one-directional: a run that
verified `{build, version}` covers a later `repo-version` (`{version}`),
but a run that verified `{version}` does **not** cover a later `build go`,
and a metadata-only command scoped to `{}` covers nothing but another `{}`
command. A stamp that recorded no
scope would let any successful run vouch for every later one: a `gol plugin list`,
which verifies zero tools, would disable the mandatory gate for 24 hours.

Stamps are never merged. A stamp always describes the single run that wrote it,
so alternating between commands with different scopes re-verifies rather than
accumulating a claim no single run ever made.

The cache-hit path reads that one small file and does nothing else — no `stat`,
no `exec.LookPath`, no subprocess, no network call — and a perf-budget test
counts every one of those seams so a regression onto the hot path fails the
build.

## Configuration

Behaviour is policy-only; the `toolreq` table owns *which* tools are required
and their minimum versions.

| Key | Default | Effect |
| --- | --- | --- |
| `preflight.cacheTTL` | `24h` | How long a success stamp is honoured before the checks re-run. |

## Wiring

The preflight is composed **once, centrally**, in the root command's
`PersistentPreRunE` (`cmd/preflight.go`). `cobra.EnableTraverseRunHooks` is enabled
so the root hook runs even for commands that define their own `PersistentPreRun(E)`
(build, deploy, publish, test, eject, generate).

Every command except the `version`, `help`, `completion`, `preflight` and
`ci detect` utilities runs the gate. That skip list answers a narrow question —
*must this command survive a completely broken environment?* — and is keyed on
**command path**, matched against the whole parent chain, so an entry covers its
subtree (`completion` covers `completion bash`) and a leaf name can never exempt
an unrelated command elsewhere in the tree. The separate question *does this
command need tools?* is answered per operation (see [What it checks](#what-it-checks)),
which is why a metadata-only command needs no skip-list entry.

The bare `gol update` (the CLI self-updater) is also exempt, but **exactly**,
not by subtree: `update workspace` still runs the gate. The
self-updater is the way out of a broken environment, and it verifies downloads
with the user's own `gh`, as resolved on `PATH` (see
[Integrity Verification](../../cli-reference/update/#integrity-verification)).

Auto-update runs **before** the preflight (a newer binary re-execs and then runs
its own preflight). Inside the preflight the checks are composed into a single
`CheckFunc` in dependency order — required tools → semver plugin → plugins — via `preflight.RunAll`, which returns on the first hard failure. A
warn-and-continue outcome (`preflight.ErrTolerated`) does not stop the
sequence; it is returned once every check has run, and `Run` then continues the
command without writing a stamp. Because `Run` invokes the composed check
only on a cache miss, the tool, semver and plugin checks never run on the hot
(cache-hit) path.

The report-only workspace-drift nag runs on every invocation, even a
cache hit, because it performs no subprocess or network call.
