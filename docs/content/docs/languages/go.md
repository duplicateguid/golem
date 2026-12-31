+++
title = "Go"
description = "Executables and libraries: project setup, version information, platforms and test arguments."
icon = "code"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 110
+++

Build a Go project for one or more platforms, and run its tests.

## What your project needs

| File or setting | Needed when | Without it |
|-----------------|-------------|------------|
| `go.mod` in the project directory | Always | The build stops with `go.mod not found` |
| `package main` in the project directory | You want a binary | The project counts as a library: its tests run, no binary is built, and there is no error |
| `--build-package <path>` | `package main` is anywhere else, `cmd/` included | See [Where `package main` is](#where-package-main-is) |
| `go.sum` | The project has dependencies | `go build` fails on the missing entries |
| `Version`, `GitCommit` and `BuildDate` string variables in the package `<module>/cmd` | The binary should know its version | The build passes, with no warning, and the binary has no version. See [Version information](#version-information) |

### Where `package main` is

Golem looks for `package main` in the `.go` files directly in the project directory, then in those directly in `cmd/`. If it finds one, the project is an **executable**, otherwise a **library**. The check reads every `.go` file, so a `package main` file that a build tag leaves out also makes the project an executable.

Detection does not choose what is built: that is the project directory, unless you pass `--build-package`.

| `package main` in | Without `--build-package` | What to pass |
|-------------------|---------------------------|--------------|
| The project directory | Builds the binary | Nothing |
| `cmd/`, with no Go files in the project directory | Fails with `no Go files` | `--build-package ./cmd` |
| `cmd/`, with a library package in the project directory | **Passes, but the output file is a Go archive, not a program** | `--build-package ./cmd` |
| `cmd/myapp/` or deeper | Treated as a library, so there is no binary | `--build-package ./cmd/myapp` |

`gol build projects` and the full pipeline pass no `--build-package`. To build such a project with them, put `gol build go <name> --build-package <path>` in a `build-<name>` task.

When `--build-package` names a local directory such as `./cmd/myapp`, a `.go` file, or an import path inside the project's module, that package is inspected instead, and the build fails if it holds no `package main` rather than silently producing no binary. Any other `--build-package` value (a `...` pattern or an import path outside the module) cannot be inspected and requires an explicit `--type`. Use `--type` to override inference.

### Version information

Golem sets three variables with `-ldflags -X`, in the package `cmd` of your module:

| Variable | Value |
|----------|-------|
| `<module>/cmd.Version` | The repository's version |
| `<module>/cmd.GitCommit` | The first eight characters of the commit |
| `<module>/cmd.BuildDate` | The date of the build in UTC, as `2026-12-31` |

Go ignores a variable that does not exist, so nothing tells you when one is missing or misspelled. Two more cases leave the version unset:

- `cmd` is itself `package main`. Go then knows the variable as `main.Version`, which Golem does not set. Keep the variables in an importable `cmd` package.
- The first line of `go.mod` is not the `module` line, for example because a comment comes first. Golem reads the module path from that line only.

## A minimal project

```
projects/hello/
├── go.mod
├── main.go
├── main_test.go
└── cmd/
    └── version.go
```

`go.mod`:

```
module example.com/hello

go 1.26
```

`main.go`:

```go
package main

import (
	"fmt"

	"example.com/hello/cmd"
)

func main() { fmt.Println(greeting(cmd.Version)) }

func greeting(version string) string { return "hello " + version }
```

`main_test.go`:

```go
package main

import "testing"

func TestGreeting(t *testing.T) {
	if got := greeting("1.0.0"); got != "hello 1.0.0" {
		t.Fatalf("greeting = %q", got)
	}
}
```

`cmd/version.go`, only for the version:

```go
package cmd

// Set by golem at build time.
var (
	Version   = "dev"
	GitCommit = "unknown"
	BuildDate = "unknown"
)
```

`gol build go hello` then writes `hello` and `hello.exe` to `artifacts/projects/hello/`. In a repository at version 1.2.3, `hello` prints `hello 1.2.3`.

## What the build does

- **Executable** (default for projects with `package main`): builds one binary per requested platform (`linux/amd64` and `windows/amd64` by default), and runs the tests once, with coverage.
- **Library** (no `package main`): runs the tests with coverage output; no binary is produced. With `--local`, `go vet` runs first. The container build has no `go vet` step of its own.

Builds run inside a Docker container by default, matching CI behaviour. Use `--local` to build with the host Go toolchain instead.

When building in a container, the host's Go build and module caches are automatically mounted into the container (auto-discovered via `go env GOCACHE` / `go env GOMODCACHE`), dramatically speeding up repeated builds. Override with `--go-cache-dir` / `--go-mod-cache-dir` if needed.

If `go.mod` asks for a newer Go than the image has, Go downloads that version (`GOTOOLCHAIN=auto`). cgo is off (`CGO_ENABLED=0`) unless you pass `--env CGO_ENABLED=1`.

## What the build changes in your project

- **`artifacts/` in the project directory is a work folder: keep nothing of your own there.** An executable build deletes it at the start, and again at the end, when its contents have moved to the output directory. A library build in the container leaves `artifacts/test-results/` behind.
- Golem does not change your source files, `go.mod` or `go.sum`.

Add to `.gitignore`:

```
artifacts/
```

## Output

In `artifacts/projects/<name>/`, or the directory given with `--artifact-dir`:

| File | Written when |
|------|--------------|
| `<name>`, `<name>.exe`, `<name>-<goos>-<goarch>` | Executable, one for [each platform](#cross-compiling-with---platforms) |
| `test-results/coverage.out` | Tests ran |
| `test-results/TEST-results.xml` (JUnit) | Tests ran in the container |

## Monorepo sibling modules

If the project's `go.mod` contains a local `replace` directive pointing at a sibling in-repo module (e.g. `replace example.com/projects/updaterlib => ../updaterlib`), the replace target is automatically bind-mounted **read-only** into the container at the path where Go resolves it (relative to `/app`), so the dependency builds without vendoring, publishing, or a bespoke `docker run`. This requires no extra flags — `gol build go azdoctl` just works. Only relative replace paths (`./`, `../`) are supported; absolute paths and module-version replacements are ignored.

## Cross-compiling with `--platforms`

`--platforms` takes a comma-separated list of `<goos>/<goarch>` pairs and defaults to `linux/amd64,windows/amd64`. Each component must be lowercase alphanumeric — which every Go port is (`linux`, `darwin`, `js`, `wasip1`, `amd64`, `arm64`, `386`, `ppc64le`, `riscv64`, …) — so a typo or stray quoting is rejected up front rather than producing a strange artifact filename. There is no allowlist of known platforms, so ports Go adds later work without a Golem release. Binaries keep their historical names for the two default targets (`<name>` and `<name>.exe`); any other platform is written as `<name>-<goos>-<goarch>` (plus `.exe` on Windows), e.g. `<name>-linux-arm64`. Only `linux/amd64` can run tests inside the build image, so it validates the build whenever it is in the list, regardless of its position.

If a container build's `--platforms` list contains no `linux/amd64`, nothing could execute the test binary, so Golem fails immediately — before starting any container — with:

```
cannot run tests for platforms [windows/amd64, darwin/arm64]: the Go build image only executes
linux/amd64 binaries; re-run with --skip-validation to build without validating, or include
"linux/amd64" in --platforms
```

Add `linux/amd64` to the list to keep validating, or pass `--skip-validation` to build the cross targets without running tests. `--local` is unaffected: it cross-compiles with `go build` but runs `go test` natively on the host, so any platform list validates there.

```bash
gol build go myapp --platforms linux/amd64,linux/arm64
gol build go myapp --platforms linux/amd64,linux/arm64,darwin/arm64
gol build go myapp --platforms darwin/arm64 --skip-validation
```

## Forwarding arguments to `go test` with `--test-arg`

`--test-arg` is repeatable, one value per occurrence (`--test-arg -race --test-arg -tags=integration`, never a single space-joined value). Values are forwarded to `go test` only, never `go build`, on both the container and `--local` paths. Requires build image version 2.2.0 or newer; against an older image the flag is treated as an unrecognised build argument. Prefer the `-flag=value` form (`-tags=integration`) over `-flag value`, because the image treats any argument not starting with `-` as a package pattern.

The race detector needs cgo, which is off in the container, so `-race` also needs `--env CGO_ENABLED=1`. Without it, Go stops with `-race requires cgo`.

```bash
gol build go myapp --env CGO_ENABLED=1 --test-arg -race --test-arg -tags=integration
```

## Pass-through arguments and `--env`

Arguments after a trailing `--` are forwarded verbatim to the build image's `build.sh` entrypoint (or to the host Go toolchain with `--local`). Verbatim forwarding on the container path requires build image version 2.2.1 or newer: images 2.2.0 and older re-parsed their own arguments with `eval`, so a value containing `$(...)`, `$VAR`, a glob, a pipe or spaces was evaluated or split before it reached `go` — for example `-ldflags '-X main.version=$BUILD_ID'` was split into separate arguments and the build failed with `malformed import path`. On the container path, the image forwards unrecognised args to `go build` for executable projects and to `go test` for library projects, so use `--test-arg` above to target `go test` for executables. `--env` behaves as it does for [every language](../../cli-reference/build/#pass-through-arguments-and---env). With `--local`, `--env` is applied to the environment of every step — `go build`, `go test`, and `go vet` alike — matching the container path, where `docker run -e` necessarily applies to the whole container.

**Operand ordering on executable builds.** For executable projects, pass-through args are placed after Golem's own flags but *before* the build package on the `go build` command line, because `go build` stops parsing flags at the first non-flag operand — a flag placed after the package would instead be read as another package path and fail with `malformed import path`. On `go test` (library projects, or `--test-arg` on any project), pass-through args remain trailing, since `go test` keeps parsing flags after the package pattern.

```bash
gol build go myapp -- -trimpath
gol build go myapp --env GOFLAGS=-mod=mod -- -trimpath -tags=prod
```

## Mounting the whole repository with `--mount-repo`

By default only the project is mounted, at `/app`. With `--mount-repo` the git repository root is mounted read-only at `/repo`, the project is mounted read-write on top of it at its own path (for example `/repo/projects/golem`), and the build runs from there, so tests that read files elsewhere in the repository through relative paths find them. Artifacts, test results and coverage are written to the same host paths as without the flag. Golem adds `-buildvcs=false` to the build, because Go would otherwise try to stamp version-control data from the mounted `.git`, unless a `-buildvcs` value is already set through pass-through args or `--env GOFLAGS=...`. The flag fails with an error when the project is not inside a git repository, and has no effect with `--local`. It needs a build-go image whose `build.sh` runs from `$ENTRYPOINT_WORKDIR`; older images always run from `/app`. With the flag, `--env ENTRYPOINT_WORKDIR=...` is an error. Without it the value is passed through, and `build.sh` also changes into that directory. Golem's own CI builds itself with it: `gol build go golem ... --mount-repo`.

## Flags

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--project-dir` | string | `projects/<name>` | Path to the Go project directory (derived from positional name if not set) |
| `--binary-name` | string | `<name>` | Output binary name (derived from positional name if not set) |
| `--artifact-dir` | string | `artifacts/projects/<name>` | Artifact output directory |
| `--build-image` | string | *(built-in default)* | Docker image for container builds. Prefix with `localhost/` for local images (e.g. `localhost/build-go:dev`) |
| `--coverage-path-prefix` | string | *(see description)* | Rewrite `coverage.out` paths from the Go module name to this prefix. With a positional name, the default is the project's path, such as `projects/<name>` |
| `--type` | string | *(auto-detected)* | Project type: `executable` or `library` |
| `--local` | bool | `false` | Build with the host Go toolchain instead of in a container |
| `--pull-policy` | string | `always` | Docker pull policy for the build image (`always`, `missing`, `never`). Alias: `--pull` |
| `--go-cache-dir` | string | *(auto-discovered)* | Host Go build cache directory to mount into the container |
| `--go-mod-cache-dir` | string | *(auto-discovered)* | Host Go module cache directory to mount into the container |
| `--build-package` | string | `.` | Go package path to build (e.g. `./cmd/myapp`). A local path is also where project-type detection looks for `package main` |
| `--platforms` | stringSlice | `linux/amd64,windows/amd64` | Comma-separated `<goos>/<goarch>` cross-compile targets |
| `--test-arg` | stringArray | *(none)* | Extra argument forwarded to `go test` only (repeatable, one value per occurrence). Requires build image v2.2.0+ |
| `--mount-repo` | bool | `false` | Mount the git repository root read-only into the build container and build the project from its path inside it (see [above](#mounting-the-whole-repository-with---mount-repo)) |
| `--env` | stringArray | *(none)* | Extra environment variable passed to the build container as `-e KEY=VALUE`. Repeat the flag for each variable — it is not comma-separated |

The `--skip-validation` flag (inherited from `gol build`) skips test execution. For executables, only binary compilation runs. For libraries, only `go vet` remains with `--local`; in the container nothing is left to run, and the command succeeds without compiling anything.

## Examples

```bash
gol build go myapp
gol build go myapp --local
gol build go myapp --type library
gol build go --project-dir ./projects/myapp --binary-name myapp
gol build go myapp --build-image localhost/build-go:dev --pull never
```

### Build a Go Executable

```bash
gol build go myapp
```

### Build Go Locally (Skip Container)

```bash
gol build go myapp --local
```

### Build Go with a Local Image

```bash
gol build go myapp --build-image localhost/build-go:dev --pull never
```

### Build a Go Library (Skip Binary Output)

```bash
gol build go mylib --type library
```

### Build Go with Backward-Compatible Flags

```bash
gol build go --project-dir ./projects/myapp --binary-name myapp
```

### Build Go with Pass-Through Arguments

```bash
gol build go myapp -- -trimpath
```

### Build Go for Multiple Platforms

```bash
gol build go myapp --platforms linux/amd64,linux/arm64
```

### Build Go with Extra Test Arguments

```bash
gol build go myapp --test-arg -tags=integration
```
