+++
title = "Organization Static Checks"
description = "Reusable workflows for security scanning and static checks, consumed via an opt-in org ruleset."
icon = "verified_user"
date = "2026-05-13T00:00:00+00:00"
lastmod = "2026-09-01T00:00:00+00:00"
draft = false
toc = true
weight = 410
+++

# Organization Static Checks

> **Ownership is moving to Orion (target model — not yet live).** The org-wide
> static checks and security scans **will be** owned by
> **`duplicateguid/orion-actions`** (the composite check actions, consumed at `@v2`)
> and invoked by ruleset-triggered **leaf workflows** in
> **`duplicateguid/orion-workflows`** (consumed at `1.6.1`).
>
> **Deployment status:** the leaf workflows are built and tagged, but no
> Orion-scoped ruleset invokes them yet, and this repository is in no Orion
> ruleset's scope. The two Golem-hosted workflows in the
> [Legacy](#legacy-golem-hosted-workflows-deprecated) section therefore remain
> the **live** gate and must **not** be deleted. They are not a bound pair, and
> their removal preconditions differ:
>
> | File | Blocked on |
> |------|------------|
> | `reusable-static-checks.yml` | The org ruleset that delivers it to other repositories being repointed at the `orion-workflows` leaf |
> | `reusable-security-scanning.yml` | This repository being brought into an Orion security ruleset's scope; it is today the sole provider of `Semgrep Scan`, `Trivy FS Scan`, `Security Scanning Summary` and `Setup` on pull requests, and nothing else in the repo provides SAST or CVE scanning |

## Orion-owned model (target)

The org-wide static checks are intended to be the **org floor**: once live they
will run on every pull request via an Orion-scoped org ruleset, independent of a
repo's build-CI shape. The intended seam is:

```text
Orion-scoped org ruleset (user-owned: explicit Orion repo list + `orion-*` glob)
        │  (on: pull_request)
        ▼
orion-workflows/.github/workflows/orion-static-checks.yml      ┐  ruleset-invoked
orion-workflows/.github/workflows/orion-security-scanning.yml  ┘  leaf workflows  1.6.1
        │  uses:
        ▼
orion-actions/actions/pr-checks/*  +  orion-actions/actions/security/*   @v2
```

- **`orion-actions`** will own the check composite actions and their contract,
  consumed at **`@v2`** — its own independent tag line, separate from
  `orion-workflows` (`1.x`, currently `1.6.1`). The two lines move independently by
  design; a reference to one is never rewritten to match the other.
- **`orion-workflows`** hosts the ruleset-invoked leaf workflows, consumed at `1.6.1`.
  Note the tag notation differs between the two repos: `orion-workflows` precise tags are
  bare semver (`1.6.1`, never `v1.6.1`); `orion-actions` floating majors are v-prefixed.
  Pin by SHA and let the comment name the immutable release, since `@v2` moves.
- **Consumption** will be via an **Orion-scoped org ruleset the Orion team
  controls** (explicit Orion repo list + `orion-*` glob) — *not* the general
  organization ruleset. **That ruleset does not yet exist**; creating it (and
  repointing off the legacy Golem workflows) is the step that makes this model
  live. F8 does **not** touch the organization ruleset or other teams' repos.

  The replacement ruleset must enumerate its target repositories explicitly
  rather than rely on a name glob alone, and each target must be verified
  per-repo afterwards, because a glob silently drops any repository whose name
  does not match it.

### Retained check set

Two groups with **different authorization models**:

**Static checks** — enabled per-repo via an `enable_*` custom property:

| Check | orion-actions action | Custom property |
|-------|----------------------|-----------------|
| version.yaml update | `pr-checks/version-yml` | `enable_version_yaml_check` |
| Conventional PR title | `pr-checks/conventional-title` | `enable_conventional_pr_title_check` |
| Sonar check override (optimized) | `pr-checks/sonar-override` | `enable_sonar_check` |

**Security scans** — the enforcing org floor (*not* gated on a repo-settable
enable/disable toggle; see [Enforcement model](#security-floor-enforcement-model)):

| Check | orion-actions action |
|-------|----------------------|
| Semgrep SAST | `security/semgrep` |
| Filesystem vuln scan (Grype, fed by Syft SBOM) | `security/grype` + `security/syft` |

**Dropped** from the legacy set: changelog check, AzDo work-item check, Jenkins
container-precheck, per-commit conventional-commit check (the PR-title gate
suffices), and **Trivy-fs** (reconciled to **Grype + Syft**).

### Custom properties in the Orion model

The Orion model carries five repository custom properties. They do **not** all
mean the same kind of thing, and two of them currently mean nothing at all:

| Property | Status | Effect |
|----------|--------|--------|
| `enable_version_yaml_check` | live | Enables the `version.yaml`-updated check |
| `enable_conventional_pr_title_check` | live | Enables the Conventional Commits PR-title check |
| `enable_sonar_check` | live | Enables the SonarQube check-override mechanism |
| `enforce_semgrep_check` | **inert** | Reaches nothing, now or after enforcement lands |
| `enforce_grype_check` | **inert** | Reaches nothing, now or after enforcement lands |

**`enforce_semgrep_check` and `enforce_grype_check` are inert.** Setting either
to `true` today changes no outcome anywhere: the Orion leaf workflows invoke the
scan composites with `hard_fail: 'false'` pending
the enforcement work, so neither the scan jobs
nor the summary can fail regardless of the property. This is stated explicitly
rather than left implicit because a control the controlled party can set, that
reaches nothing, is worse than an absent control — an absent control is visible,
a placebo one is not.

They do not become live when enforcement lands, either. Enforcement then keys off the
**composite exit code** and nothing else (see
[Security floor enforcement model](#security-floor-enforcement-model)); a
security gate whose value the gated repository can set is a preference, not a
control. `enforce_semgrep_check` is nonetheless still worth leaving set on
repositories, because the legacy Golem-hosted security workflow reads that same
property name and *there* it is live (see
[Legacy](#legacy-golem-hosted-workflows-deprecated)) — clearing it would weaken
the gate that is actually running today. `enforce_grype_check` has no such
second reader: the legacy workflow's filesystem scan is Trivy and keys off
`enforce_trivyfs_check`. So `enforce_grype_check` reaches nothing anywhere, now
or later.

**Consequence for the ruleset:** the Orion scan jobs must **not** be added to the
Orion-scoped ruleset as *required* status checks until enforcement lands and `hard_fail`
flips. A required check that cannot fail is not a gate — it only adds a check
that must be waited on. The static checks
(`version-yml`, `conventional-title`, `sonar-override`) have no such constraint.

### Grype + Syft (SBOM contract)

Security scanning standardizes on **Syft → SPDX-JSON SBOM → Grype**. This is the
same contract the Golem CLI already uses at build time (`gol build sbom`
emits `spdx-json`; `gol validate security` scans the discovered SBOMs with
Grype), so the build-time and PR-time paths do not diverge. The interop contract
is three things — **format `spdx-json`**, the **syft binary version (`v1.46.0`, matching
both the `orion-actions` `security/syft` composite default and the `anchore/syft@v1.46.0`
mandatory pin in Golem's toolchain manifest)**, and **Grype consuming the syft SBOM** (no
second filesystem catalogue). Grype is aligned the same way: `anchore/grype@v0.115.0` in
the toolchain manifest matches the `security/grype` composite default.

The *install mechanism* is deliberately **not** part of the contract, and the two paths
differ. The PR-time composites download a pinned release onto the runner. The build leaves
install nothing: they run inside the `golem-runner` image, which bakes the pinned
toolchain, and they deliberately do **not** use `anchore/sbom-action/download-syft` — it
prepends its own syft to `PATH`, which fails the mandatory-tool gate whenever that syft
falls outside the supported range. Both paths land
on the same version, which is what the contract requires. This
alignment is why Trivy-fs was dropped in favor of Grype. (Grype produces a SARIF
report as a local artifact; under the no-GHAS model below it is **not** uploaded
to Code Scanning.)

### Security floor enforcement model

> **Target state, not today's behaviour.** Everything in this section describes
> the model **after** the enforcement work
> lands. Until then the Orion leaf workflows invoke the scan composites with
> `hard_fail: 'false'` — an approved, documented **interim** in which the scans
> report and never block, and in which the `enforce_*` properties are
> [inert](#custom-properties-in-the-orion-model). The enforcement that is live
> *today* is the legacy Golem-hosted workflow's per-repo `enforce_*` toggle,
> described under [Legacy](#legacy-golem-hosted-workflows-deprecated); that is
> why the legacy files must not be removed before then.

Once live, the security scans are **enforcing by default** and block **only on
findings the pull request introduces**, above an **org-set severity threshold**:

- **New-findings-only** is computed against the PR's **merge base**, not a stored
  analysis — Semgrep via `--baseline-commit <merge-base>` (needs `fetch-depth:
  0`), Grype by diffing the stable `(package, version, vulnerability-ID)` tuple
  between a merge-base scan and a head scan. The baseline is computed at run time
  and never stored in the repo, so nothing the repo controls can alter it.
- **Enforcement is the composite exit code**, inside the ruleset-invoked
  workflow the repo cannot disable — **not** GitHub Code Scanning. This
  preserves the floor's founding property: it survives `gol eject ci` and has
  no per-repo off switch.
- **Severity cap:** block on **critical/high**, report **medium/low**. The
  threshold is **org-set and not repo-settable**, and carries a review date.
- **No GitHub Advanced Security.** Code Security is not licensed for this org and
  will not be, so F8 does not build against Code Scanning or
  `upload-sarif`; `upload_sarif` is `'false'` at every call site (leaving it
  `'true'` against a `403` would hard-fail every PR). Findings are reported via
  the **PR summary comment and job logs** — there is no Code Scanning tab and
  pre-existing findings are not surfaced durably.

> **Rejected posture:** report-only-on-unset ("non-blocking-first") was
> considered and **rejected** — a floor that defaults to off is not a floor.

### Seam with the build meta-workflow

These static checks are **ruleset-triggered PR gates** and are deliberately
kept **orthogonal** to the Golem build meta-workflow (`orion-workflows/ci.yaml`
and the generated `ci.yaml`). They are the org floor and must apply regardless
of a repo's build-CI shape (including ejected or non-Golem Orion repos), so
they are *not* a gated stage inside the build pipeline and are decoupled from
`gol ci detect`.

## Legacy (Golem-hosted workflows, deprecated)

> The remainder of this page documents the **deprecated** Golem-hosted
> workflows (`.github/workflows/reusable-static-checks.yml` and
> `reusable-security-scanning.yml`). Both are still **live**, but they are
> **not a bound pair** and their removal preconditions are different (see the
> table at the top of this page). `reusable-static-checks.yml` stops
> *resolving* for other repositories if deleted; `reusable-security-scanning.yml`
> binds to nothing but simply stops *running*, taking this repository's only PR
> security scanning with it. Neither is removable until its precondition is
> met. Do not add checks to these files; new checks belong in `orion-actions`.

Golem hosts two GitHub Actions workflows that provide security scanning and static checks. `reusable-static-checks.yml` can be distributed to other repositories by an org ruleset's `workflows` rule; `reusable-security-scanning.yml` is not distributed and runs only on Golem's own pull requests. Both also run natively on every Golem PR via their own `on: pull_request` trigger. They replace the legacy monolithic workflow in `org-actions`.

## Overview

| Workflow | Purpose | Checks Performed |
|----------|---------|------------------|
| `reusable-security-scanning.yml` | Security vulnerability detection | Semgrep SAST, Trivy filesystem scan |
| `reusable-static-checks.yml` | Code quality & compliance | Version.yaml, Changelog, PR title, Container precheck, AzDo workitem, SonarQube override |

### Improvements Over Legacy Workflow

| Metric | Legacy (org-actions) | New (Golem) |
|--------|--------------------------|--------------|
| Git checkouts | 9 per PR | 4 per PR |
| Workflows | 1 monolithic | 2 focused |
| Job timeouts | None | All jobs capped (5-15 min) |
| Permissions | Broad workflow-level | Least-privilege per-job |
| Concurrency | Single group | Per-workflow groups |
| PR feedback | 1 comment for everything | Separate security + static comments |

## How to Opt In

1. **Request your repository be added** to the secondary org ruleset by contacting an org admin.
2. **Ensure your repo has custom properties configured** in GitHub (see [Custom Properties](#custom-properties) below).
3. **Opt out of the legacy ruleset** — ask an org admin to remove your repo from the old `ruleset-organization-static-checks` to avoid duplicate runs.

Once added, the workflows run automatically on every pull request (opened, edited, synchronize, reopened, ready_for_review).

## Custom Properties

Both workflows read GitHub repository **custom properties** to determine which checks are enabled. These are configured at the repo level by an org admin.

### Security Scanning Properties

| Property | Values | Effect |
|----------|--------|--------|
| `enforce_semgrep_check` | `true` / `false` | When `true`, Semgrep failure blocks the PR. When `false`, Semgrep runs but failure is non-blocking. |
| `enforce_trivyfs_check` | `true` / `false` | When `true`, Trivy failure blocks the PR. When `false`, Trivy runs but failure is non-blocking. |

### Static Checks Properties

| Property | Values | Effect |
|----------|--------|--------|
| `enable_jenkins_build_check` | `true` / `false` | Enables the container analysis precheck |
| `enable_azdo_workitem_check` | `true` / `false` | Requires an Azure DevOps work item in the PR body |
| `enable_version_yaml_check` | `true` / `false` | Requires `version.yaml` to be updated in the PR (skipped on docs-only PRs — see below) |
| `enable_changelog_check` | `true` / `false` | Requires `CHANGELOG.md` to be updated in the PR |
| `enable_conventional_pr_title_check` | `true` / `false` | Enforces Conventional Commits format on PR title |
| `enable_sonar_check` | `true` / `false` | Enables the SonarQube check override mechanism |

#### Docs-only exemption (version.yaml check)

The legacy `reusable-static-checks.yml` skips **only** the version.yaml check on a
docs-only PR. A PR is docs-only when it changes at least one file and every path
— each `filename` and, for renames, each `previous_filename` from
`GET /repos/{repo}/pulls/{n}/files` — matches `docs/**` or a **root-level**
`*.md`. This is the same set Golem's `ci.yaml` excludes with `paths-ignore`.
As in GitHub path filters, `*.md` does not cross `/`: `projects/foo/README.md`
is not docs-only, and moving `src/x` to `docs/x` is not docs-only either.

The classification fails closed: an API error, an empty file list, an
unparseable listing, or a count that disagrees with the PR's `changed_files`
(e.g. the API's 3000-file cap) all leave the check running. When skipped, the
job logs a `::notice::` with the reason and the step reports `skipped`, which
neither the failure gate nor the summary comment counts as a failure. The
changelog, PR-title, container, Sonar-override and AzDo work-item checks are
unaffected.

## Workflow Details

### Security Scanning (`reusable-security-scanning.yml`)

**Jobs:**

1. **Setup** — Fetches custom properties via GitHub API (no git checkout needed)
2. **Semgrep Scan** — Runs Semgrep SAST analysis and uploads SARIF results
3. **Trivy FS Scan** — Runs Trivy filesystem vulnerability scan and uploads SARIF results
4. **Summary** — Posts or removes a sticky PR comment with security scan results

**PR Comment Header:** `Security Scanning Summary`

### Static Checks (`reusable-static-checks.yml`)

**Jobs:**

1. **Setup** — Fetches custom properties via GitHub API (no git checkout needed)
2. **Compliance Checks** — Uses sparse checkout to validate version.yaml, CHANGELOG.md, and PR title (single checkout for all three)
3. **Container & Workitem Checks** — Full checkout for container precheck and AzDo workitem enforcement
4. **Sonar Check Override** — Overrides SonarQube check status (no checkout needed)
5. **Summary** — Posts or removes a sticky PR comment with static check results

**PR Comment Header:** `Static Checks Summary`

### Bot Exclusions

The AzDo workitem check is automatically skipped for PRs authored by:
- `dependabot[bot]`
- `dependabot-preview[bot]`
- `renovate[bot]`

## PR Comment Behavior

Each workflow manages its own **sticky PR comment**:

- **On failure**: A comment is posted (or updated) listing which checks failed
- **On success**: The comment is automatically removed (clean PR thread)
- **Distinct headers**: Security and static checks use separate comments — they never overwrite each other

## Troubleshooting

### Common Issues

| Symptom | Cause | Fix |
|---------|-------|-----|
| Workflows not running | Repo not in opt-in ruleset | Ask org admin to add your repo |
| Both old and new workflows running | Repo in both rulesets | Remove from legacy ruleset |
| Check says "skipped" | Custom property not set to `true` | Verify repo custom properties in Settings → Custom Properties |
| Compliance checks fail unexpectedly | Sparse checkout may miss required files | Report to Golem maintainers — may need full checkout fallback |
| Run `pending` with zero jobs after a push | An older run of the same PR has not finished and still holds the concurrency group. Previously a *cancelled* run did this indefinitely, because its `always()` summary job kept waiting for a runner; summary jobs now use `!cancelled()` | Cancel the older run from the Actions tab |
