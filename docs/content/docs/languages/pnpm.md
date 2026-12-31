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

## What your project needs

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| `package.json`, in the project directory | Always | The build fails |
| `pnpm-lock.yaml`, in the project directory itself | Always, unless you pass `--no-frozen-lockfile` | The build fails |
| A `build` script, or another one named with `--build-script` | Always | The build fails |
| A `test:coverage` script, or another one named with `--test-script` | Always, unless you pass `--skip-validation` | The build fails |
| A `lint` script, or another one named with `--lint-script` | Never | The lint step is skipped |
| `coverage/lcov.info`, written by the test script | You want a coverage report | No report, and no error |
| Approval for the build scripts of dependencies | A dependency has one | The install fails (see [pnpm version](#pnpm-version)) |

A script that is present but empty counts as missing.

## A minimal project

```
version.yaml              # the repository's version
projects/web-app/
├── package.json
├── pnpm-lock.yaml        # written by `pnpm install`
├── src/greet.js
└── test/greet.test.js
```

`package.json`, using the test runner and coverage built into Node.js:

```json
{
  "name": "web-app",
  "private": true,
  "type": "module",
  "scripts": {
    "build": "mkdir -p dist && cp src/greet.js dist/",
    "test:coverage": "mkdir -p coverage && node --test --experimental-test-coverage --test-reporter=lcov --test-reporter-destination=coverage/lcov.info"
  }
}
```

`src/greet.js`:

```js
export const greet = (name) => `Hello, ${name}!`;
```

`test/greet.test.js`:

```js
import assert from "node:assert/strict";
import { test } from "node:test";
import { greet } from "../src/greet.js";

test("greet", () => assert.equal(greet("golem"), "Hello, golem!"));
```

Run `pnpm install` in the project directory, commit `pnpm-lock.yaml`, then run `gol build pnpm web-app` from the root of the repository.

## What the build does

The build pipeline runs these steps in order (lint and test can be skipped with
`--skip-lint` / `--skip-validation`, and a missing lint script is skipped
automatically):

1. `pnpm install` (frozen lockfile by default — see `--no-frozen-lockfile`)
2. `pnpm run <lint-script>` *(skipped automatically when the named script is absent in `package.json`, e.g. a project that has none; also skipped with `--skip-lint`)*
3. `pnpm run <build-script>`
4. `pnpm run <test-script>` (whatever `--test-script` points to; expected to emit `coverage/lcov.info` for coverage staging, e.g. via vitest, Jest, or nyc)

## What the build changes in your project

The build runs in your project directory, not in a copy, and leaves these behind:

- **`node_modules/`**, installed by the container. pnpm recreates it when it was installed from another store, so switching between Golem and your own `pnpm install` can mean a full reinstall.
- **`.pnpm-store/`**, the downloaded packages. `--store-dir` moves it. See [the pnpm store](../../cli-reference/build/#the-pnpm-store) for how repository scans treat it.
- **`pnpm-lock.yaml`** is created or updated when you pass `--no-frozen-lockfile`.
- Whatever your scripts write, such as `dist/` and `coverage/`.

Add these to `.gitignore`:

```
node_modules/
.pnpm-store/
coverage/
dist/
artifacts/
```

## Output

| File in `artifacts/projects/<name>/` | Written when |
|--------------------------------------|--------------|
| `test-results/lcov.info` | The test step ran and `coverage/lcov.info` exists |
| Everything in the project's own `artifacts/` | The project has that directory |

`gol build pnpm` does not stage
the compiled frontend bundle (e.g. `dist/`). The deployable static bundle ships
inside each service's own Dockerfile (typically a multi-stage build that copies
the compiled output into a hardened runtime image). This keeps the build
artifact in the same security context as its runtime and avoids copying built
assets across Docker build contexts. Golem does, however, copy the project's
own `artifacts/` directory into `artifacts/projects/<name>/` if the build
writes one, alongside the staged coverage report. To have Golem collect
the bundle, make the build script write it there, for example to `artifacts/dist/`.

When the project has no `artifacts/` directory, Golem does not empty `artifacts/projects/<name>/`, so files of earlier builds stay there.

## Coverage staging

After the test step, if `coverage/lcov.info` exists it is copied into
`artifacts/projects/<name>/test-results/lcov.info`. When the project directory
is a direct child of a `projects/` directory, every relative `SF:` line in the
lcov report is rewritten from a project-directory-relative path to the
repo-root-relative `projects/<name>/...` so that a coverage tool reading the
report from the repository root can correlate it with the source files across
the whole monorepo. Projects in
other layouts, and absolute or already-prefixed `SF:` paths, are left as-is.

Golem does not check that this run wrote the file. If the test script stops producing it, a
`coverage/lcov.info` from an earlier run is collected instead. Delete `coverage/` to be sure.

## pnpm version

The image carries one pinned pnpm (major 11). A `packageManager` entry in `package.json` makes pnpm download and run that version instead, so Golem warns when one is set and recommends `engines.pnpm` instead. pnpm 11 also fails an install when a dependency has a build script the project has not approved (`ERR_PNPM_IGNORED_BUILDS`); approve it with `pnpm approve-builds` and commit the result. See [`images/build-pnpm`](https://github.com/duplicateguid/golem/blob/main/images/build-pnpm/README.md).

## pnpm workspaces

Golem does not do any workspace filtering: it always
runs plain `pnpm install` and `pnpm run <script>` in the target project
directory. If your project is a package inside a pnpm workspace whose
`pnpm-lock.yaml` lives at the workspace root rather than the project root, run
with `--no-frozen-lockfile` (a frozen install requires the lockfile in the
project directory). Standalone projects with a committed project-level
`pnpm-lock.yaml` build with the frozen default.

The container sees only the project directory. The lockfile, the
`pnpm-workspace.yaml` and the other packages of the workspace are outside it, so:

- a `workspace:` dependency fails with `ERR_PNPM_WORKSPACE_PKG_NOT_FOUND`;
- `--no-frozen-lockfile` picks versions without the workspace's lockfile, and
  writes a `pnpm-lock.yaml` in the project directory.

Use `--local` with `--no-frozen-lockfile` for a package that depends on others in
its workspace: pnpm then runs on the host and finds the workspace.

## Pass-through arguments and `--env`

Everything after a trailing `--` is forwarded
verbatim to the **build script only**, appended as `pnpm run <build-script> --
<args...>`. The install,
lint, and test steps never receive these arguments, because pnpm's container
invocation ends `--entrypoint sh <image> -c <sequence>` and the pass-through
args are injected inside the shell sequence at the build step only.

pnpm hands the `--` to the script too: with `"build": "node build.mjs"`,
`gol build pnpm web -- --mode production` runs `node build.mjs -- --mode production`.
Many command-line tools stop reading options at `--`, so check that yours still sees
them. If it does not, put the options in a script of their own and select it with
`--build-script`, or use `--env`.

`--env` behaves as it does for [every language](../../cli-reference/build/#pass-through-arguments-and---env).
With `--local` it is added to the environment of the commands on the host.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the pnpm project directory (derived from positional name if not set) |
| `--project-name` | string | `<name>` | Project name for artifact output (derived from positional name if not set). Must use only letters, digits, `.`, `_`, or `-`, and include at least one letter or digit |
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
