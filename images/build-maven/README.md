# build-maven

The Maven build image `gol build java` runs in
(`builder.DefaultJavaBuildImage`, `build-maven:<MAJOR>-latest`).

Built on `cgr.dev/chainguard/maven:latest-dev`. The base follows that tag,
without a digest (the free tier has no version tags), so each release of the
image takes the newest one. The JDK is therefore the newest that tag carries,
not a long-term support release, and the release's image SBOM lists the version;
a project picks its language level with `maven.compiler.release`.

## Build

```sh
gol build images build-maven     # localhost/build-maven:<version>
```

This runs the root taskfile's `stage-artifacts-build-maven` task first, which
copies `images/_shared/entrypoint.sh` into this context (the copy is
git-ignored). Publishing with
`gol publish images --registry ghcr.io/duplicateguid/golem` gives the image
its published name.

## CLI contract (`build.sh`)

The project is mounted at `/home/build`, the Maven cache at `/app/.m2`.

| Argument | Meaning |
|---|---|
| first argument | comma-separated goals and options, e.g. `clean,package` or `-DskipTests,package` |
| `--version <v>` | runs `versions:set` first; `pom.xml` is restored afterwards. Empty means leave the version alone |
| `--name <n>` | copies the versioned POM to `target/<n>-<version>.pom` |
| `--exec <mvn>` | Maven executable, options allowed (`./mvnw`, `mvn -B`); default `mvn` |
| `--workdir <dir>` | project directory, default `/home/build` |
| anything else | passed to the main Maven run only, one argument each |

Arguments are never evaluated by a shell. A failing `versions:set` or Maven run
fails the container. `CI=true` is set, so a project with opt-in formatting only
checks it here.

`versions:set` in a multi-module project also edits the module POMs; only the
root `pom.xml` is restored.

## Settings

`settings.xml` replaces Maven's global settings. It puts the local repository in
`/app/.m2/repository` and configures no mirror, so dependencies come from Maven
Central and from the repositories the project's POM declares.

## Entrypoint

`/usr/bin/entrypoint.sh` is shared by the build images; see
[build-go](../build-go/README.md#entrypoint). It drops to the owner of the
mounted project, so build output belongs to the caller.

## Tests

```sh
images/_shared/tests/maven-dotnet-args.test.sh   # host, no container
images/build-maven/tests/smoke.sh [IMAGE]        # packages tests/fixture
```
