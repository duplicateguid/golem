# Copilot Instructions

## Planning Requirements

Every plan must include the following considerations:

### Documentation
- Identify any documentation (READMEs, doc files, inline godoc, etc.) that is affected by the proposed changes and include a todo to update it.

### Testing
- Include a todo for creating or updating unit tests for every new or modified function.
- Use parameterized (table-driven) tests whenever multiple inputs or scenarios are being validated to avoid duplicating test logic.
- **CI filesystem safety:** Tests run inside a read-only Docker container at `/app/`. Never rely on the working directory being writable. Any test that creates files or directories (artifact dirs, build output, temp configs) must use `t.TempDir()` for all paths — including fields like `ArtifactDir` that default to CWD-relative paths when left empty. A test that passes locally but writes outside the temp dir will fail in CI with "permission denied".
- **Ambient environment safety:** Tests also run inside a *cross-compiling* build container, which sets variables such as `GOOS`, `GOARCH` and `CGO_ENABLED`. Code that builds a command environment layers its own values on top of `os.Environ()`, so an ambient value can legitimately appear alongside the intended one. Never assert that an environment entry is **absent**; assert the **effective** value instead (the last assignment wins). An absence assertion passes on a developer machine and fails in CI.

### Code Quality
- Keep the cognitive complexity of any implemented function under 15. If a function would exceed this threshold, break it into smaller, well-named helper functions.
- All return values must be handled. For intentionally discarded values (e.g. `fmt.Fprintf` to stderr), use the blank identifier explicitly: `_, _ = fmt.Fprintf(...)`.
- `switch` statements on typed constants (especially `iota` enums) must be exhaustive — include a case for every constant, even if the handler is a no-op comment. This prevents GoLand/SonarQube "missing case" warnings.
- After a nil-guard `if err == nil { t.Error/t.Fatal }`, always use `t.Fatal` (not `t.Error`) or add an explicit `return` so that subsequent lines cannot dereference the nil value. GoLand flags this as "potential nil dereference".

### Execution Strategy
- When the plan contains independent tasks, instruct the use of a fleet of parallel sub-agents to execute them concurrently rather than sequentially.

## Validation

Any change that will result in a PR **must** be validated locally by running both of these, in order, from the repository root:

1. `task build-cli` — builds the CLI with the pinned bootstrap compiler on the host Go toolchain (`--local --skip-validation`), so it runs no tests. The result is `artifacts/projects/golem/gol`; nothing is installed.
2. `task integration:local` — runs **all** integration tests locally against `artifacts/projects/golem/gol`, the binary produced in step 1.

Both must exit 0 before the PR is opened or updated.

- **Do not use `task dev` to validate.** `dev` is `build-cli` + `replace-cli`, and `replace-cli` overwrites `/usr/bin/gol`, a name shared by every worktree on the machine. Validating with it replaces the binary underneath any other session mid-run. `task integration:local` has never read the installed binary — it runs the worktree artifact — so installing buys validation nothing and costs every neighbouring session its footing. Use `task dev` when you want your local build on your PATH, not when you want a result.
- **Do not substitute raw toolchain commands.** `go build ./...`, `go test ./...`, `go vet ./...` and similar are *not* an acceptable substitute. They skip what the tasks set up (the pinned bootstrap compiler, the built binary and the pinned build image for the container tiers), so a pass does not show that the tasks pass. Use raw `go` commands only for fast inner-loop iteration while working; they never count as validation.
- **PR descriptions must cite only these two commands** in their Testing section. Never list raw `go` invocations, ad-hoc scripts, or one-off manual commands in a PR description.

### Claiming a commit was validated

Two exit codes do not identify the binary they were produced from. **Before writing "validated at `<sha>`" anywhere — a PR description, a report, a comment — run `task verify-artifact`.** It fails unless `artifacts/projects/golem/gol` carries the version stamp of the current `HEAD` and the working tree is clean. A stale artifact and a dirty tree both produce a green `task build-cli` and a green `task integration:local`; only this check distinguishes them.

### The bootstrap compiler

The CLI compiles itself, so `task build-cli` needs an existing `gol`. It uses a **designated compiler** at `$GOLEM_BOOTSTRAP` (default `${XDG_DATA_HOME:-~/.local/share}/golem/bootstrap/gol`), never PATH. If it is missing the build fails and tells you to run `task bootstrap`, which downloads the pinned release or, when none is published, builds this checkout with the mise-pinned Go, and installs it under `$HOME` — no sudo, and `/usr/bin/gol` is never touched. Do not "fix" a bootstrap failure by putting some other binary on PATH; there is no PATH fallback on purpose.

`.github/scripts/assert-bootstrap-compiler.sh` enforces this and takes a **mandatory** mode. `--released` (used only by `build-cli`, which is self-hosting) requires a bare `x.y.z`. `--designated` (used by the `build-golem-*` plugin tasks) requires only that the compiler is an explicitly named path that runs and identifies itself — those tasks compile a plugin, not the CLI, and CI deliberately builds them with the golem from the commit under test. The distinction is by task kind, never by environment; if you add a build task that runs `{{.GOLEM_BOOTSTRAP}}`, give it one of the two deps or a test will fail.


## Agent skills

### Issue tracker

Issues are tracked in GitHub Issues on duplicateguid/golem. See `docs/agents/issue-tracker.md`.

### Triage labels

Default label vocabulary (labels match canonical role names). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout; ADRs live at `docs/content/docs/contributing/adrs/`. See `docs/agents/domain.md`.
