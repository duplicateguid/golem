+++
title = "Zizmor"
description = "How Zizmor checks Golem's workflows and actions on every pull request, what to do about a finding, and how to add it to a repository that calls them."
icon = "policy"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 430
+++

[Zizmor](https://docs.zizmor.sh/) is a static analyser for GitHub Actions. It
reads workflow and action files and reports security problems in them, such as an
action that is not pinned to a commit or a script that pastes in untrusted text.

Golem's workflows run in other repositories, with those repositories' tokens and
secrets, so a weakness here is a weakness everywhere they are called. That is why
a Zizmor finding fails the pull request.

## How it is wired up

- **The check** is `.github/workflows/zizmor.yml`. It runs on every pull request,
  whatever files it changes, and shows up as "Zizmor Workflow Scan". Any finding
  fails it.
- **The rules** are in `.github/zizmor.yml`. It turns off two style rules;
  everything else is on.
- **The exceptions** are `# zizmor: ignore[...]` comments. Each accepts one kind of
  finding, in the file it is about, with the reason.
- **The guard** is a test,
  `projects/golem/tests/integration/static_security_checks_test.go`. It fails if
  Zizmor is no longer pinned, or if a finding no longer fails the job.

The workflow does four things that matter:

- **It installs a pinned Zizmor.** `ZIZMOR_VERSION` and `ZIZMOR_SHA256` name one
  wheel on PyPI, and `pip` refuses any other file. No third-party action is used.
- **It scans all of `.github`**, so the reusable workflows, the composite actions
  and Golem's own CI are all covered.
- **It uses the `pedantic` persona**, Zizmor's stricter mode. The default mode does
  not report a workflow that has no `permissions:` block.
- **It passes the run's token**, which has only `contents: read`. With a token
  Zizmor can also look up the actions used: whether they have known
  vulnerabilities, and whether a pinned commit is the version its comment names.

It uploads no SARIF, because GitHub code scanning is not available on a private
personal repository. Findings are in the job log.

It is a separate workflow from `security-scanning.yml` (Semgrep and Trivy), whose
findings are advisory and do not fail the run.

## The rules

Two rules are off in `.github/zizmor.yml`:

| Rule | Why it is off |
|------|---------------|
| `undocumented-permissions` | Style only: asks for a comment beside every permission |
| `anonymous-definition` | Style only: asks for a name on every job |

These are the rules you are most likely to meet when you change a workflow:

| Rule | What it wants |
|------|---------------|
| `unpinned-uses` | Pin a third-party action to a full commit, with the version in a comment: `actions/checkout@3d3c42e… # v7.0.1`. Refer to Golem's own files as `$/.github/...`, which needs no pin. |
| `artipacked` | Set `persist-credentials: false` on `actions/checkout`, so the token is not left on the runner. |
| `template-injection` | Do not put `${{ }}` in a `run:` script. Pass the value through `env:` and use the shell variable. |
| `excessive-permissions` | Start the workflow from `permissions: {}` or `contents: read`, and give each job only what it needs. |
| `secrets-inherit` | Pass each secret by name instead of `secrets: inherit`. |

The full list is in the
[Zizmor audit documentation](https://docs.zizmor.sh/audits/).

## Run it locally

From the repository root, with [uv](https://docs.astral.sh/uv/) installed:

```bash
uvx zizmor@1.33.1 --offline --config .github/zizmor.yml --persona pedantic .github
```

Use the version in `zizmor.yml`, so you see what CI will see. `--offline` skips
the lookups that need a token. To include them, drop `--offline` and set
`GH_TOKEN`:

```bash
GH_TOKEN="$(gh auth token)" uvx zizmor@1.33.1 --config .github/zizmor.yml --persona pedantic .github
```

## When it reports a finding

1. **Fix it** if you can. The table above covers the common ones, and each finding
   links to its documentation.
2. **Accept it** if the code has to be that way. Put a comment on the line the
   finding points at, naming the rule and the reason:

   ```yaml
   with: # zizmor: ignore[artipacked] golem-release reads tags from origin; nothing uploads .git
     fetch-depth: 0
   ```

3. **Turn a rule off** in `.github/zizmor.yml` only when it is wrong for every
   file, because that hides later findings too.

### Findings accepted today

| Where | Rule | Reason |
|-------|------|--------|
| `golem-publish-release.yaml`, `publish_release.yml` | `artipacked` | The release needs the checkout's token to read tags from `origin`. |
| `golem-docs.yaml` | `excessive-permissions` | Its jobs inherit the caller's grant, so that a caller which only validates the site does not have to grant Pages access. |
| `build_docker.yml` | `excessive-permissions` | The job inherits the caller's grant, because only the publishing call has `packages: write`. |
| `golem-release/action.yml` | `superfluous-actions` | The asset check before it depends on that release action. |

To list them from the files, add `--no-ignores` to the command above.

## Upgrade Zizmor

Renovate does not track the pin. To upgrade:

1. Pick a version on [PyPI](https://pypi.org/project/zizmor/#files) and copy the
   SHA-256 of its `manylinux` `x86_64` wheel.
2. Change `ZIZMOR_VERSION`, `ZIZMOR_SHA256` and the file name in the comment in
   `.github/workflows/zizmor.yml`, all together.
3. Run the new version locally. New releases add rules, so expect findings.

## Use it in a repository that calls Golem

The reusable workflows do **not** run Zizmor on your repository, and
`gol generate` does not add it. Golem's check covers Golem's files only. To check
your own:

1. Copy `.github/workflows/zizmor.yml` from this repository. It depends on nothing
   else in Golem.
2. Add a `.github/zizmor.yml` that allows the `v1` tag for Golem:

   ```yaml
   rules:
     undocumented-permissions:
       disable: true
     anonymous-definition:
       disable: true
     # Golem's workflows and actions may follow the v1 tag. Everything else must
     # be pinned to a commit.
     unpinned-uses:
       config:
         policies:
           "duplicateguid/golem/*": ref-pin
           "*": hash-pin
   ```

   Without the `unpinned-uses` part, Zizmor reports the generated
   `golem-ci.yaml@v1` line as an error. The alternative is to pin Golem to a
   commit and move the pin yourself.
3. In the generated `ci.yaml`, add `permissions: {}` on its own line above
   `jobs:`. The `ci` job keeps its own `permissions:` block, so nothing changes
   when it runs. Without this line the pedantic persona reports
   `excessive-permissions`.

With those two changes the generated `ci.yaml` has no findings in Zizmor 1.33.1.

{{< alert context="info" >}}
While `duplicateguid/golem` is private, your run's token cannot read it, so
Zizmor's online lookups of Golem's workflows may fail. Add `--offline` to the
Zizmor command until Golem is public.
{{< /alert >}}
