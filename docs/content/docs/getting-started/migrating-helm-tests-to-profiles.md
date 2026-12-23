+++
title = "Migrating Helm tests to profiles with AI"
description = "A copy-paste prompt that lets an AI coding assistant migrate ad-hoc Helm test setups to Golem override profiles."
icon = "smart_toy"
date = "2026-09-24T00:00:00+00:00"
lastmod = "2026-09-24T00:00:00+00:00"
draft = false
toc = true
weight = 150
+++

Golem replaces ad-hoc Helm values handling with **override profiles**: one
directory per cluster and scenario under `chart-overrides/`, selected at deploy
time with `--profile`. If your repository still tests charts with loose values
files, `helm upgrade --install -f … --set …` scripts, or Taskfile or CI jobs, this page
gives you a prompt that hands an AI coding assistant everything it needs to move
that setup to profiles without changing what gets deployed.

For what the result should look like and how to test with it afterwards, see
[Helm test profiles](../helm-test-profiles/).

## How to use this page

1. Open a terminal at the **repository root** and start your assistant there
   (Copilot CLI, Claude, ChatGPT with file access, or similar), so it can read the
   repository.
2. Copy the prompt below and paste it as your first message. Optionally append a
   short **Repository notes** section of your own — the clusters you actually
   test against, which scripts are still in use, anything the AI cannot infer.
3. **Review the plan before letting it write.** The prompt makes the AI stop
   after the inventory and ask its open questions first; answer them, then let it
   continue.
4. **Check every scenario with `--plan`** before you deploy it:
   `gol deploy --plan --cluster <cluster> --profile <profile>` is read-only and
   prints the files each chart receives and the values they merge to.

The prompt is self-contained on purpose: the assistant will not have these docs,
so every rule it needs is written into it.

## The prompt

