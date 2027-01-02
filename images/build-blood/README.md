# build-blood

The Blood build image `gol build blood` runs in
(`build-blood:<MAJOR>-latest`). Blood is pre-alpha and releases often.

Built on `cgr.dev/chainguard/gcc-glibc:latest-dev`. The free tier has no version
tags, and the tag is followed without a digest, so each build of the image takes
the newest base. The image adds `clang`, `lld`, `curl` and `jq`; the base
supplies `git`, which fetching packages needs. The Clang default config
(`/etc/clang-*/x86_64-unknown-linux-gnu-clang.cfg`) is emptied, because Blood
turns its cache off when it cannot verify that file. This also drops Wolfi's
hardening defaults (such as `-z now`) from Blood's builds.

The image holds **one Blood release**, unpacked at `/opt/blood` and readable by
every user. The Dockerfile names it and the SHA-256 of its linux-x86_64 archive:

```dockerfile
ARG BLOOD_RELEASE=X.Y.Z
ARG BLOOD_SHA256=<digest of blood-X.Y.Z-linux-x86_64.tar.gz>
```

Change both lines together, each on its own line in this form: the weekly image
refresh workflow reads and rewrites them. The image build fails when the digest
does not match the download, or the archive holds another version.

The image also holds Blood's `tools/install/install.sh` from a fixed commit,
checked against its SHA-256 at image build time, so the script that runs is a
known one. It serves `BLOOD_VERSION`, `BLOOD_UPDATE=1` and the daily update of a
mounted install. To move it, change `INSTALLER_COMMIT` and `INSTALLER_SHA256`
together.

## Build

```sh
gol build images build-blood    # localhost/build-blood:<version>
```

This runs the root taskfile's `stage-artifacts-build-blood` task first, which
copies `images/_shared/entrypoint.sh` into this context (the copy is
git-ignored). Publishing with
`gol publish images --registry ghcr.io/duplicateguid/golem` gives the image
its published name.

## CLI contract (`build.sh`)

The project is mounted at `/app`.

| Argument | Meaning |
|---|---|
| `--commands <list>` | comma-separated `check`, `test`, `lint`, `build`, always run in that order |
| `--name <n>` | output file `/app/artifacts/<n>`; required for `build` |
| `--entry <e>` | entry point passed to `blood build` |
| `--workdir <dir>` | project directory (default `/app`) |
| `--test-arg`, `--lint-arg`, `--build-arg` | repeatable; one argument each, passed only to that step |

Anything else is an error, and no argument is evaluated by a shell.

Steps run once at the project root, so they cover every workspace member. A
library has no entry point: do not request `build` for it.

## Which compiler runs

The first row that applies wins.

| Case | Compiler |
|---|---|
| `BLOOD_VERSION=X.Y.Z` | that version: the image's if it is that one (from the default repository), else installed if missing without changing the default. It also overrides a project's `toolchain` pin |
| `/opt/blood-host` mounted | the install in it, never changed; once a day the build says when a newer release exists. `BLOOD_UPDATE=1` is an error |
| complete install in `$HOME/.blood` | that one. Once a day, or with `BLOOD_UPDATE=1`, the latest release is installed first; a failed daily update is a warning, a failed `BLOOD_UPDATE=1` fails the build |
| `BLOOD_UPDATE=1` | the latest release: the image's if none is newer, else installed. When the lookup fails, the installer finds it another way; the build fails if it cannot |
| otherwise | the image's, with no network request |

`gol build blood --update-blood` sets `BLOOD_UPDATE=1`. Without it, a build with
nothing mounted, as in CI, uses the image's release, which can be behind the
latest one until the image is next published.

Releases come from `anomalyco/blood`; `BLOOD_TOOLCHAIN_REPO` or
`BLOOD_RELEASE_REPO` names another repository. The image's Blood is from the
default one, so with another repository `BLOOD_VERSION` and `BLOOD_UPDATE=1`
always install from that repository. The last row still uses the image's Blood:
set one of the two to build with the other repository's.

A project's `toolchain` pin is honoured and downloaded if needed
(`BLOOD_TOOLCHAIN_AUTO=1`). Blood itself refuses a pin older than the minimum
the running compiler accepts (0.0.30 refuses anything older than 0.0.30); set
`BLOOD_VERSION` to the pinned version to build with it. The build prints the
version it used. Nothing in the mounted install is deleted; with more than five
versions the build says so.

## Mounts

| Path | Holds |
|---|---|
| `/tmp/.blood` | the Blood install (`$HOME/.blood` with `HOME=/tmp`), writable |
| `/opt/blood-host` | a hand-made or packaged install, read-only |
| `/tmp/blood-check` | `last-check`, whose modification time is the last successful check |
| `BLOOD_PKG_CACHE` | downloaded packages |

With nothing mounted, the build uses the image's Blood and needs no network
access for the compiler.

## Packages and lock files

With a `package.lock`, `blood pkg fetch` runs first, as its own step. Blood's own
packages are locked to the compiler's release, so when the fetch fails because
the lock names another release, the build runs `blood pkg update`, says so, and
puts the original `package.lock` back afterwards.

## Output

The binary goes to `/app/artifacts/<name>`, linked against the image's glibc
(glibc 2.34 or newer, AVX2 CPU; `BLOOD_CPU=generic` lifts the CPU limit).
`/app/artifacts/test-results/TEST-results.xml` is a JUnit report made from
`blood --json test`; failures and their rerun commands are also printed. If
Blood's JSON changes shape, the exit code decides and no report is written. A
project with no tests passes with a warning. Blood has no coverage.

## Scripts

`build.sh` parses the arguments and runs the steps; it sources
`blood-compiler.sh`, which chooses the compiler.

## Entrypoint

`/usr/bin/entrypoint.sh` is shared by the build images; see
[build-go](../build-go/README.md#entrypoint). Started as root, it drops to the
owner of `/app`, so build output belongs to the caller.

## Tests

```sh
images/_shared/tests/blood-args.test.sh   # host, no container; needs jq
images/build-blood/tests/smoke.sh [IMAGE] # real image; needs network
```

The smoke test gates publishing, so it runs on the Dockerfile's
`BLOOD_RELEASE`. Its last cases use the newest Blood release on GitHub and only
warn when they fail.
