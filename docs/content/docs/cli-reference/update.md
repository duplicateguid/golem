+++
title = "gol update"
description = "Check for and install CLI updates on demand."
icon = "system_update"
date = "2026-03-05T00:00:00+00:00"
lastmod = "2026-12-25T00:00:00+00:00"
draft = false
toc = true
weight = 260
+++

## Synopsis

```bash
gol update [flags]
gol update workspace [flags]
```

## Description

`gol update` (with **no** subcommand) checks GitHub for a newer Golem **CLI** release and, if one is available, downloads and installs it. After a successful update the CLI re-launches automatically with the updated binary.

When an update is applied, the release notes from GitHub are printed so you can see what changed.

This command works **regardless of the `auto-update` config setting** — it is designed for on-demand updates when auto-update is turned off.

**Major versions are never crossed unless you ask.** While you are on 1.x, both
the background check and a bare `gol update` stay on the 1.x line, even once
2.x is the latest release on GitHub. Use `--allow-major` or `--version <tag>` to
move up deliberately. See [Auto-Update Behavior](../../configuration/config-yaml/#auto-update-behavior).

Requires the [GitHub CLI (`gh`)](https://cli.github.com/) **2.66.0 or later** to be installed and authenticated: it downloads and verifies the releases (see [Integrity Verification](#integrity-verification)).

**Exit status.** `gol update` exits non-zero when the update did not happen — a failed GitHub query, a download that could not be installed, a release that does not exist, or a refused cross-major upgrade. It exits `0` only when the CLI was updated or was already current, so a provisioning script can rely on the status rather than parsing output.

> **`gol update` vs `gol update workspace`**
> These are two different things and do not overlap:
> - `gol update` updates the **CLI binary** itself.
> - [`gol update workspace`](#gol-update-workspace) reconciles the **Golem-managed files in your repository** with what the current CLI version would generate. It never touches the binary.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--latest-prerelease` | bool | `false` | Update to the latest prerelease available on GitHub (must be newer than the latest stable release). Fails if that prerelease is on a different major version, unless `--allow-major` is also given |
| `--version` | string | | Update to a specific version (e.g. `1.2.0`). Fails if no such release exists on GitHub |
| `--allow-major` | bool | `false` | Allow the update to cross a major version boundary (e.g. 1.x to 2.x). Without it, `gol update` stays on the major line you are already running |

`--latest-prerelease` and `--version` are **mutually exclusive** — you cannot use both at the same time. `--allow-major` is likewise rejected together with `--version`, which already names one exact release.

### Crossing a Major Version

```bash
gol update                 # stays on 1.x
gol update --allow-major   # moves to the newest major line
```

Without `--allow-major`, a 1.x install that sees a 2.x release reports:

```
Golem 2.0.0 is available. It is a new major version, so it is never installed automatically.
You are on 1.4.2. When you are ready, run: gol update --allow-major
```

It then installs the newest **1.x** release instead, if one exists, so fixes on your current line keep arriving.

`--latest-prerelease` stops at the same boundary, but there is no older prerelease line to fall back to, so it reports the refusal instead:

```
update failed: latest prerelease 2.0.0-alpha.1 is on a different major version than 1.4.2; re-run with --allow-major or --version 2.0.0-alpha.1 to cross the boundary deliberately
```

## Integrity Verification

Every binary `gol update` downloads — on the background auto-update path and on every flag of the explicit command — is verified **before** it is made executable and **before** it replaces the installed binary.

Each release binary carries a [GitHub artifact attestation](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations): a signed build-provenance statement over the binary's sha256 digest, produced by the release workflow itself. `gol update` checks it with:

```bash
gh attestation verify <downloaded-binary> \
  --repo duplicateguid/golem \
  --cert-identity https://github.com/duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/main \
  --predicate-type https://slsa.dev/provenance/v1 \
  --format json
```

and then re-checks the verified result itself, with exact comparisons: the signer, the source repository, the source ref `refs/heads/main`, the build commit (which must be the commit the requested release tag points at) and a subject carrying both the asset's file name (`gol` or `gol.exe`) and the binary's sha256 digest must all match. Finally, because a tag can be moved by anyone who can replace a release asset, the now-verified binary is run once as `gol version` (the executable staged copy next to the installed binary, before it is moved into place, with the preflight skipped) and must report exactly the requested release. If it does not, the staged copy is removed and nothing is installed. That version is compiled into the attested bytes, so it cannot be changed without invalidating the attestation.

So a binary is accepted only when its exact bytes were attested by the Golem release workflow running on `main` **for the release being installed and for this platform**, independently of how a given `gh` version matches its own policy flags. An older release's genuine binary replayed into a newer release, or the other platform's binary uploaded under this platform's name, is refused. A corrupt, truncated or substituted download has a different digest and therefore no attestation. Unlike a checksum file uploaded next to the binary, the attestation cannot be replaced by someone who can only upload release assets: it is signed with the release workflow's own identity.

**Verification failure is fatal.** The update stops, nothing is installed, and the existing binary is left untouched and still runnable. The message states what was expected, the digest that was received, and `gh`'s reason:

```
update failed: download failed: integrity verification failed: the downloaded golem 1.1.0 was rejected and not installed
  expected: a GitHub build-provenance attestation signed by https://github.com/duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/main
  received: sha256:9a3a45d0…, rejected because: Error: HTTP 404: Not Found (…) (exit status 1)
Releases published before verification was introduced carry no attestation, and gh 2.66.0 or later is required; see `gol update --help`. The existing binary at /home/you/.local/bin/gol was left untouched and is still runnable
```

**What to do when it fails:**

1. **`gh X cannot verify release attestations`** or **`unknown command "attestation"`** — your `gh` is too old. Earlier releases either lack `gh attestation` or crash on the attestations GitHub serves today. Upgrade `gh` to 2.66.0 or later and re-run `gol update`. Check which `gh` comes first on your `PATH`: distribution packages (e.g. Ubuntu's 2.45) are often too old.
2. **`HTTP 404` for a current release** — re-run once; a download interrupted mid-transfer produces a digest with no attestation. If it persists, **do not work around it**: the bytes you received are not the bytes the release workflow published. Report it to the Golem maintainers.
There is no flag to skip verification.

### Releases without an attestation

Releases up to 1.5.0 were published while `duplicateguid/golem` was private,
where GitHub offers no attestations, so they carry none and never will. `gol
update` refuses to install one, also with `--version`. Update to 1.5.1 or later
instead.

The exception for a private repository is still in the code: only when GitHub
reports **both** that no attestation exists for the downloaded bytes and that the
repository is private is the binary installed, with a warning. It does not apply
while the repository is public.

## Examples

### Update to Latest Stable

```bash
gol update
```

If a newer version is available:

```
Updating golem from 1.1.0 to 1.2.0...
Update complete. Re-launching with updated binary...

Release notes for 1.2.0:
## What's Changed
- Added new feature X
- Fixed bug Y
```

If already on the latest release:

```
Already up to date.
```

### Update to Latest Prerelease

```bash
gol update --latest-prerelease
```

```
Updating golem from 1.1.0 to prerelease 1.2.0-rc.1...
Update complete. Re-launching with updated binary...

Release notes for 1.2.0-rc.1:
## What's Changed
- Release candidate for 1.2.0
```

### Update to a Specific Version

```bash
gol update --version 1.0.0
```

```
Updating golem from 1.1.0 to 1.0.0...
Update complete. Re-launching with updated binary...

Release notes for 1.0.0:
## What's Changed
- Initial 1.x release
```

If the version does not exist:

```
update failed: no release found for tag 99.99.99 on GitHub: Not Found
```

## `gol update workspace`

Reconciles this repository's **Golem-managed files** with what the current CLI version would generate. This is the drift-remediation counterpart to the binary self-update above — it never touches the CLI binary.

```bash
gol update workspace [flags]
```

> **Local-first.** Reconciliation happens **on your machine**: Golem applies
> mandatory changes and prompts for suggested ones locally, then you review and
> commit the result with `git`. Only this local flow exists — automated
> cross-repo propagation and AI-agent PR authoring are deferred to a later phase.
> See the [Convention-Based Workspace Generation ADR]({{< ref "/docs/contributing/adrs/convention-based-workspace-generation" >}}).

Before the three stages below, a repository generated under the name this tool
had before it was Golem is migrated (see
[Workspace name migration](#workspace-name-migration)). The flow then has three
stages:

1. **Detect drift** between your workspace and the current reference output,
   in [the files Golem generated](#what-counts-as-drift).
2. **Silently apply MANDATORY changes** (security / correctness fixes classified `mandatory` in the [severity manifest](../../contributing/development/severity-manifest/)). Because these can overwrite content you may have hand-edited inside the managed markers, each replaced file is reported as a warning — review the changes with `git`.
3. **Present the remaining SUGGESTED changes** for accept/decline. Declined changes are never recorded, so they re-appear the next time you run the command until you adopt them.

#### Workspace name migration

`gol update workspace` carries over a repository generated under the tool's
previous name. It runs first, **without a prompt**, on any run outside CI; in CI
it only reports which files would change. Running it again changes nothing
further, and each changed file is listed so you can review it with `git`.

**What it rewrites**, only in the files the previous tool generated or marked
(`golem:keep`-marked ones included):

- section and keep markers, and the generated workflow name;
- the `depends-on` and `required-secrets` Dockerfile labels;
- override taskfile file names, together with the `includes` entries that point
  at them (the include key is renamed only for `flatten: true` includes);
- references to the reusable workflows, the version action and the runner image
  that sit on the current floating release series, plus the thin `ci.yaml`
  runner image tag that moves with them. Golem's release numbers restarted, so
  the previous tool's current runner series, `5-latest`, moves to `1-latest`;
- the commands and comments the previous tool generated, which now run `gol`.

A migrated section's stamp no longer carries the previous tool's version, so a
later `update workspace` treats it like any other section and never as written
by a newer CLI.

An unedited `ci.yaml` or `documentation.yaml` render of an older series is
upgraded as a whole. That includes the oldest thin `ci.yaml` renders, which had
no inputs block and gain the current `with:` block.

Generated CI that still calls the old shared repositories is moved to Golem's
own reusable workflows in the same step. What is moved, what blocks a move, and
the change to where images and charts are published by default are described
under [Moving older CI](../../ci-cd/single-entry-ci/#moving-older-ci).

**What it leaves and lists** for you to change by hand:

- references pinned to a commit, digest, full version or branch;
- references on an older release series, because a newer one may need inputs the
  file does not pass;
- commands and references you wrote yourself, and environment variables that
  carry the previous prefix;
- include keys without `flatten: true`, because they are the namespace your task
  calls use;
- override taskfiles it cannot rename safely (the target name already exists, or
  the file is included from somewhere the migration cannot rewrite). Each is
  reported with the reason.

Files that carry no sign of having been generated by the tool are not rewritten.
In a moved workflow, `secrets: inherit` becomes the one secret the called
workflow declares, `GOLEM_TOKEN`, or goes where it declares none. A moved
workflow that passes no `GOLEM_TOKEN` to one that declares it is named: until you
add it, its jobs do not get the token, which they need only if the Golem
repositories are private. What was moved is
reported once it is written. If a write fails part-way, the files already changed
are listed, with what those still lack; run the command again to finish.

#### Section markers for unmarked content

A run over a repository with generated content but no `golem:generated` section
markers adds them first, before drift detection. It marks only content that is
**still identical to the current template**, never touches `golem:keep` files,
never duplicates markers, and writes nothing in CI. When markers are inserted,
the run reports:

```
Migrated 3 golem:generated section marker(s) into pre-marker file(s) (one-time; review with git).
```

A managed task you have customised, or that differs from the current template for
another reason, is **left unmarked and stays yours**: it is not drift, and Golem
will not update it. The run names every such task. The note is informational: the
preflight never shows it, and it appears only on `gol update workspace`. If
*every* task in the file is customised, nothing gets marked and the note repeats
on each run:

```
Left 2 existing section(s) unmarked because they differ from the current template; they stay yours and golem will not update them:
  • taskfile.yml: build-api, install-charts
To adopt the current template for one, delete it and re-run `gol update workspace`.
```

The same holds for `.gitignore` entries you wrote outside a managed block: when
every required entry is already present, nothing is reported. In a file that has a
Golem marker, a genuinely missing one is drift, and accepting it adds a managed
block holding it. A `.gitignore` with no marker is yours and
[is not drift](#what-counts-as-drift).

#### Fat → thin CI migration

`gol generate ci` writes the **thin single-entry** `ci.yaml`, a wrapper that calls
Golem's reusable `golem-ci.yaml` workflow (see
[Single-Entry CI Contract](../../ci-cd/single-entry-ci/)). A **fat** `ci.yaml` (the full inline
orchestration, stamped `ci-schema=1`) is `golem:keep`-marked, so ordinary drift
detection leaves it alone. `update workspace` recognises it by that stamp and
offers a **migration**. It is never offered for a thin file (`ci-schema=2` or
a later schema; a schema 2 file is moved in place, see
[Moving older CI](../../ci-cd/single-entry-ci/#moving-older-ci)), for an
unstamped file (that one is yours), or for a file written by
[`gol eject ci`](../eject/#eject-ci--expand-the-thin-wrapper-into-the-full-inline-orchestration),
whose keep marker carries the `ci-ejected` token.

When such a file is found, `migrate to single-entry CI` is surfaced as a
**suggested** change in the same accept/decline diff view as everything else:

- **Accepting** replaces the fat `ci.yaml` with the freshly rendered thin
  template (stamped `# golem:keep ci-schema=4`). It rewrites a
  `golem:keep`-marked CI file, only ever on your explicit, opt-in acceptance.
- **Declining** leaves the file untouched. Nothing is recorded, so the
  migration is re-offered on the next run until you adopt it.

When a workflow under `.github/` that `update workspace` will not replace still
refers to one of the old shared repositories, it prints a one-line hint naming
the files and linking to the
[Single-Entry CI Contract](../../ci-cd/single-entry-ci/#moving-older-ci) page.

When the fat file called repo-local workflows (for example
`.github/workflows/build_projects.yaml`), the thin file no longer runs them, and
any repo-specific step they carried silently stops running in CI.
`update workspace` names them in the migration's reason and warns:

```
⚠  .github/workflows/ci.yaml: migrating to single-entry CI stops calling .github/workflows/build_projects.yaml. Their repo-specific steps stop running in CI: move them into the build-projects task in taskfile.yml (gol build projects runs it in CI), then delete them.
```

`golem-ci.yaml` has no per-repo step hook; `gol build projects` runs
the repo's `build-projects` task in CI, so that is where such steps belong. Add
them inside the task's managed markers (an added line is a supported edit) or
after `gol eject task build-projects`. In CI that task runs on the hosted
runner with the toolchain `setup-golem` installs; run a step that needs a
language runtime (a Python test, say) in a container, as Golem's own language
builds do.

#### The paths filter of an older `ci.yaml`

Golem up to 1.14 generated a thin `ci.yaml` whose `push` and `pull_request`
triggers ignore `docs/**` and `*.md`. A run that a filter skips never reports
`ci / CI result`. Before you
[require that check](../../ci-cd/single-entry-ci/#requiring-one-check), the filter
must go.

For a `golem:keep` thin file of schema 2 or 3, `update workspace` offers a
**suggested** change that deletes both filters, adds the comment the current
template has and stamps `ci-schema=4`. It is offered only when the whole `on:`
block is exactly what Golem generated (the branch name may differ) and the only
job of the file calls `golem-ci.yaml@v1`. Accept it in the diff view, or with
`--yes`. With a job of your own beside that call, such as a deploy that
`needs: ci`, the edit is left to you: once the filter is gone, those jobs also
run on docs-only changes unless you give them a condition of their own.

Otherwise, for a thin file with a `paths` or `paths-ignore` under either trigger,
nothing is changed and the filters are named:

```
⚠  .github/workflows/ci.yaml: not changed: golem only drops the paths filter it generated, from a file whose only job calls duplicateguid/golem/.github/workflows/golem-ci.yaml@v1. A run the filter skips never reports "ci / CI result". Before you require that check, delete by hand: `on.pull_request.paths-ignore`
```

Delete them yourself. For an ejected `ci.yaml` that has a filter or no
`ci_result` job, the manual edit is listed instead (see
[The required check of an ejected file](../eject/#the-required-check-of-an-ejected-file)).
A file without a `ci-schema` stamp is yours and is not looked at.

Without the filter a docs-only change starts CI, and `golem-ci.yaml`
[skips the build](../../ci-cd/single-entry-ci/#documentation-only-changes) inside
the run.

#### Docs sites

Golem writes the files of a docs site once and does not reconcile them afterwards, so
`update workspace` never changes one that has content. It never touches layouts, archetypes
or styles, including those an earlier Golem wrote, and it does not move a site to another theme.

It can suggest restoring a file of the scaffold that is empty. It never adds one that
is absent: [`gol generate`](../generate/) does that. See
[The docs site](../generate/#the-docs-site) for the files, and
[`docs --update`](../generate/#docs---update-updating-an-existing-site) for updating a site's versions.

### Environment behaviour

| Environment | Behaviour |
|-------------|-----------|
| Local, interactive terminal | Mandatory changes applied silently; suggested changes offered in an accept/decline diff view |
| Local, no TTY (piped / non-interactive) | Mandatory changes applied; suggested changes **listed** (nagged) but not written |
| CI (detected via the environment) | **Report-only** — drift is reported but nothing is written and no prompt is shown |

### Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--yes` / `-y` | bool | `false` | Accept and apply all suggested changes without prompting. Ignored in CI (always report-only) |
| `--force-managed-sections` | bool | `false` | Replace a managed section body you have edited inside the markers with the current template body |

### What happens to your edits inside `golem:generated` markers

A managed block reconciles **additively**. Its contract is that lines *you* add
inside the markers survive, and that Golem restores the lines *its template*
requires:

- **You never edited the task at all** (`taskfile.yml`). The task's begin
  marker carries a content hash of the body Golem wrote and the CLI version
  that wrote it (`# golem:generated build-api 5 sha256:…@1.1.0`). If the body
  still matches that hash and an **older** CLI wrote it, the body is just an
  older template, so it is **replaced with the current template outright** and
  restamped. This includes template changes that only *remove* a line, which the
  additive repair below can never apply. A body written by the same or a newer
  CLI (a teammate or a pinned CI job on another version) is never downgraded.
  Versions are compared by `major.minor.patch` only, so prereleases of one
  release (for example `1.1.0-alpha.3` and `1.1.0`) count as the same version,
  and neither upgrades the other's bodies.
- **A marker without a hash** (for example one you wrote yourself) is treated
  as edited unless the body is identical to today's template, in which case it
  just gains a hash. Otherwise it is reconciled additively, as described below.
- **A root variable the template declares is missing** (`taskfile.yml`).
  Golem adds it to the top-level `vars:` mapping, after the ones you have, and
  keeps every variable you already define as it is. Because the variable sits
  outside every managed section, accepting the change writes the whole merged
  file, as it does when a task is added.
- **You added a line inside the markers.** Not drift. Nothing is reported and
  nothing is rewritten — this is a supported edit.
- **A line the template requires is missing** and restoring it creates no
  conflicting definition. It is appended and the block is restamped. This is the
  ordinary repair path, and it is what happens when a managed task loses a step
  or `.gitignore` loses a required entry.
- **A line the template requires was changed rather than removed.** Restoring it
  would create a conflicting definition — two `cmds:` keys in one YAML mapping
  (which makes `task` refuse to parse the whole taskfile), an extra step
  appended to your own `cmds:` list (a build step you gave an extra flag would
  run a second time without it), or a `deps:` list added beside your own `cmds:`
  (so the task runs both). Golem will not do that and will
  not silently discard your version either, so it **reports the section and
  leaves the file untouched**, keeping the version stamp the body was generated
  at:

```
1 golem-managed section(s) could not be reconciled and were left untouched:
  • taskfile.yml: the golem-managed section "build-api" differs from the current template inside
    its markers and cannot be reconciled automatically (restoring the template lines would change
    the task's existing "cmds" definition). Restore the managed body, run `gol eject task
    build-api` to own that task permanently, or re-run with --force-managed-sections to replace it.
```

Whether appending is safe is a property of the **file format**: `.gitignore` is
an unordered set of entries, so appending never conflicts; `taskfile.yml` is
YAML, where a restored line must only put back what a task lost, never alter or
extend a key you defined.

Three ways to resolve a reported section:

1. **Restore the managed body** (for example `git checkout` the file) and re-run.
2. **Take ownership.** For a task, `gol eject task <name>` moves it into your
   own taskfile and Golem stops managing it, so it is never reported again.
   `.gitignore` has no per-unit eject — add
   `# golem:keep` to take ownership of the whole file instead.
3. **Take the template** with `gol update workspace --yes --force-managed-sections`,
   which replaces the body and discards your edit. Review the result with `git`.

A section Golem could not reconcile is **never counted in `Applied N suggested
change(s)`** and is **never restamped**. The version stamp is the only durable
evidence that a body predates the current template; rewriting it while leaving
the body alone would report success for work that was not done and permanently
silence the drift check.

### Examples

Reconcile the workspace interactively:

```bash
gol update workspace
```

Accept every suggested change non-interactively (e.g. in a scripted maintenance job):

```bash
gol update workspace --yes
```

The report-only output in CI looks like:

```
CI detected — report-only: 2 golem-managed file(s) out of date; nothing was applied.
  • .github/workflows/ci.yaml
  • taskfile.yml
Run `gol update workspace` locally to reconcile.
```

### What counts as drift

Drift is reported only for what Golem generated. `update workspace` and the
preflight below pass over:

- **A file that does not exist.** Golem keeps no record of having written it, so
  a workflow, a docs site or a `taskfile.yml` your repository does without is
  neither reported nor created. [`gol generate`](../generate/) adds it.
- **A file with no Golem marker.** Without `golem:keep` or a `golem:generated`
  section, a file that differs from the template is yours, for example a
  `ci.yaml` you wrote by hand. Markers from before the tool was renamed count
  as Golem's.

A section missing from a file that has `golem:generated` sections is still
drift. One exception applies to [seed files](../generate/#the-docs-site): an
empty one is restored.

### Drift preflight and `--fail-on-drift`

Independently of running `update workspace`, Golem runs a **report-only drift preflight** before almost every command (the `update` subtree is exempt). It detects whether any Golem-managed files have drifted from the current reference output and **never writes anything** — it only decides how loudly to surface the drift:

| Environment | Default behaviour |
|-------------|-------------------|
| Local (interactive) | One-line **nag** naming the remedy, on commands that can act on it |
| CI | Non-fatal **warning** so stale files are visible in logs |

The message counts the drifted files and names the command that reconciles them:

```
⚠  3 golem-managed files have drifted from the current CLI. Run `gol update workspace` to reconcile.
```

A repository that has never run `gol generate` gets no message.

#### Which commands nag

The unsolicited local nag is withheld on commands that cannot act on managed-file
drift — `version`, `help`, `completion`, `preflight`, `ci detect`, `plugin`,
`config` and `repo-version`. Every other command nags.

**Detection still runs everywhere.** Only the *nag* is withheld: the CI warning
and the `--fail-on-drift` gate below fire on every command in the CLI, including
the ones that never nag. A user or a pipeline that asked about drift always gets
an answer.

The same preflight also mentions, report-only, when a [fat → thin CI
migration](#fat--thin-ci-migration) is available for the repository — it never
migrates anything, only points you at `gol update workspace`. This mention is
withheld on the same commands as the drift nag (notably `completion`).

To turn drift into a hard failure — for example to enforce in CI that managed files are never stale — opt in with the persistent `--fail-on-drift` flag:

```bash
gol build --fail-on-drift
```

When drift is present under this gate, the command exits non-zero:

```
✗  2 golem-managed files have drifted from the current CLI. Run `gol update workspace` to reconcile. (--fail-on-drift)
```

The same policy can be made the default (no flag needed) via config:

```yaml
preflight:
  failOnDrift: true
```

The flag ORs with the config value, so either one enables the gate. `--fail-on-drift` only ever changes the **exit code** of the report-only preflight; it still writes nothing. Reconcile the drift by running `gol update workspace` locally.

## Configuration

Auto-update (checked before every command) is **enabled by default**. To turn it off, set
`auto-update: false` in `<config-dir>/config.yaml` (see
[configuration directory selection](../../configuration/config-yaml/#file-location)):

```yaml
auto-update: false
```

When enabled, Golem checks for updates once every 24 hours. See [config.yaml Reference](../../configuration/config-yaml/) for the full config documentation.

## See Also

- [`gol deploy`](../deploy/) — how the profile layout is resolved at deploy time
- [`gol version`](../version/) — Display the current CLI version
- [config.yaml Reference](../../configuration/config-yaml/) — CLI configuration settings
- [Severity manifest](../../contributing/development/severity-manifest/) — how mandatory vs. suggested changes are classified
- [Convention-Based Workspace Generation ADR]({{< ref "/docs/contributing/adrs/convention-based-workspace-generation" >}}) — design
