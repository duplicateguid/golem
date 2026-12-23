+++
title = "CI/CD Integration"
description = "Run Golem in GitHub Actions with the reusable workflows and actions served from the Golem repository."
icon = "sync"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 400
+++

Golem's CI for GitHub Actions lives in the Golem repository itself: three
composite actions and seven
[reusable workflows](../reusable-workflows/) in `duplicateguid/golem`, called
at the floating `v1` tag. A consuming repository carries one short `ci.yaml`
that calls them; Golem's own CI uses the same actions.

1. **Run `gol generate all`** (or `gol generate ci`). On GitHub it writes a thin
   `ci.yaml` that calls `golem-ci.yaml@v1`.
2. **While the Golem repositories are private**, add a `GOLEM_TOKEN` secret
   with read access to them, and in `duplicateguid/golem` set **Settings →
   Actions → General → Access** to allow access from repositories owned by the
   user. Only repositories with the same owner can call the workflows then.
3. **Push.** Each job installs `gol` from a release and runs the stages your
   repository's shape needs.

## Pages

- [Single-Entry CI Contract](single-entry-ci/): the generated `ci.yaml`, what it
  runs, ejection, and moving CI generated against the old shared repositories
- [Reusable Workflows and Actions](../reusable-workflows/): a section of its own,
  with every workflow and action, the tag policy, permissions and
  [Zizmor](../reusable-workflows/zizmor/)
- [Golem's Own CI](golem-own-ci/): how Golem checks, builds and releases itself,
  and where images, the `golem-common` chart and releases are published
- [Mandatory tool preflight](mandatory-tool-preflight/), the
  [toolchain manifest](aqua-manifest/), [aqua onboarding](aqua-onboarding/) and
  the [CI runner image](ci-runner-image/)

## Other CI systems

Nothing in the CLI depends on GitHub Actions. On any CI system with Docker,
install `gol`, run `gol repo-version` for the version, then the `gol build`,
`gol validate` and `gol publish` commands. With `CI=true` the
[tool preflight](mandatory-tool-preflight/) fails instead of warning.

Credentials for publishing go in with `--user` and `--token`, or the
`CI_ARTIFACTORY_USR` and `CI_ARTIFACTORY_PAT` environment variables (see
[`gol publish`](../cli-reference/publish/)).

## Artifacts

Golem writes build outputs to the `artifacts/` directory:

```
artifacts/
├── charts/      # Helm chart packages (.tgz)
├── sboms/       # Software Bill of Materials
├── sarif/       # Security scan results (SARIF format)
│   └── security/
├── go/          # Go binaries
└── projects/    # Other project artifacts
```

Collect these after the pipeline runs.
