+++
title = "Required-Check Safety Net"
description = "Why a required status check that is never posted blocks pull requests silently, and the unconditional failure path that makes the block visible."
icon = "gpp_maybe"
date = "2026-08-20T00:00:00+00:00"
lastmod = "2026-08-20T00:00:00+00:00"
draft = false
toc = true
weight = 411
+++

## The hazard

When a ruleset requires a status check **by name**, GitHub does not treat a check that was never
posted as skipped or passed. It sits in `expected` state indefinitely and the pull request is
blocked with no failing job, no annotation, and no actionable error.

This is the mirror image of a vacuously green check. It is **silent red**: the PR is blocked, and
the block is indistinguishable from a hung runner, a queue backlog, or a misconfigured runner
label. The natural response is to wait, then to re-run, then to bypass — none of which surface the
real cause.

Blocking on uncertainty is the correct default. The defect is not the blocking, it is that the
block carries **no diagnosis**.

## Why it applies to this repository

> **Current status (measured 2026-09-01):** no `required_status_checks` rule and no
> classic branch protection currently name `SonarQube Code Analysis` on `master` or
> any other branch, so today the check is **advisory**, not required.
>
> ```bash
> gh api repos/duplicateguid/golem/rules/branches/master --jq '[.[].type]'
> # → no "required_status_checks" entry
> gh api repos/duplicateguid/golem/branches/master/protection
> # → 404 Branch not protected
> ```
>
> The hazard below is what happens **once** the check is made required by a ruleset
> change. Until then `sonar_gate_guard` still
> earns its place: it turns a silently-missing analysis into a visible failing
> check, and the watchdog stays correct either way because it reads the live ruleset
> and only acts when the check is actually required.

When `SonarQube Code Analysis` is the required status check on a gated branch
(historically `master`, `release/**`, `hotfix/**`, `dev/**`), two facts combine badly:

1. **The check is not produced by Actions.** It is posted by the SonarQube GitHub App
   (the SonarQube GitHub App) when an analysis reaches the SonarQube server. Query any commit and the
   producer is visible:

   ```bash
   gh api repos/duplicateguid/golem/commits/<sha>/check-runs \
     --jq '.check_runs[] | {name, conclusion, app: .app.slug}'
   ```

2. **The analysis is conditionally produced.** The `sonar` job in `ci.yaml` depends on six upstream
   jobs. If any of them fails or is skipped, `sonar` is skipped, no analysis is submitted, and the
   SonarQube app has nothing to post.

So a single transient infrastructure flake — a registry timeout during a cross-compile, say — in any
of six jobs withholds the required check entirely. That is a routine event, not an edge case.

A second trigger is easy to miss: `ci.yaml` carries `paths-ignore: ['docs/**', '*.md']`, so a
**documentation-only pull request never triggers CI at all** and reaches exactly the same dead end.

## The rule

> **Never require a conditionally-produced check without an unconditional failure path.**

If a check can fail to be produced, something that always runs must post it as **failing** when it
was expected and did not appear. The alternative — requiring job conclusions instead of
app-produced checks — is equally valid and is what the Orion-scoped rulesets do, because a job that
crashes reports `failure` loudly and attributably.

There is one outcome worse than the bug: **a green check that measured nothing.** Green is the one
state nobody looks behind. Red-when-unmeasured is correct. Pending-when-unmeasured is the bug.

## How the safety net works

Two components, both in this repository.

### `sonar_gate_guard` (job in `ci.yaml`)

`needs: [sonar]` with `if: !cancelled()`, so it runs even when `sonar` is skipped. It does not use `always()`: `ci.yaml` cancels superseded pull request runs, and an `always()` job keeps waiting for a runner after its run is cancelled, which wedges the concurrency group.

| `sonar` result | Behaviour |
|---|---|
| Not `success` | No analysis was submitted, so nothing can arrive. Posts the failing verdict immediately. |
| `success` | An analysis was submitted, so a verdict may still be in flight. Waits up to 5 minutes for it and posts the failing verdict only if it never lands. |

The second row implements the other half of the rule: the check was *expected* and *not produced*.

