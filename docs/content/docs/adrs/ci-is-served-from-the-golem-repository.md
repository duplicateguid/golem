+++
title = 'CI Is Served From the Golem Repository'
draft = false
icon = "description"
weight = 120
description = 'The composite actions and reusable workflows that Golem and its consumers run live in the Golem repository, are called at the floating major tag, and run on the hosted runner.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["ci", "github-actions", "release"]
+++

## Context

Golem generates GitHub Actions workflows for the repositories that use it, and
runs its own. Both used to call actions and reusable workflows kept in separate
shared repositories, versioned on their own tag lines, and pinned in Golem by
constants that Renovate moved. Those repositories are not available to this
project, so neither Golem's CI nor the CI it generates could run.

The old workflows also ran consumer jobs inside the Golem runner image. A
`gol build` starts sibling containers that bind-mount the workspace; inside a
GitHub `container:` job there is no Docker socket and the workspace path is not
the host path, and the CLI has no translation between the two. That worked
only on self-hosted runners prepared for it.

## Decision

- **One repository.** The composite actions live in `duplicateguid/golem` under
  `.github/actions/` (`setup-golem`, `golem-version`, `golem-release`), and the
  consumer reusable workflows under `.github/workflows/golem-*.yaml` (`golem-ci`
  and six stage workflows). There is no separate CI repository.
- **One tag line.** Consumers call them at `@v1`, the floating major tag the
  release workflow moves to each general-availability release. The generated
  CI writes that ref from one constant. A breaking change to an input, output,
  secret or required permission is a new Golem major.
- **Golem runs what it offers.** Golem's own workflows call the same actions
  from `$/.github/actions/` at the commit under test, call `golem-docs.yaml`
  for the site, and run `golem-ci.yaml` against the repository whenever the
  consumer surface changes (`consumer-smoke.yml`). What only Golem needs sits
  on top.
- **Jobs run on the hosted runner.** Every consumer job runs on `runs-on`
  (default `ubuntu-latest`) and installs `gol` with `setup-golem` from a
  release, selected by the `golem-version` input. The runner image is still
  published for local and self-hosted use, but it is not part of the consumer
  contract.
- **Publishing uses the run's token.** Images go to `ghcr.io/<owner>` and
  charts to `oci://ghcr.io/<owner>/charts` with `GITHUB_TOKEN` and
  `packages: write`. The only secret is the optional `GOLEM_TOKEN`, for reading
  Golem's releases while its repositories are private. While private, the
  repository must also allow Actions access from repositories owned by the
  user, so only same-owner repositories can use the CI.
- **Only Golem's own checks.** Pull requests to Golem run the `version.yaml`
  bump check and the conventional title check, which block, and Semgrep and
  Trivy, which are advisory. There is no code-quality service, no work-item
  check, and no check delivered from outside the repository.
- **The generated CI follows the repository's default branch.** Triggers use
  the branch `origin/HEAD` names when the file is generated, and publish gates
  compare against the default branch at run time, never a literal name.

## Consequences

- A change to the CI contract ships with a Golem release; there is no second
  release process to keep in step.
- Until the first release is cut, the `v1` tag does not exist and every
  generated `@v1` reference fails to resolve.
- Inside a called `golem-*.yaml`, actions are `$/` references, which resolve to
  the same commit as the workflow. The smoke run exercises a change to an action
  before it is released, and a consumer that pins a workflow to a commit gets
  the actions of that commit. `$/` needs Actions runner 2.336.0 or newer.
- Consumers on GitHub-hosted runners can build without preparing a runner.
  Each job installs `gol` and the toolchain, which costs time on every run.
- Images can be published only to ghcr. A repository that published elsewhere
  must change its registry or keep its own workflow.
- `gol update workspace` moves CI generated against the old shared repositories
  in place, and lists what it cannot move. See the
  [Single-Entry CI Contract](../../ci-cd/single-entry-ci/).
