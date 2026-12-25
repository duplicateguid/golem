+++
title = "gol generate"
description = "Generate project files — interactively via the bare-command wizard, or non-interactively with `all`/per-generator subcommands, with an --update flag to upgrade existing files."
icon = "build"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-25T00:00:00+00:00"
draft = false
toc = true
weight = 232
+++

## Synopsis

```bash
gol generate                        # interactive wizard (no subcommand)
gol generate all [--update]
gol generate <subcommand> [--update]
```

## Description

`generate` owns project-file generation. Run it **with no subcommand** to launch the interactive wizard (preset picker + generator select + per-file keep selection); run `generate all` or a single subcommand to generate **directly and non-interactively** — against the current working directory — for scripting, CI steps, and "upgrade my generated files" workflows.

Use `generate all` to run **every applicable generator in one batch**, or a single subcommand to run just one.

Each subcommand maps to exactly one generator:

| Subcommand | Generates | Underlying generator |
|---|---|---|
| `taskfile` | `taskfile.yml` | Taskfile Generation |
| `gitignore` | `.gitignore` | .gitignore Updates |
| `docs` | `docs/` Hugo site | Documentation |
| `ci` | `.github/workflows/ci.yaml` | CI Orchestrator |
| `docs-workflow` | `.github/workflows/documentation.yaml` | GitHub Pages Workflow |

{{% alert context="info" %}}
**Naming note.** The Hugo deploy workflow subcommand is `docs-workflow` (not `pages`/`ghpages`). This is a deliberate minor asymmetry versus `ci`: `docs` (scaffold) and `docs-workflow` (deploy) pair obviously and tab-complete together, whereas GitHub-specific names would hide the docs relationship.
{{% /alert %}}

## `gol generate` — interactive wizard

Run `gol generate` with **no subcommand** to launch the interactive, generation-only wizard. It walks you through:

1. **Preset picker** — choose a preset (Full Pipeline, CI/CD Pipeline, Local Dev Only, Documentation Only) or **Custom** to select individual generators.
2. **Generator select** — for Custom, a multiselect of every applicable generator (all pre-selected; deselect any you want to skip).
3. **Keep selection** — for existing `.github/workflows` files, a multiselect of which to keep. **Selected** files gain the `# golem:keep` marker so they are never overwritten; **deselected** files are deleted before regeneration.

The wizard then renders and writes the selected generators, honoring `# golem:keep` throughout (unmarked workflows are backed up to `.github/workflows.old/` before regeneration).

{{% alert context="info" %}}
**Generation-only.** The wizard performs **no** tool installation or environment checks. Environment checks are the [preflight](../../ci-cd/mandatory-tool-preflight/)'s job; tool installation is the opt-in `tools` plugin's (`gol plugin install tools && gol tools install`). It is purely a file-generation surface.
{{% /alert %}}

{{% alert context="warning" %}}
**Requires a TTY.** The wizard needs an interactive terminal. In a non-interactive context (CI, pipes) `gol generate` exits with a message pointing at `gol generate all` (or a specific subcommand) instead of hanging on a prompt.
{{% /alert %}}

```bash
# Launch the interactive wizard
gol generate
```

## `generate all` — non-interactive batch generation

`gol generate all` renders **every applicable generator** (each one whose `Detect` matches the repository) and writes the results in one pass. It is the non-interactive, scripted equivalent of the interactive `gol generate` wizard's "generate everything" step — no prompts, no preset picker, driven entirely by the detected repo layout and flags.

Internally it is the read-only render plan followed by its write half: Golem renders all generators to memory (zero writes), then reconciles each rendered file onto disk according to its write mode:

| Write mode | Behaviour |
|---|---|
| create | Written once; an existing file is left in place. |
| merge | Written as the full non-destructive merge result (only missing pieces added). |
| overwrite-guarded | Refreshed from the latest template — but only when the file is missing, or when `--update` is passed. |

