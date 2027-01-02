+++
title = "Generation Internals"
description = "The read-only RenderPlan API and IsOwned ownership predicate — the in-process contract that generate, eject, and update share."
icon = "schema"
date = "2026-08-14T00:00:00+00:00"
lastmod = "2026-12-25T00:00:00+00:00"
draft = false
toc = true
weight = 20
+++

This page documents the internal generation contract for **contributors** — the
in-process API that `gol generate`, `gol eject`, and `gol update`
consume. It lives in `projects/golem/internal/generators/`.

The one rule to remember: **rendering never writes.** Every consumer computes
what a file *would* become in memory, then decides separately whether to write,
diff, or seed it.

## The render/write split

Generation is split into a read-only render half and a thin write half:

```mermaid
%%{init: {'theme': 'base', 'themeVariables': { 'primaryColor': '#24283b', 'primaryTextColor': '#c0caf5', 'primaryBorderColor': '#3d59a1', 'lineColor': '#565f89', 'fontSize': '14px' }}}%%
graph LR
    RP["RenderPlan(ctx)"] -->|"[]RenderedFile (zero writes)"| WP["WritePlan (generate all)"]
    RP --> EJ["eject (F4)"]
    RP --> UP["update workspace drift (F5)"]

    style RP fill:#24283b,stroke:#9ece6a,color:#c0caf5
    style WP fill:#24283b,stroke:#7aa2f7,color:#c0caf5
    style EJ fill:#24283b,stroke:#bb9af7,color:#c0caf5
    style UP fill:#24283b,stroke:#e0af68,color:#c0caf5
```

- **`RenderPlan(ctx *WizardContext) ([]RenderedFile, error)`** renders every
  *applicable* generator (each one whose `Detect` matches the repo) to memory,
  performing **zero filesystem writes**. Each `RenderedFile.Content` is
  byte-exact to what `gol generate` writes to disk, so a consumer can diff it
  directly against the working tree.
  `RenderPlan` is also **silent**: merge-mode generators narrate their
  reconciliation (`Task 'build-projects' already exists, skipping`) through the
  shared `generators` printer, whose sink is `os.Stdout`, so `RenderPlan`
  discards that sink for its own duration and restores whatever writer the
  caller had installed. This matters because the report-only drift check builds
  a plan on *every* CLI invocation — without the guard, a render leaks lines
  onto the stdout of unrelated commands and corrupts machine-read output such as
  `gol repo-version --json` or shell completion. Callers that want to narrate
  do so around `RenderPlan`, from the write half. Silence is a *deliberate
  widening* of this contract — the seam was originally specified as write-free
  only, which left narration permitted; do not re-add `Print*` calls on a render
  path on the grounds that they perform no writes.
- **`WritePlan`** is the deterministic write half consumed by
  `gol generate all`: it reconciles the rendered files onto disk. `generate
  all` is *exactly* `RenderPlan` followed by `WritePlan` — no generator is
  re-rendered or forked for the batch path.

## `RenderedFile`

Each managed artifact is returned as a `RenderedFile`:

| Field | Meaning |
|---|---|
| `Path` | Repo-relative path of the artifact. |
| `Content` | Full expected content, byte-exact to what `generate` writes. |
| `Mode` | `WriteMode` reconciliation strategy (see below). |
| `Kind` | Coarse routing tag (`taskfile`, `workflow`, `gitignore`, `docs`, …). `docs` also tags the `mise.toml` of a new docs site. Eject routes on it; drift ignores it. |
| `Owned` | Whole-file ownership: the on-disk file carries `# golem:keep`. Populated by `RenderPlan` via `IsOwned`. |
| `Units` | The artifact's `golem:generated` managed units (nil for whole-file artifacts). Each carries its own `Owned` flag. |
| `Reference` | The **pristine** body of each managed section, rendered without reading the file on disk. Nil for artifacts whose `Content` is already a template render; **required** for `WriteModeMerge` artifacts that carry sections (see below). |

### `WriteMode`

`WriteMode` is a typed enum — every `switch` over it must handle all three
cases:

