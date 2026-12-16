+++
title = "Severity manifest"
description = "How to classify a managed-section template change as mandatory or suggested by adding an entry to the embedded severity manifest."
icon = "rule"
date = "2026-08-14T00:00:00+00:00"
lastmod = "2026-08-14T00:00:00+00:00"
draft = false
toc = true
weight = 520
+++

Golem owns the `golem:generated` sections it writes into a workspace's
generated files (workflows, taskfiles, sonar config, and so on). When you change
a template, `gol update` must decide **how** to push that change to every
downstream repository. That decision is driven by the **embedded severity
manifest**.

Each change is classified as one of two severities:

| Severity | Behavior in `gol update` |
|----------|-----------------------------|
| `mandatory` | Applied **silently and verbatim** — the user is not prompted. |
| `suggested` | Offered in the **accept/decline diff TUI** — the user reviews it. |

The manifest is a single YAML file compiled into the binary; there is nothing to
ship per repository.

- **Data:** `projects/golem/internal/generators/severity_manifest.yaml`
- **Loader / lookup API:** `projects/golem/internal/generators/severity_manifest.go`
- **Design rationale:** [Convention-Based Workspace Generation ADR]({{< ref "/docs/adrs/convention-based-workspace-generation" >}})

## Adding a change entry

When you edit a template, follow these four steps:

1. **Edit the template** under
   `projects/golem/internal/generators/templates/`.
2. **Bump the section marker version** in the `golem:generated <name> <version>`
   begin marker for the section you changed. This is the version files get
   stamped with, and the version the manifest's `since` is compared against.
3. **Add a change entry** to `severity_manifest.yaml` (schema below).
4. **Bump `version.yaml`** for the release. The propagation flow does the rest.

Cosmetic changes (e.g. reordering steps) should **not** ship a manifest entry.

## Manifest schema

```yaml
schema: 1                      # manifest schema version (must be 1)
default_severity: suggested    # policy for drift with no matching entry
changes:
  - id: pin-checkout-sha       # unique, stable identifier for the change
    severity: mandatory        # "mandatory" or "suggested"
    since: 1.1.0               # release the change first shipped in (major.minor.patch)
    reason: "Security: pin actions/checkout to a commit SHA"
    sections:                  # managed-section Names the change affects
      - set-version
    kinds:                     # (optional) RenderedFile kinds the change affects
      - workflow
```

Each entry **must** target at least one `section` or one `kind`:

- `sections` are matched against the managed-section `Name` from the
  `golem:generated` begin marker (see `section_markers.go`).
- `kinds` are matched against `RenderedFile.Kind` (`taskfile`, `workflow`,
  `sonar`, `gitignore`, `docs`; see `render_plan.go`).

## Resolution rules

`Manifest.Classify(section, fromVersion)` (and its `ClassifyKind` sibling)
resolve a single severity for a drifting section, where `fromVersion` is the
version stamped in the on-disk file's begin marker:

1. Only changes whose `since` is **newer than** `fromVersion` are considered — a
   file already at or past a change's `since` has nothing pending for it. An
   empty or unparseable `fromVersion` is treated conservatively as "everything
   is pending".
2. If any pending change is `mandatory`, the result is **mandatory** (mandatory
   wins, so the update is forced).
3. Otherwise, if any pending change is `suggested`, the result is **suggested**.
4. If no pending change targets the section, the result is `default_severity`.

## Default policy: why `suggested`

`default_severity` is `suggested`. Unclassified drift — a managed section that
differs from the template but has no matching change entry — is surfaced in the
accept/decline TUI for review rather than silently overwritten. This is the safe
default: Golem never clobbers a section it cannot positively assert is safe to
apply. To make a change apply silently, you must **opt in** by adding a
`mandatory` entry.

## Reviewing suggested changes

`suggested` drift is surfaced through the stateless accept/decline review
engine (`suggested_review.go`, `suggested_tui.go`), consumed by
`gol update workspace`. The flow is:

1. **Collect** — `CollectSuggested(report, classify)` turns a `DriftReport`
   (from `DetectDrift`) into the `[]SuggestedChange` to review, keeping only the
   drifted files a caller-supplied `SuggestedClassifier` marks as suggested.
   Mandatory changes are applied upstream and filtered out here.
2. **Review + apply** — `ReviewAndApplySuggested(root, changes, opts)` presents
   the changes and writes the accepted ones:
   - `AssumeYes` (the scriptable `--yes` fallback) accepts and applies every
     change without prompting.
   - A **non-TTY** session (`IsTTY: false`) skips the TUI and prints a nag
     (`NagSuggested`) listing the pending changes, writing nothing.
   - An interactive TTY opens a fullscreen, side-by-side diff where each change
     is accepted or declined as a whole (not per-hunk).

Accepting a change writes it verbatim: for a file carrying managed sections the
drifted sections are replaced in place (preserving user-owned text around them,
see `section_markers.go`); otherwise the whole expected content is written.

**Stateless re-nag.** Declining — or quitting the review — records **nothing**.
No "dismissed" state is persisted, so the same suggested change is re-detected
and re-offered on the next `gol update workspace` run until it is adopted.
