+++
title = "Put a Project into an Image"
description = "Copy what a project builds into a container image, and keep the copy out of git."
icon = "deployed_code"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 110
+++

You end up with an image that holds what one of your projects builds, made by `gol build`, and with
the copied files ignored by git.

Docker can only copy files from the image's own folder, but a project's output is in
`artifacts/projects/<name>/`. A task copies it over before the image is built. Golem calls this
staging. This guide has you write that task yourself, because
[the ones Golem generates](../../cli-reference/build/#artifact-staging) can lose a step later.

## What you need

- A repository with a `taskfile.yml` and the `.gitignore` entries that `gol generate` writes. If you
  have neither, run `gol generate taskfile` and `gol generate gitignore`.
- A project that builds. The example is a Go project, `projects/api`, whose output is
  `artifacts/projects/api/api`. The [language pages](../../languages/) say what each language writes.

## Steps

1. **Write the Dockerfile**, `images/api/Dockerfile`. The `COPY` source is relative to `images/api/`,
   and step 3 puts the file there:

   ```dockerfile
   FROM gcr.io/distroless/static-debian12:nonroot
   LABEL golem.depends-on="api"
   COPY artifacts/api/api /usr/local/bin/api
   ENTRYPOINT ["/usr/local/bin/api"]
   ```

   The label records which projects the image needs. It does not copy anything.

2. **Take over the staging task**, so that Golem never rewrites it:

   ```console
   $ gol eject task stage-artifacts
   Ejected stage-artifacts → golem-tasks.yaml
     stage-artifacts  moved
     include "golem-tasks.yaml" wired into the root taskfile
   ```

   It says `seeded` instead of `moved` when your taskfile had no such task. The rest is the same.

3. **Say what to copy.** In `golem-tasks.yaml`, make `stage-artifacts` depend on one task per image,
   and add that task:

   ```yaml
   version: "3"
   tasks:
     stage-artifacts:
       desc: Stage artifacts into container build contexts
       deps:
         - stage-artifacts-api

     stage-artifacts-api:
       desc: Stage the api binary for the api image
       cmds:
         - mkdir -p images/api/artifacts/api
         - cp artifacts/projects/api/api images/api/artifacts/api/
   ```

   You need both. `gol build` and `gol build images` run `stage-artifacts`; `gol build images api`
   runs only `stage-artifacts-api`. For the image `team/web` the task is `stage-artifacts-team-web`.

   If `taskfile.yml` already has a `stage-artifacts-api` task, edit it there or delete it. The same
   task in both files is an error.

4. **Build the project, then the image:**

   ```console
   $ gol build projects api
   $ gol build images
   Staging artifacts into container build contexts...
   task: [stage-artifacts-api] mkdir -p images/api/artifacts/api
   task: [stage-artifacts-api] cp artifacts/projects/api/api images/api/artifacts/api/
   Building container images with version 1.0.0-dev.1.h00f0fc8
   ...
   All 1 images built successfully (496ms)
   ```

   `gol build` does both, in that order.

## Check it

Run the image. A build that is not a release is also tagged `latest-dev`:

```console
$ docker run --rm api:latest-dev
hello from api
```

Then look at `git status`. It lists `golem-tasks.yaml`, which you commit, and nothing under
`images/api/artifacts/`. The `artifacts/` line that `gol generate gitignore` writes matches a folder of
that name anywhere in the repository. If you stage to another place, such as `images/api/api`, add
that path to `.gitignore` yourself, or `git add -A` commits the binary.

## What goes wrong

| You see | Cause and fix |
|---|---|
| `cp: cannot stat 'artifacts/projects/api/api'` | The project is not built. Run `gol build projects api`, or `gol build` |
| `"/artifacts/api/api": no such file or directory` at the `COPY` step | The file was not staged there. Compare the `COPY` source with the `cp` target, which is `images/api/` plus that source |
| `gol build images api` works, `gol build images` does not | `stage-artifacts` does not list `stage-artifacts-api` under `deps` |
| `Found multiple tasks (stage-artifacts-api)` | The task is in both `taskfile.yml` and `golem-tasks.yaml`. Delete one |
| `No stage-artifacts-api task defined in this repository; skipping artifact staging.` | The task name does not match the image. Slashes in the image name become dashes |

## Reference

- [Artifact staging](../../cli-reference/build/#artifact-staging): the tasks, what Golem generates, and
  what the label does
- [`gol build images`](../../cli-reference/build/#gol-build-images-name)
- [`gol eject task`](../../cli-reference/eject/#eject-task--override-file--flatten-include)
