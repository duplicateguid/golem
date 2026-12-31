# build-blood

The Blood build image `gol build blood` runs in
(`build-blood:<MAJOR>-latest`). Blood is pre-alpha and releases often.

Built on `cgr.dev/chainguard/gcc-glibc:latest-dev`, pinned by digest (the free
tier has no version tags; the digest is moved by hand). The image adds `clang`,
`lld`, `curl` and `jq`; the base supplies `git`, which fetching packages needs.
The Clang default config (`/etc/clang-*/x86_64-unknown-linux-gnu-clang.cfg`) is
emptied, because Blood turns its cache off when it cannot verify that file. This
also drops Wolfi's hardening defaults (such as `-z now`) from Blood's builds.

The image holds **no compiler**. It holds Blood's `tools/install/install.sh`
from a fixed commit, checked against its SHA-256 at image build time, so the
script that runs is a known one and only the compiler it fetches is the latest.
To move it, change `INSTALLER_COMMIT` and `INSTALLER_SHA256` in the Dockerfile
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

| Case | Compiler |
|---|---|
| `BLOOD_VERSION=X.Y.Z` | that version, installed if missing without changing the default; it also overrides a project's `toolchain` pin |
| `/opt/blood-host` mounted | the install in it, never changed; once a day the build says when a newer release exists. `BLOOD_UPDATE=1` is an error |
| `BLOOD_UPDATE=1`, or no complete install in `$HOME/.blood` | the latest release; a failure fails the build |
| last successful check 24 hours old or more, or not recorded | the latest release; a failure is a warning and the installed version is used |
| otherwise | the installed version, with no network request |

A project's `toolchain` pin is honoured and downloaded if needed
(`BLOOD_TOOLCHAIN_AUTO=1`). The build prints the version it used. Nothing in the
mounted install is deleted; with more than five versions the build says so.

## Mounts

| Path | Holds |
|---|---|
| `/tmp/.blood` | the Blood install (`$HOME/.blood` with `HOME=/tmp`), writable |
| `/opt/blood-host` | a hand-made or packaged install, read-only |
| `/tmp/blood-check` | `last-check`, whose modification time is the last successful check |
| `BLOOD_PKG_CACHE` | downloaded packages |

With nothing mounted, every build downloads the latest release, so it needs
network access to GitHub.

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

## Entrypoint

`/usr/bin/entrypoint.sh` is shared by the build images; see
[build-go](../build-go/README.md#entrypoint). Started as root, it drops to the
owner of `/app`, so build output belongs to the caller.

## Tests

```sh
images/_shared/tests/blood-args.test.sh   # host, no container; needs jq
images/build-blood/tests/smoke.sh [IMAGE] # real image; needs network
```
