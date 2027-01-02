# Golem

`gol` is a convention-based build orchestrator written in Go. The CLI is in `projects/golem/`, its docs site in `docs/`.
For setup, project structure and all tasks, see the
[development guide](docs/content/docs/contributing/development/_index.md).

## Validation

Before you open or update a pull request, run these in order from the repository root. All must exit 0, except as described
under [When a check already fails](#when-a-check-already-fails):

1. `task build-cli`: builds `artifacts/projects/golem/gol`. It runs no tests.
2. `(cd projects/golem && go test ./...)`: the unit tests. No task runs only these.
3. `task integration:local`: the integration and golden tests, run on the host (Linux) against the binary from step 1.
   On other platforms use `task integration:run`, which runs them in a container.

- Cite only these commands in the Testing section of a pull request. Other raw `go` commands, such as `go build ./...`,
  are for iteration and do not replace a step. The commands under "When a check already fails" may be cited too.
- Do not validate with `task dev` or `task replace-cli`. They overwrite the `gol` on your PATH, which every worktree on
  the machine shares.
- Before you write "validated at `<sha>`" anywhere, run `task verify-artifact`. It fails unless the binary was built
  from the current `HEAD` and the working tree is clean.

### When a check already fails

- Run the failing test on an unmodified checkout of the base branch. If it fails there too, name it in the Testing
  section and continue. If it passes there, fix it.
- Your own Golem or Git configuration can make unit tests fail. Run them again with an empty home directory:
  `(cd projects/golem && env -u XDG_CONFIG_HOME GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" HOME="$(mktemp -d)" go test ./...)`
- `task integration:local` stops before the golden tests when an integration test fails. Run them directly:
  `(cd projects/golem && GOLEM_BIN="$PWD/../../artifacts/projects/golem/gol" go test -count=1 -tags=golden ./tests/golden/...)`

## Bootstrap compiler

`task build-cli` compiles the CLI with the `gol` at `$GOLEM_BOOTSTRAP`, never the one on PATH. If it is missing, run
`task bootstrap`. Do not work around a bootstrap failure by putting another binary on PATH.

A new task that runs `{{.GOLEM_BOOTSTRAP}}` needs `assert-bootstrap-released` (builds the CLI) or
`assert-bootstrap-designated` (builds a plugin) in its `deps`.

## Code

- Keep the cognitive complexity of a function under 15.
- Handle every return value. Discard one explicitly: `_, _ = fmt.Fprintf(...)`.
- A `switch` on a typed constant has a case for every constant, even if the case does nothing.
- Never hard-code the configuration directory. Use `config.ConfigDir()` or `config.ConfigFilePath()`.
- Golem must work for a non-root user. A step that needs root, such as writing to `/etc/docker/certs.d`, warns instead
  of aborting the command.
- Update the docs, READMEs and godoc that a change affects.

## Tests

- Add or update unit tests for every function you add or change. Use table-driven tests for multiple inputs.
- Create files only under `t.TempDir()`. Set fields such as `ArtifactDir` explicitly: left empty, they default to a path
  relative to the working directory.
- Do not assert that an environment variable is absent. CI runs the tests in a build container that can set `GOOS`,
  `GOARCH` and `CGO_ENABLED`. Assert the effective value: the last assignment wins.
- After `if err == nil`, use `t.Fatal`, not `t.Error`, when later lines use `err`.

## Read when relevant

- Before changing the architecture: [docs/agents/domain.md](docs/agents/domain.md), on finding and citing ADRs.
- Before editing the docs site: [docs/README.md](docs/README.md). A local build changes `docs/go.mod`; do not commit that.
- Working with GitHub issues: [docs/agents/issue-tracker.md](docs/agents/issue-tracker.md).
- Triaging issues: [docs/agents/triage-labels.md](docs/agents/triage-labels.md).
