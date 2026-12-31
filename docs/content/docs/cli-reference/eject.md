+++
title = "gol eject"
description = "Take ownership of Golem-managed files (taskfile steps, GitHub Actions workflows) by ejecting them into user-owned, overridable copies."
icon = "eject"
date = "2026-08-14T00:00:00+00:00"
lastmod = "2026-12-25T00:00:00+00:00"
draft = false
toc = true
weight = 233
+++

## Synopsis

```bash
gol eject task [step] [--force] [--yes]
gol eject workflow [name] [--force] [--yes]
gol eject ci [--yes]
```

## Description

For the steps from start to finish, see [Change a build step](../../guides/change-a-build-step/).

`eject` takes ownership of a Golem-managed artifact so the repository can
customize it, while keeping the `gol <command>` entrypoint. It is a **native
core command** — like [`generate`](../generate/) and [`update`](../update/) it
runs in-process and imports the shared render library directly, so shell
completion of the valid step / workflow names works out of the box with no
plugin, installer, or discovery round-trip.

Chart value overrides are not managed artifacts, so there is nothing to eject.
They live under `chart-overrides/<cluster>/<profile>/`: you create those
directories and files, and Golem leaves existing override directories untouched.

Each subcommand ejects one class of managed artifact:

| Subcommand | Ejects | Ownership set source |
|---|---|---|
| `task` | a Golem-managed taskfile step | the taskfile ownership set |
| `workflow` | a Golem-managed GitHub Actions workflow (`ci.yaml`, `documentation.yaml`, …) | the workflow registry |
| `ci` | expands the thin `ci.yaml` into the full inline orchestration | the CI orchestrator's fat render |

Run a subcommand **with no argument** to list the targets Golem manages for the
current repository — the same set that tab-completion offers:

```bash
$ gol eject workflow
Ejectable workflows:
  ci.yaml
  documentation.yaml
```

Run it **with a target name** to eject that artifact. The name is validated
against the ownership set; an unknown name fails with the list of valid targets.

Both subcommands derive their valid names and resolve a target's seed from the
same shared ownership/seed core API that backs [`generate`](../generate/) and
update-drift detection, so `eject`, `generate`, and drift always agree on *what
Golem manages*.

## `eject task` — override file + flatten include

`gol eject task <step>` writes the ejected step into a single managed
override taskfile, **`golem-tasks.yaml`**, and wires it into the root
`taskfile.yml`:

```yaml
includes:
  golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}
```

`flatten: true` keeps the task name unnamespaced, so go-task merges it into the
root namespace and it overrides the built-in step by its bare name — the
`gol <command>` entrypoint keeps working. The managed include key is
namespaced (`golem-tasks`) so it never clashes with a pre-existing include, and
existing includes are never modified or reformatted.

For each step it ejects, eject either **migrates** or **seeds**:

| State of the step | Action |
|---|---|
| already customized in the root `taskfile.yml` | **migrated** verbatim into `golem-tasks.yaml` (head/inline/nested comments and task-local `vars:` preserved; `golem:generated` markers stripped; removed from the root) |
| not present yet | **seeded** with the rendered default under a `Managed by golem` banner |
| already in `golem-tasks.yaml` | **skipped** (idempotent) |
| present in **both** the root and `golem-tasks.yaml` (a collision) | **aborted** — nothing is written; re-run with `--force` |

Global `vars:` and pre-existing includes stay in the root `taskfile.yml`, so
migrated tasks still resolve them through `flatten`. The operation is additive
and idempotent: re-running it makes no further changes.

### Conflicts, `--force`, and `--yes`

When the target already exists in both the root `taskfile.yml` and the managed
override, eject cannot decide which copy wins, so by default it **aborts and
writes nothing**, telling you to re-run with `--force`.

`--force` re-seeds the in-scope task(s) to the fresh rendered default, discarding
any customized or migrated content. Because that is destructive, eject first
**prompts for confirmation**, listing exactly which tasks would lose content:

```bash
$ gol eject task build-projects --force
The following task(s) will be overwritten and their current content lost:
  - build-projects
Proceed? [y/N]:
```

Re-seeding a task that is already byte-identical to the fresh default is *not*
destructive and never prompts. Pass **`--yes`** to skip the confirmation prompt
for non-interactive/CI use. With no terminal attached and no `--yes`, a
destructive `--force` **fails closed** (it refuses rather than silently
overwriting).

> **Note:** the taskfile template emits per-section `golem:generated` markers,
> so the ownership set surfaces one entry **per managed task step**
> (`default`, `build-<project>`, `build-projects`, `install-charts`,
> `test-charts`, `stage-artifacts`, `stage-artifacts-<container>`,
> `clean-project`, `clean-projects`). `gol eject task` with no argument lists
> them, and `gol eject task <step>` ejects exactly that one task.

### Ownership markers never travel into `golem-tasks.yaml`

A `golem:generated` marker means *"Golem manages this; your edits will be
overwritten."* `golem-tasks.yaml` is user-owned, so eject **strips** the
`golem:generated` / `golem:generated-end` marker lines from a task on its way
into the override file. A marker there would tell you the opposite of what eject
just did for you.

