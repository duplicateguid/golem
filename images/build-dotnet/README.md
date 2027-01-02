# build-dotnet

The .NET build image `gol build dotnet` runs in
(`builder.DefaultDotnetBuildImage`, `build-dotnet:<MAJOR>-latest`).

Multi-stage on `cgr.dev/chainguard/dotnet-sdk:latest-dev`. The bases follow
their tags, without a digest (the free tier has no version tags), so each release
of the image takes the newest ones. `yq`, which the wrapper reads
`build-config.yaml` with, is built in a builder stage.

The image carries only the newest SDK and runtime, so a new .NET major arrives
with a release of the image; the release's image SBOM lists the version. Older
target frameworks still build, with their targeting packs restored from NuGet,
and `DOTNET_ROLL_FORWARD=Major` runs their tests on the newer runtime.

## Build

```sh
gol build images build-dotnet    # localhost/build-dotnet:<version>
```

This runs the root taskfile's `stage-artifacts-build-dotnet` task first, which
copies `images/_shared/entrypoint.sh` into this context (the copy is
git-ignored). Publishing with
`gol publish images --registry ghcr.io/duplicateguid/golem` gives the image
its published name.

## CLI contract (`build.sh`)

The project is mounted at `/app`.

| Argument | Meaning |
|---|---|
| `--commands <list>` | comma-separated `build`, `test`, `publish`, `pack`, run in order; the first failure fails the container |
| `--version <v>` | `VersionPrefix`; if empty, composed from `/app/version.yaml` |
| anything else | passed to every `dotnet` command, one argument each (before `--` for `test`) |

Arguments are never evaluated by a shell. NuGet sources come from the project's
`nuget.config`, else nuget.org. A `.sln` in the project root is used, else one
nested below it; finding more than one is an error.

## `build-config.yaml`

```yaml
testCategories:        # default: UnitTest. Only these categories run
  - UnitTest
publish:
  - project: App/App.csproj
    extraArgs: '-r linux-x64 "/p:Description=two words"'
pack:
  - project: Lib/Lib.csproj
extraCommands:         # shell command lines, run after --commands
  - echo "$VERSION"
```

Before golem 1.8.0 this file was called `project-build-config.yaml`. The old
name is not read: a project that has only that file fails with a message asking
to rename it. The file name must match the image, so use `gol` and the image
from the same side of 1.8.0.

`extraArgs` is split into arguments the way a shell splits words, honouring
quotes, but nothing in it is expanded: `$VAR` and `$(...)` stay literal.
`extraCommands` are run by `bash`, with `VERSION` set, and a failing one fails
the build. Publish output goes to `artifacts/<project_name>/` (lower case, `.`
turned into `_`), packages to `artifacts/nupkg/<Project_Name>/` (`.` turned into
`_`), test results to `artifacts/tests/`.

## Entrypoint

`/usr/bin/entrypoint.sh` is shared by the build images; see
[build-go](../build-go/README.md#entrypoint). It drops to the owner of `/app`,
so build output belongs to the caller.

## Tests

```sh
images/_shared/tests/maven-dotnet-args.test.sh   # host, no container
images/build-dotnet/tests/smoke.sh [IMAGE]       # builds tests/fixture
```
