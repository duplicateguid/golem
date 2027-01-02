+++
title = 'Convention-Based Workspace Generation'
draft = false
icon = "description"
weight = 40
description = "Golem generates a repository's supporting files from its layout, keeps them current with marked sections, and lets a team take over any file or pipeline step."
[params]
  status = "Accepted"
  deciders = ""
  tags = ["generators", "workspace", "eject", "updates", "taskfile"]
+++

## Context

A Golem repository follows a fixed layout: `projects/`, `images/`, `helm-charts/` and `docs/`. From
that layout alone the supporting files of the repository can be derived: the task runner file,
`.gitignore`, a documentation site and the workflows that build and publish it.
Writing them by hand in every repository means they drift apart, and security fixes in them never
reach most repositories.

Teams still customise these files. A generator that overwrites a file on every run destroys that
work; one that never touches a file once written cannot deliver a fix. Golem needs a model in which
generated and user-written content can live in the same file, ownership is visible in the
repository itself, and any single step can be taken over by the team.

## Decision

### Generation from the layout

The directory names are a default. A repository that chose others names them in
[`.golem.yaml`](../../../configuration/golem-yaml/), and everything below follows. The file moves the
source directories and nothing else: what is built is still read from the layout.

`gol generate` (and `gol generate all`) writes `taskfile.yml`, `.gitignore`, a Hugo documentation site, the `ci.yaml` workflow and the `documentation.yaml` Pages
workflow from what the repository contains.

Rendering and writing are separate steps. `RenderPlan` renders every applicable generator to memory
and writes nothing; `WritePlan` writes the result. Each rendered file carries one write mode:

- **Create**: a scaffold seed the user owns. It is written once and never touched while it holds
  content.
- **Merge**: the rendered content already is the merge of what is on disk and what is missing.
- **OverwriteGuarded**: refreshed from the current templates unless the file is user-owned or,
  without `--update`, already present.

### Ownership lives in the repository

There is one ownership predicate, `IsOwned`, and it is derived from repository state, never from a
registry or ledger:

- a whole file is user-owned when its first line is the `golem:keep` marker;
- a single pipeline step is user-owned when it has been ejected into the override taskfile.

### Managed sections

Inside a file, Golem owns only what sits between section markers:

```text
golem:generated <name> <version> [sha256:<hash>@<cli-version>]
...
golem:generated-end <name>
```

The comment syntax follows the file type: `#` for YAML and Dockerfiles, `{{/* */}}` for Hugo
templates, `<!-- -->` for Markdown. Content inside the markers is Golem's; everything outside is the
user's. A name identifies exactly one block per file. The optional stamp (written on the task
sections of `taskfile.yml`) lets an update replace a body that still matches its hash and was
written by a strictly older CLI.

### Updating a workspace

`gol update workspace` detects drift against the current templates. Drift is reported only for what
golem generated: an absent file, and a file with no golem marker, are the user's choice, so neither
is reported or written. `gol generate` creates files when asked. Merge-mode sections are compared
against a pristine template reference, not against the merge result. Each change is classified by
the embedded `severity_manifest.yaml` (unclassified drift defaults to suggested):

- **mandatory** changes are applied silently and verbatim, and every file and section replaced is
  reported;
- **suggested** changes are offered as an accept/decline diff. Declines are not stored; the change
  is offered again on the next run.

When a file's body matches a template section verbatim but carries no markers, the update inserts
the markers. In CI (`preflight.IsCI`) the command only reports. Drift is also reported by the
preflight, and `--fail-on-drift` (or `preflight.failOnDrift` in configuration) makes it fatal.

### Ejecting

- `gol eject task <step>` moves or seeds a step into a single override taskfile, `golem-tasks.yaml`,
  included from the root as `golem-tasks: {taskfile: golem-tasks.yaml, flatten: true}`. A task the
  user already customised is moved verbatim (comments and task-local variables kept, markers
  stripped). A task present in both files aborts the eject with nothing written. `--force` re-seeds
  after confirmation (`--yes` when there is no terminal).
- `gol eject workflow <name>` writes the workflow and marks it `golem:keep`.

Eject writes are transactional.

### Resolving a step at run time

Each pipeline step resolves by presence alone. A task of the step's name in the root taskfile, or in
a flattened include, overrides the built-in default. The resolution (`internal/ejectresolver`) is a
hermetic read of the taskfiles and fails closed. `--plan` renders the resolution without running
anything.

## Consequences

- Updates never touch user content outside markers, and security fixes inside markers still reach
  every repository.
- A mandatory change can overwrite a hand edit made inside markers. There is no three-way merge:
  git is the safety net, and the report names every file and section replaced.
- A merge-mode block keeps lines a user added inside its markers.
- Overriding a step needs no ledger, but depends on go-task's `flatten` behaviour, which a guard
  test pins.
- See the [`gol eject`](../../../cli-reference/eject/) and [`gol update`](../../../cli-reference/update/)
  references and the [severity manifest](../../development/severity-manifest/) for the details.
