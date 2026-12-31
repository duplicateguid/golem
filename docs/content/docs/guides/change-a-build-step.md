+++
title = "Change a Build Step"
description = "Change how one project is built, or replace a step of gol build, without losing the change on the next update."
icon = "tune"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 130
+++

You end up with your own version of a build step, in `golem-tasks.yaml`, that `gol build` runs in place of
Golem's and that no Golem command overwrites.

If a flag does what you want, use the flag instead: each [language page](../../languages/) lists them.

## What you need

- A repository with a `taskfile.yml` from `gol generate`.
- A little [Task](https://taskfile.dev/) syntax. A step is a Task task.

## Which step to change

`gol build --plan` lists the steps in order, without running them. `built-in` means Golem's own code
runs, `task` means a task in the named file does:

```console
$ gol build --plan
Plan for: gol build
  1. Validate charts  skipped    (helm-charts/ is empty or absent)
  2. Build projects   task       → task build-projects  (from taskfile.yml)
  3. Build api        task       → task build-api  (from taskfile.yml)
  4. Generate SBOM    skipped    (--generate-sbom not set)
  5. Build charts     skipped    (helm-charts/ is empty or absent)
  6. Stage artifacts  task       → task stage-artifacts  (from golem-tasks.yaml)
  7. Stage api        task       → task stage-artifacts-api  (from golem-tasks.yaml)
  8. Build images     built-in   → builder.BuildAll
```

For a step that is a task, follow the next section. For a built-in one, go to
[Replace a built-in step](#replace-a-built-in-step).

## Change how a project is built

The example ships a configuration file next to the `api` binary.

1. **Take over the task.** `gol eject task` without a name lists the ones you can take:

   ```console
   $ gol eject task build-api
   Ejected build-api → golem-tasks.yaml
     build-api  moved
   ```

   The task moves from `taskfile.yml` to `golem-tasks.yaml`.

2. **Edit it** in `golem-tasks.yaml`. Here the last line is new:

   ```yaml
   build-api:
     # Managed by golem — builds with `gol build go`. Customize if needed.
     desc: "Build api project"
     cmds:
       - task: clean-project
         vars:
           PROJECT_NAME: api
       - cmd: gol build go api {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}
       - cmd: cp projects/api/config.yaml artifacts/projects/api/
   ```

   Commands before the `gol build go` line run before the build, but `clean-project` empties
   `artifacts/projects/api/` first.

3. **Commit both files**, `taskfile.yml` and `golem-tasks.yaml`.

CI runs `gol build projects`, so it runs your version too.

## Replace a built-in step

`gol eject` cannot take these over, because there is no task to move. Define a task with
[the step's name](../../cli-reference/build/#ejectable-steps) instead, in `golem-tasks.yaml` or
`taskfile.yml`. This one tries out the image after building it:

```yaml
build-images:
  desc: Build the images, then try the api image
  cmds:
    - gol build images {{.GENERATE_SBOM_ARG}}
    - docker run --rm api:latest-dev
```

```console
$ gol build
...
task: [build-images] gol build images
...
task: [build-images] docker run --rm api:latest-dev
hello from api
```

{{< alert context="warning" >}}
Only the full `gol build` runs a `build-images` or `build-charts` task. `gol build images` and
`gol build charts` always run Golem's own step, and those are what the generated CI calls. To run
something after the images in CI, name a task in the `post-build-images-task`
[input](../../ci-cd/reusable-workflows/#the-workflows).
{{< /alert >}}

## Check it

```console
$ gol build projects --plan
Plan for: gol build (build-projects, build-api)
  1. Build projects  task       → task build-projects  (from taskfile.yml)
  2. Build api       task       → task build-api  (from golem-tasks.yaml)
$ gol build projects api
...
task: [build-api] cp projects/api/config.yaml artifacts/projects/api/
$ ls artifacts/projects/api
api  api.exe  config.yaml  test-results
```

## Go back to Golem's version

Delete the task from `golem-tasks.yaml` and run `gol generate taskfile`, which puts the original back:

```console
$ gol generate taskfile
...
  ✓ Added tasks to taskfile.yml: [build-api]
```

For a built-in step, deleting your task is enough.

## What goes wrong

| You see | Cause and fix |
|---|---|
| `unknown task step "build-images"` | It is a built-in step. [Define the task yourself](#replace-a-built-in-step) |
| `unknown command "build-api" for "gol"` | `gol eject` suggests ``run `gol build-api` ``, which does not exist. Use `gol build projects api` |
| `Found multiple tasks (...)` | The task is in both `taskfile.yml` and `golem-tasks.yaml`. Delete one |
| Your change to a task in `taskfile.yml` is reported by `gol update workspace` | You edited it between Golem's markers without taking it over. [What happens to such edits](../../cli-reference/update/#what-happens-to-your-edits-inside-golemgenerated-markers) |

## Reference

- [`gol eject`](../../cli-reference/eject/), also for changing the
  [workflow files](../../cli-reference/eject/#eject-workflow--in-place-golemkeep-marker)
- [`gol build --plan`](../../cli-reference/build/#previewing-the-build-pipeline)
- [Put a project into an image](../project-into-image/), for the staging steps
