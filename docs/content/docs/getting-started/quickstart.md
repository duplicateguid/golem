+++
title = "Quickstart"
description = "From an empty folder to a running container: a small Go project, its image and one build command."
icon = "speed"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 120
+++

You start with an empty folder and end with a container that runs your own program. Golem builds both the
program and its image, with one command.

The example is a small Go program called `greeter`. You do not need Go: Golem compiles it in a container.
The commands are for a Linux shell, and every output shown is from a real run. `...` marks lines left out. Every
`gol` command also starts with the version of Golem, which is not shown here.

## Before you start

Do [Installation](../installation/) first. It gives you `gol`, the tools it needs and two plugins: `tools`, which
installs those tools, and `semver`, which works out versions. This must report no missing tool or plugin:

```bash
gol preflight
```

Docker must be running.

## Step 1: Create the repository

```bash
mkdir greeter && cd greeter
git init
mkdir -p projects/greeter
```

Golem finds what to build by where it is. Each folder in `projects/` is a project, so this one is named `greeter`.

Create these three files.

`version.yaml`, the version of everything in the repository. Golem does not create this file, and it cannot build
without it:

```yaml
major: 0
minor: 1
patch: 0
name: dev
```

`projects/greeter/go.mod`:

```
module example.com/greeter

go 1.26
```

`projects/greeter/main.go`:

```go
package main

import "fmt"

func main() {
	fmt.Println("hello from greeter")
}
```

## Step 2: Generate the build files

```console
$ gol generate taskfile
  Creating new taskfile.yml
  ✓ Added tasks to taskfile.yml: [default build-greeter build-projects clean-project clean-projects]
$ gol generate gitignore
  ✓ Added to .gitignore: [artifacts/ logs/ docs/public/ docs/resources/_gen/ docs/.hugo_build.lock docs/go.sum]
```

`taskfile.yml` holds the build steps, one task per project. `.gitignore` keeps build output out of git. That is
all you need to build on your own machine.

Golem can write more, and until it has, most commands print a line like this one. You can ignore it:

```
⚠  10 golem-managed files have not been generated yet. Run `gol generate all` to create them.
```

{{% alert context="info" %}}
`gol generate all` would write 12 files here, among them a docs site you may not want.
[Choose what to generate](#choose-what-to-generate) lists them.
{{% /alert %}}

## Step 3: Commit, and check the version

The version includes the commit, so make one first:

```console
$ git add -A
$ git commit -m "Add the greeter project"
$ gol repo-version
0.1.0-dev.1.hdfc9338
```

That is the version from `version.yaml`, the number of commits and the commit's hash, so yours ends differently.
[Versioning](../../configuration/versioning/) explains it, and how to make a release.

## Step 4: Build the project

```console
$ gol build
Building projects...
task: [build-greeter] gol build go greeter
Detected project type: executable (found package main in main.go)
Building Go project greeter (executable) with version 0.1.0-dev.1.hdfc9338
...
Go build complete
Build complete
```

The first build downloads Golem's Go build image, about 770 MB. The result is in `artifacts/projects/greeter/`:

```console
$ ls artifacts/projects/greeter
greeter  greeter.exe  test-results
$ ./artifacts/projects/greeter/greeter
hello from greeter
```

## Step 5: Add an image

Each folder in `images/` with a `Dockerfile` is an image:

```bash
mkdir -p images/greeter
```

Create `images/greeter/Dockerfile`:

```dockerfile
FROM gcr.io/distroless/static-debian12:nonroot
COPY artifacts/greeter/greeter /usr/local/bin/greeter
ENTRYPOINT ["/usr/local/bin/greeter"]
```

`COPY` can only read files inside `images/greeter/`, but the program is in `artifacts/projects/greeter/`. A task has
to copy it over before the image is built. Create a file for that task:

```console
$ gol eject task stage-artifacts
Ejected stage-artifacts → golem-tasks.yaml
  stage-artifacts  seeded
  include "golem-tasks.yaml" wired into the root taskfile
...
```

`golem-tasks.yaml` is yours: Golem runs the tasks in it and never changes them. Replace its content with:

```yaml
version: "3"
tasks:
  stage-artifacts:
    desc: Stage artifacts into container build contexts
    deps:
      - stage-artifacts-greeter

  stage-artifacts-greeter:
    desc: Stage the greeter binary for the greeter image
    cmds:
      - mkdir -p images/greeter/artifacts/greeter
      - cp artifacts/projects/greeter/greeter images/greeter/artifacts/greeter/
```

[Put a project into an image](../../guides/project-into-image/) shows the same step for a repository of your own.

## Step 6: Build everything and run it

```console
$ git add -A
$ git commit -m "Add the greeter image"
$ gol build
Building projects...
...
Staging artifacts into container build contexts...
task: [stage-artifacts-greeter] mkdir -p images/greeter/artifacts/greeter
task: [stage-artifacts-greeter] cp artifacts/projects/greeter/greeter images/greeter/artifacts/greeter/
Building container images with version 0.1.0-dev.2.h2392391...
...
All 1 images built successfully (1.997s)
Build complete
```

The image is tagged with the version. A build that is not a release is also tagged `latest-dev`:

```console
$ docker run --rm greeter:latest-dev
hello from greeter
```

Your program now runs in a container. `git status` is clean, because `.gitignore` covers the copied program too.

## Choose what to generate

`gol generate all` writes everything that fits the repository. Each part also has its own command:

| Command | Writes | When you want it |
|---|---|---|
| `gol generate taskfile` | `taskfile.yml` | Always |
| `gol generate gitignore` | Entries in `.gitignore` | Always |
| `gol generate ci` | `.github/workflows/ci.yaml` | You build on GitHub Actions |
| `gol generate docs` | A Hugo site in `docs/`, and `mise.toml` with the tools to build it | You want a docs site |
| `gol generate docs-workflow` | `.github/workflows/documentation.yaml` | You publish that site to GitHub Pages |

To choose from a menu, run `gol generate` with nothing after it. Its **Local Dev Only** choice writes the same two
files as step 2. The [`gol generate` reference](../../cli-reference/generate/) has the rest, including what happens to
files you already have.

## What goes wrong

| You see | Cause and fix |
|---|---|
| `Not a golem-managed repository (version.yaml not found)`, or `open version.yaml: no such file or directory` | There is no `version.yaml` in the folder you are in. Run `gol` from the top folder of the repository, and create the file as in step 1. `gol generate all`, which the first message suggests, does not create it |
| `the semver plugin is not installed` | Run `gol plugin install semver` |
| A version that ends in `hunknown` | The repository has no commit yet. Make one |
| `no such file or directory` at the `COPY` step | The program was not copied. Compare `golem-tasks.yaml` with step 5 |

For anything else, see [Troubleshooting](../../troubleshooting/).

## Next

- [Languages](../../languages/): build something other than Go
- [Repository layout](../repository-layout/): use Golem in a repository you already have
- [Guides](../../guides/): how to get a task done, step by step
- [CI/CD](../../ci-cd/): run the same build on GitHub Actions