```text
You are helping me migrate this repository's Helm test and deploy setup to
Golem override profiles. The goal is that, for every existing test scenario,
what gets deployed stays exactly the same — only how the values are organised and
invoked changes. Work from the repository root. Read before you write, and ask me
whenever a decision is ambiguous: never guess.

=== 1. How Golem override profiles work (treat these as hard rules) ===

Layout. Override values live only here:

    chart-overrides/<cluster>/default/<chart>-overrides.yaml    always applied first
    chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml  applied second, only
                                                                with --profile <profile>

- <cluster>, <profile> and <chart> must each be a single path segment: no "/"
  or "\", and not exactly "." or "..". The directory path is the whole schema:
  there is no manifest.
- <chart> is the NAME OF A SUBDIRECTORY OF helm-charts/ — that set is the list of
  "known charts". The file name must be exactly <chart>-overrides.yaml.
- The Helm release name is the chart directory name
  (helm upgrade --install <chart> ... --wait --timeout <t>).
- <cluster> must be a cluster defined in my Golem config.yaml (with a
  kube-context). --cluster falls back to active-cluster from config. Never invent
  cluster names; ask me.
- Exactly two layers exist: default, then at most ONE named profile. --profile
  takes a single name; profiles do not inherit from or stack on each other. A
  scenario that combines two others needs its own profile directory holding both
  deltas. The same scenario on two clusters needs a directory under each cluster.
- default/ applies to EVERY deploy of that cluster, including a plain deploy with
  no --profile. Only put values there that every deploy of that cluster should
  get. Scenario-specific values never go into default/.
- --profile default is legal and resolves to the default layer alone, but unlike
  omitting --profile it is validated as a named profile: it fails when
  chart-overrides/<cluster>/default/ is missing or empty. Prefer omitting
  --profile.
- Each resolved file becomes one ordered "helm -f" argument (default first, then
  the profile). Golem only resolves paths; Helm does 100% of the merging. Golem
  passes no --set flags of its own for local charts, so any --set in the old
  setup must become YAML in an override file.
- A chart with no file in the profile directory just gets its default layer; the
  deploy continues. Charts with no file in either layer get no override values.
- There is no ad-hoc values-file flag: a one-off values file must become a
  profile.

Validation (hard errors, raised before any Helm call — never warnings):
- A named profile whose directory does not exist. The error lists the profiles
  that do exist ("available: default, ...").
- A named profile whose directory contributes no override file for any known
  chart (an empty profile).
- A file in a layer directory (including default/) whose name matches no known
  chart, e.g. a typo like pki-stak-config-overrides.yaml. --plan and a real
  deploy both report it, with a "did you mean" suggestion (deploy chart --repo
  checks only the profile directory, because its chart is not in helm-charts/).
  So every file in a layer directory must be <known-chart>-overrides.yaml —
  no README, no .bak, no scenario notes in those directories.

Where --profile applies. It is accepted by all three deploy commands:
    gol deploy --cluster <c> --profile <p> [--run-helm-tests]
        full pipeline: build -> push images -> install charts -> (helm tests)
    gol deploy charts --cluster <c> --profile <p> [--run-helm-tests]
        install every chart from already-built artifacts/charts/*.tgz
    gol deploy chart <chart> --cluster <c> --profile <p> [--namespace <ns>]
        install one chart
It affects ONLY the chart-install stage. Build, image push and Helm tests ignore
it — helm test runs against what is already installed. Helm tests can also be run
separately with: gol test charts --cluster <c>, or
gol test chart <chart> --cluster <c> [--filter name=<test-hook>].
deploy charts and the root deploy forward --profile through the Taskfile task
"install-charts" (gol deploy chart <chart> {{.CLUSTER_ARG}}
{{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} ...). Check that this repo's install-charts
task passes {{.PROFILE_ARG}} on every "gol deploy chart" line: "gol generate
taskfile" never rewrites an existing task, and customized tasks may not pass
it. If it is missing, --profile is silently
ignored on those two surfaces while --plan still labels the stage applied.
Propose adding {{.PROFILE_ARG}} to each existing line in place; do not add a
second line per chart (accepting the "gol update workspace" suggestion
appends new lines and keeps the old ones, so each chart would install twice).

Preview (read-only, touches no cluster):
    gol deploy --plan --cluster <c> --profile <p>
    gol deploy charts --plan --cluster <c> --profile <p>
prints, per chart, the ordered override files ("helm -f order", each tagged
[default] or [profile]) and the "merged values" of those files. The merged values
are the override layers only, not Helm's final .Values: the chart's own
values.yaml is merged in afterwards by Helm. A merged value shown as "key: null"
is a deletion instruction applied to the chart defaults.

=== 2. Helm merge semantics — write every profile as a minimal DELTA ===

A profile file contains only what differs from default/ for that cluster and
chart, never a copy of it. Anything default/ sets that the profile does not
mention survives into the deploy. When a later layer sets a key:
- Maps are deep-merged key by key; keys the later layer omits survive.
- Lists are replaced wholesale, never appended or merged element-wise. To add one
  entry to a list of five, the profile must restate all six.
- Scalars are replaced.
- "key: null" deletes the key (and a whole block if the key is a map), including
  from the chart's own values.yaml defaults. Use it for mode switches: if
  default/ configures mode A with a block, the profile for mode B must set the
  new mode AND null the old block, otherwise the stale block merges through and
  the deploy still succeeds with the wrong configuration. Example:
      # default/pki-stack-config-overrides.yaml
      pkiMode: adcs
      adcsIssuer:
        adcs:
          credentialsSecretRef: adcs-creds
      # selfsigned/pki-stack-config-overrides.yaml
      pkiMode: selfsigned
      adcsIssuer: null
  Nulls also work for a single nested key (adcsIssuer: {url: null}).
- Footgun: a null is cancelled by ANY later mention of the same key. If default/
  has "adcsIssuer: null" and the profile sets "adcsIssuer: {url: x}", the null
  never reaches Helm and the chart's own defaults for adcsIssuer come back even
  though no override file names them. If a profile needs both a deletion and a
  replacement in the same block, put the null in the PROFILE layer, not in
  default/.
- Helm 3 quirk to report, not to work around: when an upgrade receives no values
  at all (no files resolve, or they are all empty), Helm copies the previous
  release's user-supplied values. Switching a cluster from a scenario back to a
  plain deploy can therefore keep the scenario's values for charts with no
  default/ file. Flag any chart where that applies.

Converting old flags to YAML:
- "--set a.b=c" becomes nested maps (a: {b: c}). Whatever their order on the
  command line, Helm applies all -f files first, then --set-json, --set,
  --set-string, --set-file and --set-literal, in that order — so set-flag values
  belong in the highest layer the scenario uses.
- Preserve types exactly. Plain --set turns ONLY true/false/null (any case), 0
  and base-10 integers without a leading zero into typed values; every other
  value is a string. --set-string makes everything a string. Values files are
  YAML 1.1, so quote every string that YAML would otherwise retype: 1.20
  (float), 010 (octal), yes/no/on/off (bool), 1e3, 0x1F, ~ (null) — e.g.
  --set tag=1.20 becomes tag: "1.20". Escaped dots (--set a\.b=c) are literal
  key names.
- --set list syntax (a={x,y}, a[0].b=c) sets list elements; in YAML restate the
  whole resulting list.
- --set-file, --set-json and --set-literal have no direct equivalent; convert
  them into YAML content, and ask me if the file content is secret or generated.
- Old chains of three or more -f files must be flattened into default/ plus one
  profile, computing the combined value per key with the rules above.

=== 3. Procedure — do these steps in order ===

(a) Inventory. Before changing anything, find every: loose values file (*.yaml
    used with -f), helm invocation (helm install/upgrade/template/test/uninstall),
    --set/--set-string/--set-file flag, shell script, Taskfile task, Makefile
    target, CI job (e.g. .github/workflows, .gitlab-ci.yml, azure-pipelines) and
    existing chart-overrides/ file, including scenario files such as weekly.* or
    qa-scenarios/*. Golem reads only the layout in section 1; anything else
    under chart-overrides/ has no effect on a deploy. List the directory names under helm-charts/ and the
    clusters I have configured (ask me if you cannot read my Golem config).
    Present it as a table: source | scenario | cluster | chart | values
    sources in order | helm/test commands | notes. Then STOP and ask your open
    questions before step (b).

(b) Decide placement. For each scenario, propose the target cluster and profile
    name (lowercase, kebab-case, single segment, e.g. qa-selfsigned). When the
    cluster or the name is ambiguous, ask me. Scenario files (weekly.*,
    qa-scenarios/*, anything used only by some test runs) always become a named
    profile, never default/.

(c) Write the layers. Move values shared by every deploy of a cluster into
    chart-overrides/<cluster>/default/<chart>-overrides.yaml. Write each profile
    as a minimal delta over default/, converting --set flags into YAML as
    described above. Only create a profile file for charts the scenario actually
    changes. If some scenario did NOT receive a value in the old setup, that
    value does not belong in default/ — a null cannot bring back the chart's own
    default (see (d)).

(d) Removals. Use "key: null" in the profile file only where the old effective
    values for that scenario also ended with the key deleted (or the scenario
    needs a mode-switch block from default/ gone), respecting the
    null-cancellation rule. A null deletes the key from the chart's values.yaml
    too, so it is never a way to "undo" default/ back to the chart default; for
    that, keep the value out of default/ or restate the chart's value in the
    profile.

(e) Replace invocations. Replace old helm install/upgrade commands and scripts
    with the Golem commands, e.g.
        gol deploy charts --cluster <c> --profile <p> --run-helm-tests
    or "gol deploy --cluster <c> --profile <p> --run-helm-tests" when the
    scenario also needs a build and image push. Map "helm test" to
    --run-helm-tests or "gol test chart(s)". Keep non-Helm test steps (API
    checks, smoke scripts, kubectl assertions, report collection) as they are,
    running after the deploy. Update Taskfile tasks and CI jobs the same way.
    Golem always runs exactly "helm upgrade --install <chart>
    artifacts/charts/<chart>-<version>.tgz --wait --timeout <t>
    --kube-context <from config>" plus the resolved --values files (and
    --namespace/--create-namespace only on "gol deploy chart"). Flag as a
    behaviour change any old command that differs: another release name,
    namespace or chart source (Golem installs the chart built by
    "gol build"), no --wait, or any helm flag other than
    -f/--set*/--kube-context/--namespace/--timeout — especially --reuse-values,
    --reset-values, --reset-then-reuse-values, --post-renderer, --version,
    --atomic, --no-hooks and --skip-crds. Namespace caveat: "gol test"
    has no --namespace and always tests in the kube-context's namespace, and
    "gol deploy charts" / "gol deploy" cannot set one. Flag any scenario
    that needs a non-default namespace instead of silently mapping it.

(f) Verify equivalence, per scenario and per chart:
    1. Compute the old effective override values (old -f files in order plus
       set-flags, in Helm's order, merged with the rules in section 2). If the
       old command used --reuse-values, the previous release's values were part
       of it — say so.
    2. Run "gol deploy --plan --cluster <c> --profile <p>" and compare its
       "merged values" and file order with step 1.
    3. Where the chart can be rendered locally, compare
       "helm template <chart> helm-charts/<chart> <old -f/--set flags>" with
       "helm template <chart> helm-charts/<chart> -f <each file --plan listed, in
       order>" and diff the output (run "helm dependency build helm-charts/<chart>"
       first if needed). This step is REQUIRED for any scenario that used
       --set: --plan does not reproduce YAML 1.1 typing (yes/on stay strings
       there), so only helm template shows a retyped value.
    Report every difference, however small. Also run
    "gol deploy --plan --cluster <c>" (no profile) to confirm the
    default layer alone is still what a plain deploy should get.

(g) Clean up last. Only after verification passes and I confirm, delete the old
    values files and scripts in a SEPARATE commit from the one that adds the
    profiles, so the migration can be reviewed and reverted independently.

=== 4. Guardrails ===

- Never deploy to a cluster, run helm install/upgrade/uninstall/rollback, kubectl
  apply/delete, or any other command that changes a cluster or deletes files
  without my explicit approval for that specific command. --plan, --dry-run,
  helm template and reading files are always fine.
- Never invent chart, cluster or profile names; charts come from helm-charts/,
  clusters from my Golem config or from me.
- Keep secrets (passwords, tokens, keys, certificates) out of override files. If
  an old script injects one via --set or an environment variable, stop and ask
  how it should be supplied.
- Preserve comments from the original values files, next to the values they
  describe.
- Put only <known-chart>-overrides.yaml files inside chart-overrides/<cluster>/*/.
- Do not edit helm-charts/<chart>/values.yaml or templates to make values fit.

=== 5. Output format ===

Reply with these sections, in this order:
1. Inventory table (step a).
2. Proposed tree of chart-overrides/ after the migration.
3. Per-file diffs: every created, changed or deleted file, including scripts,
   Taskfile and CI changes.
4. Verification results per scenario: the commands you ran, and "identical" or
   the exact differences.
5. Open questions and anything you deliberately left unchanged, with reasons.
```

