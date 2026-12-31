+++
title = "Repository Layout"
description = "The directories and files Golem looks for in a repository, and what it does with each."
icon = "folder_open"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 130
+++

Golem finds what to build from where files are, so a repository needs no build
manifest. `gol generate`, `gol build` and [`gol ci detect`](../../cli-reference/ci/)
all read the same layout.

## Directory structure

```
your-repo/
├── helm-charts/     # Helm charts, one directory each
├── images/          # Container images, one directory with a Dockerfile each
├── projects/        # Go, Java, .NET, Blood, Python and Node.js projects
├── chart-overrides/ # Helm values per cluster and profile
├── docs/            # Hugo docs site
├── artifacts/       # Build outputs (generated)
├── version.yaml     # The repository's version
├── taskfile.yml     # Build tasks (generated, then yours to extend)
└── .github/
    └── workflows/   # CI workflows (generated)
```

A repository that uses other names for `helm-charts/`, `images/` or `projects/` lists
them in [`.golem.yaml`](../../configuration/golem-yaml/).

Only the directories you need have to exist. What lands in `artifacts/` is listed
under [Artifacts](../../ci-cd/#artifacts).

{{< alert context="warning" >}}
Before 1.2.0 the first two directories were called `charts/` and `containers/`.
Golem now ignores those names without an error, so rename them when you update.
{{< /alert >}}

## What Golem detects

| Path | Detected as | What Golem does with it |
|------|-------------|-------------------------|
| `helm-charts/<name>/` | Helm chart | Lint, validate, package, deploy |
| `images/<path>/Dockerfile` | Container image named `<path>` | Build, scan, push |
| `projects/<name>/` | Project, by the files below | Build and test in that language's build image |
| `docs/` | Hugo docs site | Build on pull requests, deploy to GitHub Pages |

The language of a project comes from the first of these that is found in its
directory:

| File | Language |
|------|----------|
| `go.mod` | Go |
| `pom.xml` | Java (Maven) |
| `*.sln` or `*.csproj` (a `*.csproj` may be in a subdirectory) | .NET, which [needs a `.sln` to build](../../languages/dotnet/#what-your-project-needs) |
| `package.blood` or `workspace.blood` | [Blood](../../languages/blood/) (pre-alpha) |
| `pyproject.toml` or `requirements.txt` | Python |
| `pnpm-lock.yaml` or `package.json` | Node.js (pnpm) |

Being detected is not always enough to build. A `*.csproj` marks a project as .NET, but
`gol build dotnet` also needs a `.sln` in the project directory itself and a
`build-config.yaml`.

[Languages](../../languages/) has a page for each, with what the project needs.

## Rules worth knowing

- **Images can be nested.** `images/team/base/go/Dockerfile` builds the image
  `team/base/go`. See
  [Container image builds](../../contributing/development/#container-image-builds).
- **Images can depend on projects.** A `LABEL golem.depends-on="api"` in the
  Dockerfile copies the output of `projects/api` into the build context first.
  See [Artifact staging](../../contributing/development/#artifact-staging).
- **Names are checked.** Project and image directory names may hold letters,
  digits, `-`, `_` and `.`. See
  [Project directory names](../../cli-reference/generate/#project-directory-names).
- **Chart values live outside the charts.** See
  [Helm test profiles](../../guides/helm-test-profiles/) for `chart-overrides/`.
- **You can take over any generated step.** See
  [`gol eject`](../../cli-reference/eject/).
