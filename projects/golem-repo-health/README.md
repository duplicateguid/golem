# golem-repo-health

A **taskfile-based** Golem plugin that runs repository hygiene and health checks.

This plugin demonstrates that Golem plugins don't need compiled code — a shell
wrapper + Taskfile is all you need.

## Structure

```
golem-repo-health/
├── plugin.yaml              # Golem plugin manifest
├── Taskfile.yml             # Check tasks: what to inspect and what to print
├── lib/
│   ├── record.sh            # Records one check's verdict; decides its exit status
│   └── summary.sh           # Totals the verdicts; decides the run's exit status
├── bin/
│   └── golem-repo-health   # Thin bash wrapper → task
└── README.md
```

The decision logic lives in `lib/`, not in the Taskfile bodies, because the
integration suite's container has no `task` — logic left in a Taskfile command
block cannot be executed by any test, which is how a summary that counted
failures and then exited 0 survived. Keep new verdict and exit-status logic in
`lib/`.

## Installation

```bash
# From a local checkout — copies the whole plugin directory, including lib/
gol plugin install ./projects/golem-repo-health

# From a git repo
gol plugin install myorg/golem-repo-health
```

Prefer `gol plugin install` over copying files by hand. Golem reads plugins
from `<config-dir>/plugins`, resolved by `config.PluginDir()`. `--config <dir>`
overrides `GOLEM_CONFIG_DIR`; otherwise Linux uses `$XDG_CONFIG_HOME/golem`
(default `~/.config/golem`), while other platforms use `~/.golem`. Copying into
a different directory leaves the plugin undiscovered. A hand-copy must also
carry `lib/`, which holds the check logic that decides exit status.

## Usage

The manifest declares `parent: validate`, so every command is under
`gol validate`.

```bash
gol validate repo-health              # Run all checks with summary
gol validate repo-health secrets      # Scan for hardcoded secrets & private keys
gol validate repo-health yaml         # Validate YAML files (via yq)
gol validate repo-health large-files  # Find large tracked files
gol validate repo-health todos        # Report TODO/FIXME/HACK comments
gol validate repo-health gitignore    # Check .gitignore coverage
gol validate repo-health go           # Run go vet across modules
gol validate repo-health mod-tidy     # Check if go.mod needs tidying
gol validate repo-health docker       # Lint Dockerfiles
```

## Exit Status

The plugin exits non-zero when a check records a `FAIL`, so it is usable as a
CI gate. Warnings are not fatal — `gitignore` and its siblings warn on healthy
repositories.

Invoked as `all`, the summary owns the exit status: every check runs, and the
run fails at the end naming the checks that failed. Invoked as a single check,
that check owns its own exit status.

## Adding Your Own Checks

Edit `Taskfile.yml` to add new tasks. Each task is a check:

```yaml
tasks:
  my-check:
    desc: My custom check
    cmds:
      - |
        echo "Running my check..."
        # Record the verdict through lib/record.sh. It appends to the results
        # file during an `all` run, and exits 1 on a FAIL when the check was
        # invoked on its own — which is the only way a standalone check can
        # report failure to its caller. Do not append to RESULTS_FILE inline:
        # that records a verdict and always returns 0, which is what made this
        # plugin unable to fail a pipeline.
        sh '{{.TASKFILE_DIR}}/lib/record.sh' PASS my-check "{{.RESULTS_FILE}}"
```

Then add it to the `all` task's command list.

## Exit Codes

CI can distinguish why a run failed, rather than only that it did:

| Code | Meaning |
|------|---------|
| `0` | Every check passed |
| `1` | A check failed |
| `2` | Usage error — an unknown flag. This plugin takes no flags. |
| `3` | Unknown subcommand — no such check |

`1` and `3` are translated from go-task's `201` and `200`, which it substitutes
for the wrapper's own status. `gol` relays whichever code the plugin
returns, so these are what a caller observes.
