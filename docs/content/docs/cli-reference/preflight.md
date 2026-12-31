+++
title = "gol preflight"
description = "Check the Golem toolchain against its supported version ranges and report versions, verdicts and shadowing. Never installs anything."
icon = "checklist"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 242
+++

## Synopsis

```bash
gol preflight [flags]
```

## Description

`gol preflight` is the explicit "check my environment" entrypoint and the
authoritative answer to **"what is Golem actually using?"**. 

Golem checks every required tool against a **minimum supported version** (for
example syft `>=1.46.0`) and runs whichever copy your `PATH` resolves first.
There is no upper bound: a newer version is never flagged. This command shows,
for each tool, which copy that is, what version it reports, whether that version
meets the minimum, and which other copies it shadows.

**`gol preflight` never installs anything.** Neither this
command nor the implicit preflight installs tools, bootstraps aqua or edits your
shell profile, and it never changes `PATH` or any aqua variable, so what it
reports is exactly what your shell runs. To install missing tools, use the
[`tools` plugin](/docs/plugins/tools/) — every finding prints the exact command:

```bash
gol plugin install tools && gol tools install
```

The required tools are the ones core cannot work without: `task`, `syft` and
`grype`. It also checks the `semver` plugin, which computes versions. docker, helm, kubectl, gh and hauler are not part of this
command; the command that needs one reports it when it cannot run it (see
[Missing binary at execution time](/docs/ci-cd/mandatory-tool-preflight/#missing-binary-at-execution-time)).

Unlike the implicit preflight that guards every other command, `gol preflight`:

- **ignores the success cache** and always performs a full check of every
  required tool, regardless of operation scope;
- prints a full **versions + tools + plugins report**;
- does **not** trigger the implicit preflight a second time.

It has two modes:

- **Bare (`gol preflight`) reports.** Locally it exits `0` even when tools
  are missing or out of range; each finding is printed as a warning on stderr,
  tools with the [remediation hint](/docs/ci-cd/mandatory-tool-preflight/#the-remediation-hint).
- **`--check` (or CI, `CI=true`) gates.** It exits non-zero on any missing,
  out-of-range or unrecognized tool, a missing or disabled mandatory plugin, or a
  missing or skewed `semver` plugin. See [Exit status](#exit-status).

### Versions report

The report opens with a **Versions** section that answers "what versions is
Golem using?" — the running CLI, the installed [semver plugin](/docs/cli-reference/repo-version/)
(and the version range Golem requires), the tag of the
[reusable workflows](/docs/ci-cd/reusable-workflows/) the generated CI calls, and
each installed plugin with the Golem versions it supports:

```text
Versions:
  golem CLI:          1.0.0
  semver plugin:      1.0.0  (compatible with ^1.0.0)
  golem CI ref:       v1
  plugins:
    • report 1.2.0 (golem >=1.0.0 <2.0.0)
```

An installed semver plugin outside the version **range** Golem's `@v1`
repo-version JSON contract requires (`^1.0.0`; the report names it, and a
prerelease of the floor version, such as `1.0.0-rc.1`, is outside it, while `1.2.0-rc.1` is inside) is flagged as incompatible, the
same judgement the preflight check makes, and a plugin
whose supported Golem versions do not include the running CLI is flagged with
`⚠ outside the golem versions it supports` (report-only — it is never
disabled). The supported versions are the plugin's
[`golemVersion` range](/docs/plugins/writing/self-description/#golemversion-and-golemmajor),
or, without one, every version of its `golemMajor`; a CLI that is not a release
build is never flagged. The line shows that range, as `gol plugin list` does, so
a plugin that declares only `golemVersion` shows it. (`report` above declares
only `golemMajor: 1`, which shows as `>=1.0.0 <2.0.0`; a plugin that declares
`golemVersion: ^1.0.0` shows `^1.0.0`.) The implicit preflight
[enforces the semver contract](/docs/ci-cd/mandatory-tool-preflight/#semver-plugin-check):
a semver plugin outside the required range **warns locally and hard-fails in CI**, and a command that needs a
version fails when the plugin is missing.

### Tools report

For every required tool the report shows the version the binary **at the
resolved path actually reports**, the supported range, the resolved absolute
path and the verdict:

```text
Tools:
  syft     1.46.0        >=1.46.0  /usr/local/bin/syft         (in range)
    ⚠ syft also on PATH (shadowed by /usr/local/bin/syft): /usr/bin/syft
  task     3.12.0        >=3.40.0  /usr/local/bin/task         (OUT OF RANGE)
  grype    (unverified)  >=0.115.0 /home/you/.local/bin/grype  (version unverifiable)
```

A tool that does not resolve on `PATH` shows `-` as its version,
`(not found)` as its path and the verdict `(missing)`.

The verdict is one of:

- **`in range`** — the binary was executed, reported a version, and that version
  is at or above the supported minimum. The version cell is that observation.
- **`OUT OF RANGE`** — the binary reported a version below the minimum. (A
  pre-release of the minimum, such as `1.2.0-rc1`, is below `1.2.0`.)
- **`missing`** — the tool does not resolve on `PATH` at all.
- **`version unverifiable`** — the version probe did not complete (the process
  failed to start, timed out, or exited without printing a version). This is an
  environmental fault, so it warns but never fails the run.
- **`version unrecognized`** — the probe completed but Golem did not recognise
  its output, which means the range is no longer being enforced for that tool.
  Its format changed upstream, or Golem's pattern is wrong. This **fails** in
  the gating modes.

{{% alert context="warning" %}}
**`in range` is reserved for a version that was actually observed** inside the
supported range. Every other state — a version that could not be read, one
Golem did not recognise, or a tool that is simply missing — says so. It means
*"this was checked and it is right"*, never merely *"nothing was found wrong"*.

The version cell is likewise always an **observation** of the file beside it,
or an explicit admission that none was made (`(unverified)`, `-`).
{{% /alert %}}

The report does not say *how* a tool was installed. Golem treats an
aqua-installed copy, a package-manager copy and a manual download alike: the
copy that resolves first on `PATH` is the one that is checked and run.

### Shadowing

When other copies of a binary exist **later** on `PATH`, they are listed under
the tool, so the case where your shell's `which syft` and the copy you expected
disagree becomes a documented one:

```text
    ⚠ syft also on PATH (shadowed by /usr/local/bin/syft): /usr/bin/syft
```

Shadowing is a **note**, not a failure: it never changes the exit code. If the
shadowed copy is the one you meant to use, reorder `PATH`.

### Plugin status

Mandatory plugin status is reported alongside the tools. A missing or disabled
mandatory plugin fails the gating modes (non-zero exit) and is a warning in bare
local mode.

When **no** plugin requirements are registered, the report says so rather than
reporting a pass:

```text
Plugins:
  (no plugin requirements are registered — nothing was verified)
```

A registry with nothing in it produces no findings for the same reason an empty
question paper produces no wrong answers, so it is reported as *nothing
verified*. A genuine pass names the number of requirements that were satisfied:

```text
Plugins:
  (all 3 registered plugin requirements satisfied)
```

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--check` | bool | `false` | Gate: exit non-zero when a required tool is missing, out of range or unrecognized, a mandatory plugin is missing or disabled, or the semver plugin is missing or its major is skewed. Suitable for CI gating and for validating a runner image. Combinable with `--json`. |
| `--json` | bool | `false` | Print the [machine-readable document](#machine-readable-output---json) on stdout instead of the text report. The exit status is identical to text mode. |
| `--list-mandatory` | bool | `false` | Print the required-tool table this CLI checks and exit **without checking anything**. Cannot be combined with `--check` or `--json`. See below. |

### Machine-readable output (`--json`)

`--json` prints one JSON document on stdout. It is a **stable contract**: the
`tools` plugin reads it instead of re-implementing the probes, and scripts and CI
may rely on it. The exit status is exactly what the same invocation would return
in text mode, so `gol preflight --check --json` gates and reports in one run.

```json
{
  "schemaVersion": 1,
  "cliVersion": "1.0.0",
  "platform": "linux/amd64",
  "ci": false,
  "tools": [
    {
      "binary": "syft",
      "path": "/home/u/.local/bin/syft",
      "found": "1.46.0",
      "range": ">=1.46.0",
      "min": "1.46.0",
      "below": "",
      "private": false,
      "operations": ["sbom"],
      "verdict": "in-range",
      "error": "",
      "hint": "",
      "otherPaths": []
    }
  ]
}
```

Top-level fields:

| Field | Type | Meaning |
|-------|------|---------|
| `schemaVersion` | number | Version of this document's shape. Currently `1`. |
| `cliVersion` | string | The running Golem version. |
| `platform` | string | `GOOS/GOARCH`, e.g. `linux/amd64`. Selects asset names in `hint`. |
| `ci` | bool | Whether the CI policy applied (`CI=true`). In CI, `hint` carries the runner-image line. |
| `tools` | array | One entry per required tool, in table order. |

Each `tools[]` entry:

| Field | Type | Meaning |
|-------|------|---------|
| `binary` | string | The executable looked up on `PATH`, e.g. `syft`. |
| `path` | string | The copy that resolves on `PATH`; `""` when the tool is missing. |
| `found` | string | The version that copy reported, without a leading `v`; `""` when no version was observed. |
| `range` | string | The supported range, always `>=<min>`, e.g. `>=1.0.0`. There is no upper bound. |
| `min` | string | Inclusive lower bound, e.g. `1.0.0`. |
| `below` | string | Always `""`: tools have no upper bound. The key is part of the `schemaVersion` `1` shape. |
| `private` | bool | Whether the upstream repository is private, so a manual download needs a GitHub token with access to it. |
| `operations` | array of strings | The operations the tool is required for (`build`, `test`, `sbom`, `scan`, `deploy`, `publish`, `version`). |
| `verdict` | string | One of `in-range`, `out-of-range`, `missing`, `unrecognized`, `unverifiable`. |
| `error` | string | The probe error; set only for `unrecognized` and `unverifiable`, otherwise `""`. |
| `hint` | string | The [remediation hint](/docs/ci-cd/mandatory-tool-preflight/#the-remediation-hint), lines separated by `\n`; `""` when the tool is in range. |
| `otherPaths` | array of strings | Other copies of the binary later on `PATH`, shadowed by `path`. Never `null`; `[]` when there are none. |

**Compatibility policy.** Fields may be **added** to either object without
changing `schemaVersion`, so consumers must ignore fields they do not know.
**Renaming, removing or retyping** a field, or changing a `verdict` spelling,
bumps `schemaVersion`. Consumers should check `schemaVersion` before reading
`tools`.

The document covers the required tools; plugin and semver-plugin findings are
not part of it, but they still set the exit status and are still printed as
warnings on stderr.

### Listing the mandatory tier (`--list-mandatory`)

`--list-mandatory` prints one tool per line as three **tab-separated** fields:
the binary the gate looks up on `PATH`, the supported range, and `public` or
`private` (a manual download needs a token). The list comes from the table
compiled into this binary, so a script that reads it can never disagree with the
gate about which tools are required:

```text
$ gol preflight --list-mandatory
task	>=3.40.0	public
syft	>=1.46.0	public
grype	>=0.115.0	public
```

Exact pins live in the [toolchain manifest](/docs/contributing/aqua-manifest/).

The [CI runner image](/docs/contributing/ci-runner-image/) smoke test uses it to derive
the tools it must find, instead of keeping its own copy of the list.

## Exit status

`--check` and CI (`CI=true`) are the **gating** modes. Bare local
`gol preflight` is the **report** mode: it prints every finding, on the report
and as a warning, and exits `0`.

A version probe that **did not complete** never fails any mode. That fault is
environmental and transient, and a version that could not be read is not
evidence of a skew — it is reported as `version unverifiable` and warned about.

| Finding | `--check` / CI | bare local |
|---------|----------------|------------|
| Required tool missing | fail | warn |
| Required tool out of range | fail | warn |
| Probe output not recognised | fail | warn |
| Mandatory plugin missing or disabled | fail | warn |
| semver plugin missing or major skewed | fail | warn |
| Probe did not complete | warn | warn |
| Shadowing | note | note |

| Code | Meaning |
|------|---------|
| `0` | Nothing in the table above failed for the current mode. |
| non-zero | At least one finding failed for the current mode. |

`--json` does not change the exit status, and `--list-mandatory` always exits
`0`.

## Examples

```bash
# Check the environment and print the full report (never installs)
gol preflight

# CI / runner-image gate: fail if a required tool is missing, out of range
# or unrecognized
gol preflight --check

# Same gate, machine-readable
gol preflight --check --json | jq '.tools[] | select(.verdict != "in-range")'

# Install whatever is missing or below the minimum (needs the tools plugin)
gol plugin install tools && gol tools install
```

{{% alert context="info" %}}
`gol preflight` is exempt from the `--skip-preflight` /
`GOLEM_SKIP_PREFLIGHT` bypass — you asked for it, so it always runs.
{{% /alert %}}
