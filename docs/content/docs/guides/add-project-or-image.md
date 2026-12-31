+++
title = "Add a Project or Image"
description = "Add a project or a container image to a repository that already has a taskfile."
icon = "add_box"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 120
+++

You end up with a new project or image that `gol build` builds along with the others.

## What you need

- A repository that already has a `taskfile.yml` from `gol generate`.
- For a project, the files its language needs. See [Languages](../../languages/).

Commit your work first, so that `git diff` shows only what Golem changes.

## Add a project

The example adds a Go project `worker` to a repository that has `api`.

1. **Create the folder** `projects/worker/` with its source. Golem finds it from there, and you can
   build it by name at once:

   ```bash
   gol build projects worker
   ```

2. **Update the taskfile.** `gol build` without a name runs the `build-projects` task, which lists the
   projects one by one, so the new one has to be added:

   ```bash
   gol update workspace
   ```

   It shows one suggested change at a time. Press `→` until you reach `taskfile.yml`, `a` to accept it
   and `enter` to apply. Changes you did not accept, such as a docs site you do not want, are left out
   and offered again next time:

   ```console
   Applied 1 suggested change(s):
     • taskfile.yml
   8 suggested change(s) left as-is — re-run `gol update workspace` to review again.
   ```

   Do not use `gol generate taskfile` for this. It adds a `build-worker` task but leaves
   `build-projects` as it is, so `gol build` still skips the new project.

3. **Look at the change** with `git diff taskfile.yml`. There is a new `build-worker` task, and this:

   ```diff
        desc: Build all projects
        deps:
          - build-api
   +      - build-worker
   ```

If you have [taken over](../change-a-build-step/) `build-projects`, Golem leaves it alone: add the line
yourself, in `golem-tasks.yaml`.

{{< alert context="warning" >}}
If images in this repository use staging tasks that Golem generated, the same change can remove the
`deps` of `stage-artifacts`. Look for that in the diff, and prevent it by running
`gol eject task stage-artifacts` first. See
[Artifact staging](../../cli-reference/build/#artifact-staging).
{{< /alert >}}

## Add an image

1. **Create the folder** `images/web/` with a `Dockerfile` and the files it copies. The folder's path is
   the image's name.
2. **Build it:**

   ```console
   $ gol build images web
   Staging artifacts for web...
   No stage-artifacts-web task defined in this repository; skipping artifact staging.
   Building container image web with version 1.0.0-dev.2.h8c3f236
   ...
   Successfully tagged localhost/web:1.0.0-dev.2.h8c3f236
   ```

The taskfile needs no change, and `gol build` builds the image from now on. The message about staging is
no problem unless the image needs a project's output. If it does, follow
[Put a project into an image](../project-into-image/).

## Check it

```console
$ gol build projects
Building projects...
task: [build-worker] gol build go worker
task: [build-api] gol build go api
...
$ ls artifacts/projects
api  worker
```

Check the folder rather than `gol build --plan`. The plan lists a row for every project in `projects/`, even
one that your `build-projects` task leaves out.

CI needs no change: the generated `ci.yaml` looks at the repository on every run.

## What goes wrong

| You see | Cause and fix |
|---|---|
| `gol build` succeeds, but `artifacts/projects/worker` is missing | `build-projects` does not list `build-worker`. Run `gol update workspace` |
| `project directory "my api": a space cannot appear in a project name` | Rename the folder. See [the allowed names](../../cli-reference/generate/#project-directory-names) |
| `no recognized build language` | Golem does not know the project's language. See [what it detects](../../getting-started/repository-layout/#what-golem-detects) |

## Reference

- [Repository layout](../../getting-started/repository-layout/)
- [`gol update workspace`](../../cli-reference/update/#gol-update-workspace)
- [`gol generate`](../../cli-reference/generate/#per-generator-matrix): what each generator does to an existing
  file