| Mode | Behaviour |
|---|---|
| `WriteModeCreate` | Written once; an existing file that **holds content** is left in place (user-owned scaffold seeds). A file that is empty or whitespace-only is **repaired** from the template — see [The scaffold-seed contract](#the-scaffold-seed-contract). |
| `WriteModeMerge` | `Content` is the **full merge result**; written verbatim (taskfile, gitignore). |
| `WriteModeOverwriteGuarded` | Refreshed from the current template, unless the file is owned (`golem:keep`) or — absent `--update` — already exists (workflows). |

## The scaffold-seed contract

Golem recognises **two** kinds of user ownership. Only one of them is a marker.

| Ownership | Signal | Modelled by |
|---|---|---|
| The user took ownership of a generated file | `# golem:keep` on disk | `ExpectedFile.Owned` |
| Golem seeded the file once and must never touch it again | `WriteModeCreate` | `ExpectedFile.Mode` |

`golem:keep` cannot stand in for the second. Marking a scaffold seed `keep`
would freeze it against the one-time seeding it exists for.

The contract has to satisfy two requirements that pull in opposite directions:

- **Preserve.** A seed the user has written into is never reverted to the
  template. Every file of the docs scaffold is a seed, `hugo.toml` and the root
  `mise.toml` included: layouts, styles and archetypes come from the theme, so
  Golem has no docs file to refresh.
- **Repair.** A seed that holds *no* content must still be restorable. Deciding
  on mere **existence** is not enough: a file truncated to zero bytes exists, so
  an existence test reports it "preserved" and leaves it broken forever. An
  empty `docs/go.mod` breaks every Hugo module build.

The discriminator is content, and it needs no new on-disk state:

| On disk | Drift state | Outcome |
|---|---|---|
| absent | `DriftNotGenerated` | not drift; `generate` creates it |
| empty / whitespace-only | `DriftModified` | **repaired** from the template |
| byte-equal to the template | `DriftUpToDate` | nothing to do |
| anything else | `DriftSeeded` | **preserved** — never overwritten |

`DriftSeeded` is not drift: `FileDrift.Drifted()` reports `false`, so neither
`gol update workspace` nor the mandatory apply path will write it.

{{< alert context="warning" >}}
`WriteModeCreate` is the **zero value** of `WriteMode`. An `ExpectedFile` built
by hand without setting `Mode` therefore claims to be an untouchable scaffold
seed, and the file silently stops being reconciled. Build one with
`expectedFileFor`, never a bare struct literal.
{{< /alert >}}

**Known limitation.** An untouched seed whose *template* changed across CLI
versions is indistinguishable by content from an authored one, so it is
preserved and will not receive template updates. Telling the two apart requires
seed-time provenance (a recorded hash of what was written). The bias towards
preserving is deliberate: losing user data is worse than carrying a stale seed.

## The SINGLE-BLOCK invariant

Within one file, a `golem:generated` **section name identifies exactly one
block**. The section *is* the managed region — not one arbitrary slice of it.

`RenderPlan` enforces this: every rendered file is checked by
`validateSingleBlock`, and a rendered file that holds the same section name
twice fails the render with an explicit error rather than producing a shape the
downstream engines cannot reconcile.

The error names the origin of the duplicate. Merge-mode generators such as
`.gitignore` pass the on-disk file through verbatim, so when the file on disk
already contains the section twice the error points at that file and asks the
user to remove one of the blocks. Only when the file on disk does not carry the
duplicate (or cannot be read) is the generator named, because then it emitted
the duplicate itself — a Golem bug.

Lines added to an existing managed block, and a freshly appended block, adopt
the line ending of the body or file they are inserted into, so a CRLF file stays
uniformly CRLF.

The invariant exists because the two consumers resolve a repeated name in
**opposite** directions:

- `drift.go` keyed a repeated name by its **last** occurrence;
- `SectionDocument.ReplaceSection` replaces the **first** match.

A merge-mode generator that reconciled by *appending a delta block reusing the
existing section's name* therefore satisfied `WriteModeMerge`'s file-level
contract while breaking the section-level one: `update workspace` overwrote the
real block with the delta, destroying managed content, and each subsequent run
flipped the block between the two halves without ever converging.

The merge generators now build their managed region with
`upsertManagedBlock`, which renders the **full union as one block**: the on-disk
body is kept verbatim (so lines a user added inside the markers survive), the
missing lines are appended to it, the block is restamped at the current version,
and any duplicate block left by an older Golem is collapsed away. On the read
side, `coalesceSections` makes drift, `ApplyMandatory` and the suggested-review
apply all see the **union** of a poisoned file, so an affected repo is repaired
on its next `update workspace` rather than truncated.

One consequence worth knowing: because the managed block is now rewritten rather
than delta-appended, a block stamped at an older version is **restamped**, so a
version bump surfaces as ordinary drift. This matches the taskfile renderer,
which has always re-wrapped its sections at the current version.

## The taskfile merge keeps your lines

What a `taskfile.yml` merge adds (missing tasks and variables) is written into
the file's own lines, and a removed task takes only its own lines with it.
Alignment, blank lines, comments and line endings elsewhere stay as they were.

The whole document is encoded again, which normalises its layout, when a line
edit cannot express the change safely, or would not let the managed tasks be
marked as they are in the encoded document. For example:

- `tasks` or `vars` is written as a non-empty flow mapping (`{...}`) or with no
  value;
- a task has to be added and tasks are not indented by two spaces;
- the `tasks:` line carries anything else, such as trailing space, a tag
  (`!!map`) or an empty mapping followed by a comment;
- the file holds managed tasks that are not indented by two spaces, even when
  only a variable is added;
- an empty line or a comment inside a managed task would leave part of the task
  outside its markers.

A file laid out as Golem writes it, where the two results differ only in how
blank lines are indented, takes the encoded form too.

## `Reference` — why a merge result cannot be its own reference

A `WriteModeMerge` generator reads the file on disk, because that is what makes
it a merge. `taskfile.yml` strips the on-disk `golem:generated` markers, adds
only the *missing* tasks and re-wraps the on-disk bodies verbatim — but only the
bodies Golem claims (see [Which sections Golem claims](#which-sections-golem-claims));
`upsertManagedBlock` keeps the `.gitignore` block
body verbatim and appends only the missing lines. Both are correct for
**writing** — `write_plan.go`'s contract is that `Content` already *is* the full
merge result.

Reusing that `Content` as the reference for **detecting** made drift detection
vacuous. Because `expected = f(actual)`, a section diff could only ever surface
what the merge would ADD. A section present with a *changed* body compared equal
to itself, the version stamp became the only byte that could differ, and
`update workspace` rewrote that stamp — reporting `Applied 1 suggested
change(s).`, leaving the changed body in place, and silencing the detector
permanently by removing the last visible difference. Neither half was wrong on
its own, which is why it survived review.

`RenderedFile.Reference` is the second, independent quantity: the template body
of each managed section, rendered **without reading the on-disk body**
(`taskfile.yml` renders from its skeleton; gitignore renders its entry list). `RenderPlan` enforces this with `validateMergeReference` — a
merge-mode file whose `Content` carries managed sections but which declares no
`Reference` fails the render, so a new merge generator cannot ship markers that
can never be found to have drifted.

The reference is adapted to the on-disk file's dominant line ending before it is
compared or written. Without that, a CRLF checkout differs from an LF template
render on every line of every managed section, which would be a false positive on
every file.

### What counts as drift, and what can be repaired

Drift for a managed block is **a line the template requires being absent** — not
"the body differs". `upsertManagedBlock` appends what is missing and keeps
everything else verbatim, so lines the user adds inside the markers are a
documented feature; treating them as drift would nag such a repo forever.

Reconciliation is additive, and **an additive reconciliation is safe exactly when
it creates no conflicting definition. What counts as a conflict is a property of
the file format**:

| File | Format | Conflict | Consequence |
|---|---|---|---|
| `.gitignore` | unordered set of entries | none possible | always repairable |
| `taskfile.yml` | YAML | two `cmds:` keys in one mapping; a restored line extending a list or key the user defined; `deps:` restored beside the user's own `cmds:` | `task` refuses to parse the **whole file**, or the task silently runs extra or duplicated steps |

For a task body a duplicate-key check is not enough, because it only catches
the appends that fail to parse. `taskUnionConflict` therefore also compares the
template, on-disk and merged bodies structurally: the merge may only restore
keys and list items the task lost, never alter one the user defined.

So the split is by **damage shape**, not by file. A body that merely *lost* lines
is repaired in both. A body whose lines were *changed* is repaired only on
`.gitignore`; elsewhere it is reported, left untouched, and — critically — **not
restamped**, because the stamp is the only durable evidence the body predates the
current template. `--force-managed-sections` is the documented opt-in that
replaces such a body.

### Content-hash provenance

The version stamp can't separate "the user edited this body" from "an older
template wrote this body". Both just differ from the current template. So a
`taskfile.yml` task marker also carries a content hash of the body Golem wrote:
`# golem:generated build-api 5 sha256:<12 hex>@<cli-version>`
(`contentStamp`; `ContentHash` normalises CRLF to LF first).
`ManagedSection.Unedited` is true while the body still matches its hash, and
`Upgradable` also requires that the CLI version in the stamp is strictly older
than the running one (`stampedBefore`). Without that order, two CLI versions
sharing a repo would each "upgrade" the other's body back to their own template
forever. An unknown or equal version never upgrades.

- **An upgradable body is replaced outright.** `reconcileSection` writes the
  template and restamps. `diffSections` also reports it as `SectionModified`
  when the only difference is a line the template *dropped*. Additive repair
  cannot remove that line, so without the hash it would never be reported.
- **A hash is created only for a body Golem is known to have generated**, and
  only when the on-disk stamp does not already certify it. Every other write
  carries the on-disk stamp over verbatim (`provenanceStamper`, `restampHash`,
  which apply the same rule so the merge render and the reconciled file agree
  byte for byte). A hash that no longer matches keeps recording that the body was
  edited. Re-hashing an edited body would launder the user's edit into something
  Golem claims to have written, and the next template change would then
  overwrite it.
- **A body a newer Golem wrote, unedited since, is left alone.** Drift reports
  it up to date, and `reconcileSection` keeps it and its stamp byte for byte.
  Repairing it toward the older template would make the newer CLI treat the
  result as a user edit.
- **A marker without a hash** is compared with the current template body
  (`pristineTaskBodies`). A body identical to it is stamped as this CLI's. Any
  other body keeps no hash and is reconciled additively. The `.gitignore`
  block is never stamped: its additive repair already covers every change its
  template makes.

The merge render is the authority on these stamps. Drift and reconciliation
read an unstamped section on disk through `withRenderedStamp`, which adopts the
stamp the render gives the same section when it certifies that body.

### Which files can drift

Only a file Golem generated can drift. `classifyFile` reports an absent file as
`DriftNotGenerated`, and an existing one that differs but carries no
`golem:generated` marker line as `DriftOwned`, the verdict of a `golem:keep`
file. Neither is drift. The whole-file templates without sections (the
workflows) are all stamped `golem:keep`. Marker lines from before the rename
count too, so that such a repository is still told to run `update workspace`.
A blank create-mode seed is the exception above: it is restored.

### Which sections Golem claims

Before markers existed, a merge only ever *added* what was missing; once a task or
entry was on disk it was the user's. The marker model keeps that promise,
so a merge-mode renderer claims — wraps in markers — only content Golem wrote:

- **`taskfile.yml`** (`claimedTaskSet`): a managed task is claimed when the merge
  added it, when the file already carries its markers, or when its body is
  byte-identical to the current template. A task the user customised without
  markers is left unwrapped and stays theirs.
- **`.gitignore`**: `upsertManagedBlock` creates a block only for the entries
  missing from the whole file, so ones written outside a block
  stay the user's.

Drift detection follows the renderer (`claimedReference`): a reference section
absent **both** from disk and from the merge result is dropped before diffing,
because no write could insert it — reporting it would be drift `update
workspace` can never clear. Every kept section is also narrowed to the lines the
user does not already provide *outside* the managed sections (`coveredOutside`,
judged by entry for `.gitignore`), so when some entries sit
outside a block and one is missing, the reference asks for exactly what the
merge inserts and the user's entries are never copied into the block. The one-time marker migration matches against the
same merge result, so it wraps only claimed sections and reports the rest as
kept.

A merge-mode artifact is **always** returned by its generator, even when the
merge is a no-op. Returning nothing on a no-op made the artifact's presence in
the plan a function of the file on disk — the same coupling — so drift could not
see a clean file at all and its `Reference` was never published.

## `IsOwned` — the ownership predicate

```go
// OwnershipTarget identifies what ownership is being resolved for: a whole
// managed artifact (Unit empty) or a single managed unit within it.
type OwnershipTarget struct {
    Root string // absolute repo root
    Path string // repo-relative artifact path
    Kind string // artifact routing kind; selects the unit-level evidence
    Unit string // unit name; empty asks about the whole artifact
}

// IsOwned reports whether the target is user-owned and therefore must not be
// written or re-seeded by golem. A non-existent artifact is not owned.
func IsOwned(t OwnershipTarget) bool

// OwnedUnits is the set-shaped form of IsOwned's unit branch, for renderers
// that filter a whole ownership set in one pass.
func OwnedUnits(root, path, kind string) map[string]bool
```

`IsOwned` is the **single ownership predicate** (superseding bare
`HasKeepMarker`), and it answers at both granularities:

- **Whole file** (`Unit` empty) — the artifact carries the file-level
  `# golem:keep` marker. This is what `gol eject workflow` writes, and it is
  why an ejected workflow is durable.
- **Single unit** (`Unit` set) — the user owns one managed unit *within* an
  artifact Golem otherwise still manages. This is what `gol eject task`
  produces: the task moves into `golem-tasks.yaml`, which is wired back into the
  root taskfile with `flatten: true`, while the root legitimately keeps its other
  managed tasks. No file-level marker can express that without wrongly freezing
  the whole file. A kept file owns every unit inside it, so the file-level answer
  always dominates.

Unit ownership is **derived from repo state**, never from a hand-maintained
registry. The evidence is registered per artifact kind (`externalUnitOwners` in
`ownership.go`): for `taskfile`, a unit is owned when the repo resolves it
through the root taskfile's `includes:` graph, namespaced exactly as go-task
would (bare under `flatten: true`). That walk is the run-time resolver
(`internal/ejectresolver`), reused rather than re-implemented, so generate, eject
and update all see the same task set a real `task <name>` invocation would. A
kind with no registered evidence supports whole-file ownership only.

`RenderPlan` calls `IsOwned` per file to populate `RenderedFile.Owned` and per
unit to populate `RenderedUnit.Owned`, so `generate`, `eject` and `update` all
agree on what the user owns at both granularities. See the user-facing
[`golem:keep` file ownership](../../../cli-reference/generate/#file-ownership-golemkeep)
section for the end-user contract.

### `Content` vs. `Units` for a partially-ejected artifact

The two fields answer different questions, and for the taskfile they diverge
once a step is ejected:

- `Content` is **what should be on disk**. An owned unit is excluded from it, so
  `generate` and `update workspace` can never re-seed an ejected task back into
  the root taskfile.
- `Units` is **the ownership set** `eject` reasons over. It lists every managed
  unit, including the owned ones flagged `Owned`, so re-ejecting an
  already-ejected step resolves and reports a clean no-op instead of failing.

## `ci-schema` marker stamp

The generated CI workflow stamps a dedicated **CI-template schema version** into
its `golem:keep` marker so `update workspace` can recognise when an on-disk
`ci.yaml` is an older shape and offer a migration:

```
# golem:keep ci-schema=4 — golem will not overwrite this file
```

The schema is decoupled from the CLI version and the reusable workflow ref — it
only tracks the *shape* of the generated file (`1` = fat ejected orchestrator,
`2` = the first thin file, which called the old shared workflows with
`runner-image-tag`, `3` = the thin file that calls Golem's `golem-ci.yaml` with
`golem-version` and ignores documentation paths, `4` = the same without the paths
filter). The mapping and helpers live in `ci_schema.go`:

```go
const (
    CISchemaLegacy          = 0 // keep-marked file with no (or malformed) ci-schema stamp
    CISchemaFat             = 1 // fat six-job orchestrator
    CISchemaThinRunnerImage = 2 // first thin file: old shared workflows, runner-image-tag
    CISchemaThinPathsIgnore = 3 // thin file calling golem-ci.yaml, with paths-ignore
    CISchemaThin            = 4 // thin file calling golem-ci.yaml, no paths filter
    CurrentCISchema         = CISchemaThin
)

// ExtractCISchema reads the ci-schema stamp from a file's keep marker,
// returning CISchemaLegacy when the stamp is absent or malformed.
func ExtractCISchema(path string) int
```

`ExtractCISchema` is **backward-compatible** with the existing
`HasPrefix("# golem:keep")` detection: `HasKeepMarker` still returns `true` for
both stamped and unstamped keep files. `IsLegacyCIWorkflow` offers the fat→thin
replacement only for a `CISchemaFat` stamp: an unstamped file is the user's, and
so is one carrying the `ci-ejected` token (`IsEjectedCIWorkflow`). A
`CISchemaThinRunnerImage` file is never replaced; the name migration moves its
calls in place (`name_migration_ci.go`). The paths filter of a schema 2 or 3
file is offered for removal by `ci_triggers.go`.

## Downstream consumers

- **`gol eject` (F4)** — layers a shared ownership/seed core over the render
  plan. A file's ejectable pieces come from `RenderedFile.Units` (the
  `golem:generated` sections); a marker-less file is treated as a single
  whole-file unit, so callers never special-case the nil-`Units` state. Eject
  seeds the rendered default and, for workflows, stamps `# golem:keep`.
- **`gol update workspace` drift (F5)** — projects `RenderPlan` output into a
  drift-focused `ExpectedFile` shape (carrying `Content`, `Owned` and
  `Reference`) and diffs each entry against disk, skipping files whose `Owned` is
  true. Managed sections are diffed against `Reference`, never against `Content`;
  the whole-file verdict is `DriftModified` when the bytes differ **or** any
  section drifted. An owned *unit* needs no special handling here: it is absent
  from the expected `Content`, from the `Reference` and from disk, so it is
  simply not drift.

Because all three commands read the same `RenderPlan` output, adding a generator
or changing a template automatically flows to `generate`, `eject`, and `update`
with no per-command wiring.
