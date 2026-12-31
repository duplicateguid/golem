+++
title = "pnpm"
description = "Script names, coverage staging, the pnpm version and workspaces."
icon = "javascript"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 160
+++

Build and validate a pnpm/Node.js frontend project. By default the build runs
inside the build image
`ghcr.io/duplicateguid/golem/build-pnpm:1-latest`, matching CI behaviour.
Use `--local` to run pnpm on the host via `mise exec` instead — useful for
inner-loop development where re-pulling the image would be slow.

## What the build does

The build pipeline runs these steps in order (lint and test can be skipped with
`--skip-lint` / `--skip-validation`, and a missing lint script is skipped
automatically):

1. `pnpm install` (frozen lockfile by default — see `--no-frozen-lockfile`)
2. `pnpm run <lint-script>` *(skipped automatically when the named script is absent in `package.json`, e.g. a project that has none; also skipped with `--skip-lint`)*
3. `pnpm run <build-script>`
4. `pnpm run <test-script>` (whatever `--test-script` points to; expected to emit `coverage/lcov.info` for coverage staging, e.g. via vitest, Jest, or nyc)

## Coverage staging

After the test step, if the test script wrote
`coverage/lcov.info` it is copied into
`artifacts/projects/<name>/test-results/lcov.info`. When the project directory
is a direct child of a `projects/` directory, every relative `SF:` line in the
lcov report is rewritten from a project-directory-relative path to the
repo-root-relative `projects/<name>/...` so that a coverage tool reading the
report from the repository root can correlate it with the source files across
the whole monorepo. Projects in
other layouts, and absolute or already-prefixed `SF:` paths, are left as-is.

## Output

`gol build pnpm` does not stage
the compiled frontend bundle (e.g. `dist/`). The deployable static bundle ships
inside each service's own Dockerfile (typically a multi-stage build that copies
the compiled output into a hardened runtime image). This keeps the build
artifact in the same security context as its runtime and avoids copying built
assets across Docker build contexts. Golem does, however, copy the project's
own `artifacts/` directory into `artifacts/projects/<name>/` if the build
writes one, alongside the staged coverage report.

## pnpm version

The image carries one pinned pnpm (major 11). A `packageManager` entry in `package.json` makes pnpm download and run that version instead. pnpm 11 also fails an install when a dependency has a build script the project has not approved (`ERR_PNPM_IGNORED_BUILDS`); approve it with `pnpm approve-builds` and commit the result. See [`images/build-pnpm`](https://github.com/duplicateguid/golem/blob/main/images/build-pnpm/README.md).

## pnpm workspaces

Golem does not do any workspace filtering: it always
runs plain `pnpm install` and `pnpm run <script>` in the target project
directory. If your project is a package inside a pnpm workspace whose
`pnpm-lock.yaml` lives at the workspace root rather than the project root, run
with `--no-frozen-lockfile` (a frozen install requires the lockfile in the
project directory). Standalone projects with a committed project-level
`pnpm-lock.yaml` build with the frozen default.

## Pass-through arguments and `--env`

Everything after a trailing `--` is forwarded
verbatim to the **build script only**, appended as `pnpm run <build-script> --
<args...>` (the pnpm-idiomatic way to pass arguments to a script). The install,
lint, and test steps never receive these arguments, because pnpm's container
invocation ends `--entrypoint sh <image> -c <sequence>` and the pass-through
args are injected inside the shell sequence at the build step only. `--env
KEY=VALUE` (repeatable) adds an environment variable to the build, appended
after Golem's own `-e` flags so an explicit override wins. Repeat the flag for
each variable — it is not comma-separated. A bare `--env KEY` (no `=`) inherits
`KEY` from the host environment.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the pnpm project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | `ghcr.io/duplicateguid/golem/build-pnpm:1-latest` | Docker image for container builds. Prefix with `localhost/` for local images (e.g. `localhost/build-pnpm:dev`) |
| `--local` | bool | `false` | Run pnpm on the host via `mise exec` instead of in a container |
| `--skip-lint` | bool | `false` | Run install, build, and tests but skip the lint step |
| `--lint-script` | string | `lint` | `package.json` script name for linting |
| `--build-script` | string | `build` | `package.json` script name for the build |
| `--test-script` | string | `test:coverage` | `package.json` script name for tests (must produce `coverage/lcov.info`) |
| `--store-dir` | string | `.pnpm-store` | pnpm content-addressable store path |
| `--no-frozen-lockfile` | bool | `false` | Disable `--frozen-lockfile` on `pnpm install`. By default a frozen lockfile is required; pass this flag to allow an out-of-date lockfile |
| `--pull-policy` / `--pull` | string | `always` | Docker pull policy for the build image (`always`, `missing`, `never`) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips the `lint` and
`test` steps; only `pnpm install` and `pnpm run <build-script>` run.

## Examples

```bash
# Build a standalone frontend project
gol build pnpm web-app

# Build a package inside a pnpm workspace whose lockfile lives at the
# workspace root (no lint script - golem skips the lint step automatically)
gol build pnpm admin-ui --no-frozen-lockfile

# Build with the host pnpm (requires mise, faster for inner-loop development)
gol build pnpm web-app --local

# Use a locally tagged image during hardened-image development
gol build pnpm web-app --build-image localhost/build-pnpm:dev --pull never

# Skip only the lint step (install + build + test still run)
gol build pnpm web-app --skip-lint

# Allow an out-of-date lockfile (e.g. for a quick local smoke test)
gol build pnpm web-app --no-frozen-lockfile

# Override default script names (e.g. project uses "check" for lint and "test" for tests)
gol build pnpm web-app --lint-script check --test-script test

# Forward arguments to the build script only
gol build pnpm web -- --mode production

# Forward an environment variable to the build container
gol build pnpm web-app --env NODE_OPTIONS=--max-old-space-size=4096
```

### Build a pnpm Project with Pass-Through Arguments

```bash
gol build pnpm web -- --mode production
```