### `sonar-gate-watchdog.yml` (separate workflow)

A workflow that never starts cannot guard itself, so the watchdog runs on every pull request with
no path filter and asks a deliberately mechanism-agnostic question: **did a `ci.yaml` run ever
appear for this head commit?** If none did, the analysis cannot exist. That question catches the
`paths-ignore` case *and* an unparseable, renamed, or disabled `ci.yaml`.

The watchdog only acts when the check is actually required on the PR's base branch, which it reads
live:

```bash
gh api repos/duplicateguid/golem/rules/branches/master \
  --jq '[.[] | select(.type == "required_status_checks")
             | .parameters.required_status_checks[]?.context]'
```

Nothing duplicates the ruleset in YAML, so this stays correct when the ruleset changes and needs no
`admin:org` to maintain. On a base where the check is not required, a red check would be pure noise
that trains people to ignore red, so the watchdog stays silent.

## Design constraints worth preserving

**`if: always()` on the `sonar` job is not an acceptable substitute.** With coverage artifacts
missing, the scan either fails (still no decoration) or submits a degraded analysis and the app
posts green on inputs nobody validated. `sonar`'s `needs:` list stays strict; the analysis is never
run on partial input.

**The verdict is posted as the SonarQube app, never as a commit status.** GitHub's rule is that if
a check and a commit status share a name, *both* must pass when that name is required. A failing
commit status named `SonarQube Code Analysis` would therefore be a sticky red that no later genuine
green could ever clear. Posting as the same app means a real analysis posts a newer check run of
the same name and supersedes the guard's verdict naturally.

**The guard cannot post success.** `conclusion: "failure"` is hardcoded in
`.github/actions/sonar-gate-guard/guard.sh`. There is deliberately no input, branch, or flag that
produces any other conclusion.

**Both guards fail closed, including against themselves.** Every question they ask — "is the check
required here?", "did CI start?", "has a verdict appeared?" — posts the failing verdict when the
answer cannot be obtained, and the guard step runs even when an earlier step in its own job died.
The first watchdog run against a gated branch proved why this matters: listing workflow runs needs
`actions: read`, the query 403'd, the step aborted, the guard was skipped, and nothing was posted.
A guard that dies quietly is indistinguishable from the bug it exists to fix.

## Clearing a posted verdict

| Cause | Remedy |
|---|---|
| Upstream job failed | Fix or re-run it. A successful run submits a real analysis whose verdict supersedes the guard's. |
| Analysis ran, verdict never published | Re-run the `sonar` job. |
| Documentation-only PR onto a gated branch | Preferably include a change outside the ignored paths so a real analysis runs. If the PR is genuinely documentation-only, add `override#sonar_checks` to the PR body: the static-checks workflow then marks the check passed. That is an explicit, attributable human decision recorded on the PR — not a check that passed itself. |

Note that the override path *requires the check to already exist*, so the guard is what makes it
usable on a documentation-only PR.

## Known gaps

- **Fork pull requests** receive no secrets, so no app token can be minted and neither guard can
  post. Fork PRs onto gated branches remain exposed to the original hazard.
- **Cancelled runs** (the `cancel-in-progress` concurrency policy) cancel the guard too. This is
  benign: the superseding run posts on the new head commit, which is the commit a ruleset
  evaluates.
- The guard covers the `SonarQube Code Analysis` gate only. Any future required check that is
  conditionally produced needs its own unconditional failure path, per the rule above.

## Verifying a change to any of this

A passing CI run proves nothing, because in the healthy case the check posts anyway. Validate with a
**positive control**: induce an upstream job failure on a scratch branch and confirm the required
check still posts with conclusion `failure`. Query both instruments, since a required context can be
either a check run or a commit status:

```bash
gh api repos/duplicateguid/golem/commits/<sha>/check-runs --jq '.check_runs[] | {name, status, conclusion}'
gh api repos/duplicateguid/golem/commits/<sha>/status      --jq '.statuses[]  | {context, state}'
```

Before trusting any query that returns nothing, run it first against a case known to be present and
confirm it returns that. An instrument that has only ever returned empty cannot distinguish "absent"
from "not looking in the right place".