## What a good result looks like

**Before** — a script and two loose values files:

```bash
# scripts/qa-selfsigned.sh
helm upgrade --install pki-stack-config helm-charts/pki-stack-config --wait \
  --kube-context dev-admin@kubernetes \
  -f qa/values-dev.yaml -f qa/values-selfsigned.yaml \
  --set pkiMode=selfsigned
helm test pki-stack-config --kube-context dev-admin@kubernetes
./scripts/check-certs.sh
```

**After** — the values live in the profile tree:

```text
chart-overrides/
  dev/
    default/
      pki-stack-config-overrides.yaml     # from qa/values-dev.yaml
    qa-selfsigned/
      pki-stack-config-overrides.yaml     # qa/values-selfsigned.yaml + --set pkiMode=selfsigned
```

and the script shrinks to a preview, a deploy and the non-Helm check:

```bash
gol deploy --plan --cluster dev --profile qa-selfsigned   # review first
gol deploy --cluster dev --profile qa-selfsigned --run-helm-tests
./scripts/check-certs.sh
```

In this example `pki-stack-config` is the repository's only chart. The root
`gol deploy` builds it (and pushes any container images) first, then installs and tests every chart under
`helm-charts/`. In a repository with several charts, a good migration reports that
change of scope, and the switch from `helm-charts/pki-stack-config` to the built
chart archive, as open questions rather than making them silently.

The AI's verification section shows the same merged values for the old and new
setups, and the old `qa/` files are removed in a follow-up commit.

## Further reading

- [Helm test profiles](../helm-test-profiles/) — the QA walkthrough: laying out scenarios, deploying one with `--profile` and running tests
- [Override Profiles](../../cli-reference/deploy/#override-profiles) — layout, layer order and scenarios
- [Writing override files](../../cli-reference/deploy/#writing-override-files) — map/list merge rules and [`key: null`](../../cli-reference/deploy/#deleting-a-value-with-key-null), including the [null-cancellation footgun](../../cli-reference/deploy/#a-null-is-cancelled-by-any-later-mention-of-the-key)
- [Override-profile preview](../../cli-reference/deploy/#override-profile-preview) and [Stage applicability](../../cli-reference/deploy/#stage-applicability) — what `--plan` shows
- [Override-profile errors](../../cli-reference/deploy/#override-profile-errors) — every hard error and why
- [`gol deploy charts`](../../cli-reference/deploy/#gol-deploy-charts) — `--profile` and `--run-helm-tests`
- [`gol test chart`](../../cli-reference/test/#gol-test-chart-name) — running Helm tests separately
