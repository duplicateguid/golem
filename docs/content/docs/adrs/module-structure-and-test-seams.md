+++
title = 'Internal Module Structure and Test Seams'
draft = false
icon = "description"
weight = 20
description = 'How the core wires command execution through an instance-scoped task runner and how tests replace dependencies.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["architecture", "dependency-injection", "testability"]
+++

## Context

Every pipeline command runs subprocesses, writes to a log and an output sink, and in `build`
runs image builds in parallel. The packages that run those subprocesses (`internal/builder`,
`internal/validate`) must not share mutable state between commands in one process, and tests
must be able to replace exactly one dependency without touching production call sites.

## Decision

### The task runner is an instance

Command execution goes through `taskrunner.TaskRunner`, an instance built with options
(`WithOutputSink`, `WithShowTaskOutput`). Its output sink is fixed at construction; a mutex guards
the pipeline sink and context. `internal/builder` and `internal/validate` each hold one
package-level `Runner`, which the running command sets.

- `PipelineController` exposes the pipeline state to the parallel image build
  (`internal/builder/parallel.go`).
- `CommandRunner` (`RunCmd(label, *exec.Cmd) error`) is the narrow interface that
  `internal/builder` and `internal/validate` depend on.

### One constructor wires the pipeline commands

For `build`, `deploy`, `validate` and `test`, `internal/cmdrunner` builds the per-command runner
(`New`) and wires it into the builder and validate package runners (`WireBuilderValidate`).
`cmdlog.WrapRunE` calls the wiring with the log writer before the command, and again with `nil`
after it. The second call resets the package runners to a literal `nil`, so no state leaks between
commands in one process and no typed-nil interface value is left behind. `publish` is the
exception: it has no command log, so it builds its own runner, without an output sink, and assigns
it to both packages.

### Verbose mode

Verbose mode is process-wide state, set once from the root flag and kept unexported behind
`taskrunner.SetVerbose` and `taskrunner.IsVerbose`.

### Command groups receive a `Deps` struct

A `cmd/<group>` package that needs helpers from the parent `cmd` package (version resolution,
verbose, the task runner and similar) receives them in a small `Deps` struct, so the group
packages do not import `cmd` and create a cycle.

### Test seams are function variables

Test seams are package-level function variables, such as `getwdFn`, `buildAllFn`,
`newTaskRunnerForCmd` and `configGetCluster`. A test swaps one and restores the original when it
ends, with `t.Cleanup` or with the typed `stubGuard` helper in the packages that define one.
`taskrunner.NewTestTaskRunner*` gives a runner that starts no subprocess.

### Configuration has no interface layer

`internal/config` is a package of functions over one loaded configuration. Tests isolate it by
pointing the config directory at a temporary directory (see
[Test Tiers and Isolation From the Machine](../test-tiers-and-isolation/)).

### Privilege escalation goes through one package

Commands that need root, such as a system-wide install during self-update, run through
`internal/sudoutil`. It runs them directly when already root or when sudo is opted out
(`--no-sudo`), and otherwise through `sudo`. A password prompt is possible only when stdin is a
terminal and the command was not given `--non-interactive`; in every other case it uses
`sudo -n`, which fails with instructions instead of waiting for input.

## Consequences

- Instance-scoped runner state makes concurrent image builds and test ordering safe.
- One constructor removes copied wiring from the pipeline commands.
- Function-variable seams keep production call sites unchanged while letting a test replace
  exactly one dependency.
- A seam that is not restored leaks into later tests, so every swap registers its restore.
- A package has only one seam per external call. A second alias for the same call silently falls
  through to the real configuration when a test stubs the first (the comment on
  `configGetCluster` in `cmd/deploy` records this).