Generators run in the canonical `AllGenerators` order, so output is **deterministic**. Files carrying the `# golem:keep` marker are **never** overwritten, in either mode. A managed docs layout or archetype whose content matches no template Golem has ever shipped is treated the same way: the repo has customised it, so it is the repo's and is never refreshed (see [Customised docs layouts](#customised-docs-layouts)). `generate all` exits non-zero if any generator fails to render or write.

```bash
# Generate every applicable file for the current repo
gol generate all

# Refresh existing overwrite-guarded files (workflows, managed docs) too
gol generate all --update
```

{{% alert context="info" %}}
`generate all` applies files straight from the render plan. Write-time side effects of the per-generator `Generate` (Dockerfile `COPY`-path rewrites, `hugo mod` upgrades, ADR-CSS reconciliation) are intentionally **not** part of the plan; run the matching single subcommand (e.g. `gol generate docs --update`) when you need those.
{{% /alert %}}

## Per-subcommand reference

### Why the build generators aren't exposed

The interactive `gol generate` wizard also registers **Build Projects**, **Build Containers**, and **Build Helm Charts** generators. These are *metadata markers* — their `Generate` step writes nothing. The build wiring itself lives in Golem's single-entry reusable workflow: `gol generate ci` emits a **thin** `ci.yaml` that owns only the repo's `on:` triggers and a single job which `uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@v1` with the `GOLEM_TOKEN` secret, a union `permissions:` block and the `golem-version` release line every job installs. All detection, sequencing and per-job permissions live in that workflow, and the floating `v1` tag delivers CI improvements with no `gol generate` re-run. So **`gol generate ci` already covers projects, containers and charts** — there is no separate `generate build-*` subcommand. To expand the thin wrapper into the full inline orchestration and own it yourself, run [`gol eject ci`](../eject/).