Only the marker *lines* are removed. The migrated task body is otherwise
byte-identical to the node that left the root taskfile — values, indentation,
task-local `vars:`, and every non-marker comment (including the descriptive
`Managed by golem — …` banner) are preserved.

The managed sections that stay behind in the root `taskfile.yml` are untouched
and keep their markers, so they remain drift-detectable by
`gol update workspace`.

## `eject workflow` — in-place `golem:keep` marker

`gol eject workflow <name>` takes ownership of a generated GitHub Actions
workflow **in place**. A workflow is a whole-file artifact, so — unlike an
ejected task step — it is not migrated into a managed override file. Instead
eject:

1. writes the rendered workflow content to `.github/workflows/<name>` **when the
   file does not already exist** (an existing file is preserved, never
   overwritten); and
2. stamps the file with the file-level **`# golem:keep`** marker.

Once the marker is present the file is *user-owned*: [`generate`](../generate/)
and [`update`](../update/) already honour `golem:keep`, so they stop managing
the file — no configuration change is needed there.

```bash
$ gol eject workflow ci.yaml
Ejected workflow "ci.yaml" → .github/workflows/ci.yaml (written + golem:keep marker added).
generate/update will no longer manage it; you now own .github/workflows/ci.yaml.
```

The operation is additive and **idempotent**: re-ejecting an already-owned
workflow makes no changes and reports that it is already ejected.

```bash
$ gol eject workflow ci.yaml
Workflow "ci.yaml" is already ejected (owned via golem:keep at .github/workflows/ci.yaml).
```

To hand the workflow back to Golem, delete the `# golem:keep` line and re-run
`gol generate`.

## `eject ci` — expand the thin wrapper into the full inline orchestration

By default [`gol generate ci`](../generate/) emits a **thin** `ci.yaml`: it
owns only the repo's `on:` triggers and a single job that calls the
Golem's reusable `golem-ci.yaml` workflow
(`duplicateguid/golem/.github/workflows/golem-ci.yaml@v1`) with the
`GOLEM_TOKEN` secret and a union `permissions:` block. CI improvements then arrive through the floating
`v1` tag, with no regeneration.

`gol eject ci` is the escape hatch. It replaces that wrapper with the **full
inline orchestration** — `set_version` (checkout, `setup-golem`,
`golem-version` on the runner and the docs-only classification), then
`build_projects`, `build_docker`, `build_helm`, `publish_helm` and
`publish_release` for the stages your repository has, each calling its
`golem-<stage>.yaml@v1` workflow with its own `permissions:`, and `ci_result` —
which your repository then owns outright. The fat file
starts with its own ejected keep marker:

```yaml
# golem:keep ci-schema=1 ci-ejected — you own this file; golem will not overwrite or migrate it
```

so `generate` and `update` stop managing it, it is excluded from drift, and the
`update workspace` [fat → thin CI migration](../update/#fat--thin-ci-migration)
never offers to rewrite it back to the thin wrapper.

### The required check of an ejected file

Require **`CI result`**, after the file is on your default branch (see
[Set it up, in this order](../../ci-cd/single-entry-ci/#set-it-up-in-this-order)).
A job you add must be listed in the `needs` and `RESULTS` of `ci_result`. The
file has no docs job, so a docs-only pull request passes `CI result` without the
docs being checked.

A file ejected by an earlier release is never changed. `gol update workspace`
lists what it lacks. To edit it by hand:

1. Delete any `paths` or `paths-ignore` under `on.push` and `on.pull_request`.
2. Add the docs-only classification, the job plan and the `ci_result` job. The
   simplest way is to commit, run `gol eject ci` again, which replaces the whole
   file after a confirmation, and copy your own changes back from `git`.


## Relationship to `generate` and `update`

`eject`, [`generate`](../generate/), and [`update`](../update/) share one render
library, so they always agree on *what Golem manages*. Ejecting a file makes it
**user-owned**, and both `generate` and the `update workspace` drift check honour
that ownership and leave it alone:

- an ejected **task step** lives in `golem-tasks.yaml` (under the
  `Managed by golem` banner) and is served through the `flatten` include. That
  include *is* the ownership record: because Golem resolves ownership through
  the root taskfile's `includes:` graph, the step reads as user-owned and is
  never re-seeded into the root `taskfile.yml`; and
- an ejected **workflow** carries the `# golem:keep` marker, which `generate`
  and `update` never overwrite.

Ejection is therefore **durable**: running `gol update workspace` after an
eject leaves the step ejected, and re-ejecting it is a clean no-op rather than a
`--force`-requiring collision.

To hand a file back to Golem, remove the ejected task from `golem-tasks.yaml`
(or delete the `# golem:keep` line from the workflow) and re-run `gol generate`.

## Exit codes

- Listing targets (no argument) always **exits 0**.
- A repository with nothing to eject for that kind prints a notice and **exits 0**.
- An **unknown target name** is a real usage error and **exits non-zero**.
- An already-ejected (owned) workflow is an idempotent no-op and **exits 0**.
- A **collision without `--force`**, or a **declined/unavailable confirmation**
  under `--force`, writes nothing and **exits non-zero**.

## See also

- [`gol generate`](../generate/) — render individual managed files directly.
- [`gol update`](../update/) — upgrade the Golem CLI.
- [Command Map](../command-map/) — list of all commands.