The generated triggers have no paths filter: every pull request starts CI, a
[docs-only change](../../ci-cd/single-entry-ci/#documentation-only-changes) skips the
build inside the run, and `ci / CI result` is the one check to
[require in a ruleset](../../ci-cd/single-entry-ci/#requiring-one-check). Changing an
older `ci.yaml` is the job of
[`gol update workspace`](../update/#the-paths-filter-of-an-older-ciyaml).

## Flags

| Flag | Description |
|---|---|
| `--update` | Refresh existing **overwrite-guarded** files (workflows, managed docs) from the current templates. Never rewrites `golem:keep` files or create-mode scaffolds you own. See [Update semantics](#update-semantics). |

The **subcommands** deliberately have **no `--yes` flag**. Invoking a subcommand *is* the confirmation — there is no interactive prompt to auto-answer. The interactive flow lives at bare `gol generate` (no subcommand); `generate all` and the per-generator subcommands are already non-interactive.

## Update semantics

`generate` uses a simple two-state model:

- **Default (no flag)** — create-or-merge. Create the file if it's missing; if it already exists, apply only the generator's **non-destructive merge**. An existing, unmarked overwrite-style file is **never clobbered**.
- **`--update`** — opt into refresh: re-apply the newest templates to existing **overwrite-guarded** files and merge in template bug-fixes.

### Choosing between `--update` and `gol update workspace`

The two commands differ in **scope**, not in how much of your own content they
are willing to discard — neither rewrites a `golem:keep` file or a create-mode
scaffold you have written into:

| Command | Scope |
|---|---|
| `gol generate all --update` | Refreshes whole overwrite-guarded templates (workflows, managed docs) from the current CLI. |
| [`gol update workspace`](../update/#gol-update-workspace) | Reconciles Golem-managed **sections** in place, section by section, with accept/decline review. Can also migrate a fat `ci.yaml` to the thin single-entry form. |

The `# golem:keep` marker is **always honored**, in both modes — a file carrying it is never overwritten. (To let `--update` refresh a Golem-generated `ci.yaml`/`documentation.yaml`, remove the `# golem:keep` line first; Golem writes that marker by default so these workflows are protected unless you opt out.)

### Customised docs layouts

The docs scaffold overrides several Lotus Docs layouts (`docs/layouts/**`) and
archetypes (`docs/archetypes/adr.md`, `default.md`). Golem refreshes such a
file only while it still holds a template Golem rendered — the current one or
any earlier release's, ignoring CRLF line endings. Once a repo edits it (a
Mermaid loader, a custom landing page, its own sidebar), its content matches no
Golem render and the file is the repo's: `generate --update`,
`update workspace` and the drift check all leave it untouched, exactly as if it
carried `golem:keep`. Delete the file to take the current template again.

The starter content pages (`getting-started`, `configuration`, `contributing`)
are written only when Golem scaffolds a docs site from scratch; a repo that
already has `docs/hugo.toml` or `docs/content/` never gains them.

### Per-generator matrix

| Subcommand | Default (no flag) | `--update` |
|---|---|---|
| `taskfile` | Create `taskfile.yml` if missing, else add only the **missing** required tasks; never touch user-edited task bodies, and [keep your layout](../../development/generation-internals/#the-taskfile-merge-keeps-your-lines). | **Same as default** + prints a no-op notice (the merge is already non-destructive). |
| `gitignore` | Append only missing required entries; existing lines untouched. | **Same as default** + prints a no-op notice. |
| `docs` | If `docs/` is missing → scaffold the full Hugo site. If it exists → leave the tree as-is (refuse with a message; pass `--update` to refresh). | Refresh golem-**managed** layouts/partials/archetypes still carrying a Golem render from the latest templates (bug fixes) — [customised ones](#customised-docs-layouts) are skipped — bump the `go` directive in `docs/go.mod` to Golem's target Go (gated on your local Go version), then run `hugo mod get -u && hugo mod tidy` in `docs/` to update dependencies. User content and `hugo.toml` are untouched. |
| `ci` | Write `ci.yaml` if missing. If it exists and is unmarked → **refuse** (exit 0, no write); pass `--update` to refresh. | Overwrite `ci.yaml` with the freshly-rendered template. |
| `docs-workflow` | Write `documentation.yaml` if missing. If it exists and is unmarked → **refuse** (exit 0, no write); pass `--update` to refresh. | Overwrite `documentation.yaml` with the latest template. |

Chart value overrides live under
`chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml`. You create those
directories and files: Golem writes none of them, and existing override
directories are left untouched. For a repository with charts, `taskfile` and the
interactive wizard create an empty `chart-overrides/` directory if there is none;
`generate all` does not.

{{% alert context="info" %}}
**`--update` no-op notice.** For `taskfile` and `gitignore`, `--update` currently has no extra effect over the default merge (the merge is already non-destructive). To avoid confusion, these subcommands print a short notice when `--update` is passed, e.g. `taskfile: --update has no extra effect yet — the task merge is already non-destructive`. Per-section refresh of Golem-managed regions builds on the `# golem:generated` markers described in [Section markers](#section-markers).
{{% /alert %}}

## Project directory names

Golem turns each directory under `projects/` into a `build-<name>` task, a
`golem:generated build-<name>` section marker, a `PROJECT_NAME` YAML value and a
`gol build <lang> <name>` shell argument. A name must survive all four.

A project name may contain **letters** (including non-ASCII — `café-service` is
fine), **digits**, and `-`, `_`, `.`, and must contain at least one letter or
digit. A name outside that set is **rejected with an error naming the
directory**, rather than silently producing a broken taskfile:

```console
$ gol generate all
   ERROR
  project directory "my api": a space cannot appear in a project name — golem
  derives the `build-my api` task name, its `golem:generated` marker and a shell
  argument from it, and a space does not survive all three; rename the directory
  using letters, digits, hyphen, underscore or dot
```

{{% alert context="warning" %}}
**Why rejection rather than normalisation.** Golem does not quietly rewrite
`my api` into `my-api`. If `my-api` also existed, two project directories would
collapse onto one task name — replacing a visibly broken task with a silently
shadowed one. Rejection cannot do that.
{{% /alert %}}

## Container directory names

Each container directory under `images/` that needs staging becomes a
`stage-artifacts-<container>` task with its own `golem:generated` markers.
Nested layouts are supported: `/` is flattened to `-`, so `images/team/base/go`
becomes `stage-artifacts-team-base-go`.

Every `/`-separated segment of a container path follows the project-name rules
above (letters, digits, `-`, `_`, `.`, at least one letter or digit). Golem also
rejects two container directories that flatten to the **same** task name, such
as `images/a/b` and `images/a-b`, because one of them would never be
staged. Both cases fail `generate`, `eject` and `update workspace` with an error
naming the directories:

```console
$ gol generate all
   ERROR
  container directories "a-b" and "a/b" both derive the task name
  "stage-artifacts-a-b" — golem flattens `/` to `-` in container names, so one
  of them would never be staged; rename one of the directories
```

## File ownership: `golem:keep`

`# golem:keep` is the **authoritative, file-level ownership marker**. A file whose
**first line** carries it is user-owned: `generate` (every mode, including
`--update` and `generate all`), and `update workspace` drift, **skip it
entirely** — it is never overwritten, merged into, backed up, or flagged.

There are two ways a file gains the marker:

- **You take ownership.** Run [`gol eject workflow <name>`](../eject/#eject-workflow--in-place-golemkeep-marker)
  to stamp a generated workflow (`ci.yaml`, `documentation.yaml`) with
  `# golem:keep` in place, or add the line yourself as the first line of any
  generated file. From then on the file is yours.
- **Golem protects it by default.** The interactive wizard's **keep selection**
  step (and the workflow generators) write `# golem:keep` onto workflows you
  choose to keep, so they are safe from future regeneration. Deselected
  workflows are backed up to `.github/workflows.old/` and regenerated.

To hand a file back to Golem, **delete the `# golem:keep` line** and re-run the
relevant `gol generate` subcommand (with `--update` for overwrite-guarded
files such as `ci.yaml`/`documentation.yaml`).

The marker is honored uniformly by the read-only render plan via the exported
`IsOwned` predicate (see [Generation internals](../../development/generation-internals/)),
so every consumer — `generate`, `eject`, and `update` — agrees on ownership.

## Section markers

Generated files that carry independently-owned regions wrap each region in a
pair of **`golem:generated`** comment markers:

```text
# golem:generated <name> <version> [sha256:<digest>@<cli-version>]
…Golem-managed content…
# golem:generated-end <name>
```

The comment syntax matches the file family (`#` for YAML / properties /
`.gitignore` / Dockerfiles, `{{/* … */}}` for Hugo layouts, `<!-- … -->` for
Markdown), and the version stamp is the CLI **major** version. Because markers
are comments they never change how a file is interpreted, and generation is
**idempotent**: re-running `generate` strips and re-emits the markers in place,
so the parse→re-emit round-trip is byte-stable.

`taskfile.yml` task markers also carry a **content-hash stamp**. It is the first
12 hex digits of the SHA-256 of the body Golem wrote (line endings normalised to
LF), followed by the full CLI version that first wrote it. The stamp records
provenance: while the body still matches it, nobody has edited that task, so a
**newer** `gol update workspace` can move it to its template automatically
(see [update](../update/)). An older CLI never replaces a body a newer one
wrote. Golem only creates a hash when it
writes a body that is exactly the template. If you edit the body, the hash stops
matching and stays that way, so the task is treated as yours to review. Don't
edit the hash by hand.

These markers are what light up **per-section** ownership: `gol eject task
<step>` seeds a single section, `gol update workspace` reports drift per
section, and the severity manifest classifies a change by section name. The
section-name vocabulary is fixed and shared across those consumers:

| File | Section name(s) |
|---|---|
| `taskfile.yml` | one per managed task: `default`, `build-<project>`, `build-projects`, `install-charts`, `test-charts`, `stage-artifacts`, `stage-artifacts-<container>`, `clean-project`, `clean-projects` |
| `.gitignore` | `gitignore-entries` (the block of Golem-managed ignore paths) |

**CI workflows are intentionally section-less.** `ci.yaml` and
`documentation.yaml` are whole-file artifacts owned via the file-level
`# golem:keep` marker rather than per-section `golem:generated` markers —
their jobs are regenerated as a unit, so per-section granularity would add no
value. Ejecting or protecting a workflow works at file granularity (see
[`eject workflow`](../eject/#eject-workflow--in-place-golemkeep-marker)).

### `docs --update`: managed refresh + Hugo module update

On an **existing** `docs/` tree, `gol generate docs --update` does three things:

1. **Refreshes managed templates** — rewrites only the Golem-managed Hugo files (layouts, partials, archetypes, the ADR layout) from the embedded templates, pulling in any template bug-fixes. Scaffold-only files (`hugo.toml`, content pages, `custom.css`) are left alone, and any file carrying `# golem:keep` is skipped.
2. **Bumps the `go` directive in `docs/go.mod`** — raises it to the Go version Golem itself targets (the current latest), so `hugo mod tidy` resolves against an up-to-date toolchain. This is **gated on your local Go**: the bump only runs if `go env GOVERSION` is at least Golem's target. If your local Go is older, the bump is **skipped with a warning** telling you to update Go (e.g. `local Go go1.25.0 is older than golem's target go1.26.4 — update Go to refresh docs/go.mod; skipping bump`). Only the single `go` line changes; the rest of `go.mod` is untouched.
3. **Updates Hugo modules** — runs `hugo mod get -u && hugo mod tidy` in `docs/` to update `docs/go.mod` and `docs/go.sum` to the latest theme/module versions.

{{% alert context="info" %}}
The `go.mod` bump is non-fatal and order-sensitive: it runs **before** the Hugo module commands so `tidy` sees the new `go` directive. A missing `go` binary, an older local Go, or a write failure only produces a warning — the managed-template refresh has already succeeded.
{{% /alert %}}

{{% alert context="warning" %}}
`hugo` is not a default Golem tool. If `hugo` is not on your `PATH` — or the `hugo mod` commands fail — the module-update step is **skipped with a warning** and the managed-template refresh still succeeds. Install Hugo to get dependency updates.
{{% /alert %}}

On a **missing** `docs/` tree, `--update` just scaffolds the site. The freshly-generated `go.mod` is already stamped with Golem's target Go version, so no bump or module update runs.

## Exit codes

`generate` is built to be composable inside "generate all" loops and CI steps:

- A generator whose `Detect` step finds nothing applicable (e.g. `taskfile` with no projects, charts or images) **skips with a message and exits 0**.
- The overwrite-guard refusal for `ci`/`docs-workflow` (file exists, no `--update`) also **exits 0** without writing.
- A non-zero exit is reserved for **real failures** only — write errors or bad flags.

## Examples

```bash
# Create or merge the taskfile for the current repo
gol generate taskfile

# Generate the CI orchestrator workflow
gol generate ci

# Refuse: ci.yaml already exists — prints guidance, exits 0
gol generate ci

# Refresh ci.yaml from the latest template
gol generate ci --update

# Scaffold a Hugo docs site
gol generate docs

# Refresh managed docs templates and update Hugo modules
gol generate docs --update
```

## See also

- [Single-Entry CI Contract](../../ci-cd/single-entry-ci/) — what the thin `ci.yaml` owns, the `ci-schema` marker, and how older CI is moved.
- [`gol eject`](../eject/) — take ownership of managed taskfile steps and workflows.
- [Generation internals](../../development/generation-internals/) — the read-only `RenderPlan` / `IsOwned` contract for contributors.
- [Command Map](../command-map/) — visual diagram of all commands.
