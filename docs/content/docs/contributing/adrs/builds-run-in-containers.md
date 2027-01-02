+++
title = 'Builds Run in Containers'
draft = false
icon = "description"
weight = 50
description = 'Golem runs every language build by default in a container image built from this repository, with a single pass-through for arguments and environment.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["build", "containers", "cli", "docker"]
+++

## Context

A build that depends on whatever toolchain a developer has installed behaves differently on each
machine and differently again in CI. Golem drives builds for Go, Java, .NET, Blood, Python and
pnpm projects and for Helm charts, so it needs one toolchain per language that is the same everywhere,
and a way for callers to reach the underlying tool without Golem adding a flag for every need.

## Decision

### Images

`gol build go|java|dotnet|blood|python|pnpm` runs the build in a container image. `go` and `pnpm` also
accept `--local` (the host Go toolchain; pnpm through `mise exec`). Charts build in
`golem-helm-build`.

The default images are built from this repository (`images/build-go`, `build-maven`,
`build-dotnet`, `build-blood`, `build-python`, `build-pnpm` and `golem-helm-build`), published under
`builder.ImageRegistryPrefix`, and pulled by a rolling major tag, which is a constant in the CLI
(`defaultImageTag` in `projects/golem/internal/builder/images.go`), not derived from the CLI's own version.
`--build-image` (`--helm-image` for charts) names a different image.

The image actually used is resolved in this order:

1. a configured pull registry (`registries.pull`);
2. outside CI, a locally built copy (`localhost/<image>`) when one exists;
3. the published image. In CI the published image is always used.

Docker and rootless Podman both work.

### The wrapper contract

The Go, Maven, .NET, Blood and Python images share one privilege-dropping entrypoint,
`images/_shared/entrypoint.sh`. It remaps the image's non-root user to the owner of the mounted
build directory and passes each caller argument through as exactly one argv element, never
evaluated.

The pnpm image has no wrapper. Golem replaces its entrypoint with `sh -c "<sequence>"` and runs as
the host user with the project at `/app`.

### Pass-through

- Everything after `--` goes verbatim to the image's build command, or to the local toolchain.
- Repeatable `--env KEY=VALUE`, or bare `--env KEY` to inherit the value from the host (skipped
  locally when unset), is appended after Golem's own `-e` flags, so the caller wins. `--env` is a
  string array: values are never split on commas. Keys must match `^[A-Za-z_][A-Za-z0-9_]*$` and
  are validated before any command is built.
- Positional-argument limits ignore everything after `--`.
- Go has a separate repeatable `--test-arg` channel to `go test`, because the image routes
  positional pass-through to `go build` for executables and to `go test` for libraries.

### Blood specifics

Blood is pre-alpha and releases often. The `build-blood` image holds one release, named with its
hash in the Dockerfile, and Blood's installer. A build with no install of its own, CI builds among
them, uses that release. Local builds mount the developer's own install, including one from mise, and
downloaded packages; see [`gol build blood`](../../../languages/blood/).

- **The compiler is in the image**, not downloaded by each build. Builds with one image then use the
  same compiler and need no release download. It costs about as much in the image pull as each CI
  build downloaded before.
- **CI uses the image's release**, which can be about a week old. A project that cannot wait passes
  `--update-blood` or `--env BLOOD_VERSION=X.Y.Z`.
- **The installer stays in the image**, a few KB, for `BLOOD_VERSION`, `--update-blood` and the daily
  update of a developer's `~/.blood`.
- **mise is not in the image.** Golem asks the host's mise for a developer's install.

### Base images and the weekly rebuild

- **Chainguard bases follow their tag**, with no digest, in every image. The free tier publishes no
  version tags, and a pinned digest would have no update to take. So each publish of the images takes
  the newest bases, also a language version that no commit names, and each release's image SBOM lists
  what it holds. A bad base turns unrelated pull requests red and blocks releases until it is fixed
  upstream or [pinned for a while](../../golem-own-ci/#holding-back-a-base-image). Other downloads,
  such as kubeconform and the tools pinned by version and hash, stay pinned.
- **Each image is smoke tested before it is published**, in pull requests and on `main`, because the
  bases can change between the two runs.
- **A [weekly workflow](../../golem-own-ci/#the-weekly-image-refresh) releases**, also when Blood has
  no new release: no line in the repository changes when a base does, so the bases would stay old. It
  costs a patch release a week, and a `version.yaml` conflict a week for open branches that bump it.
- **Its pull request merges itself** once the required checks pass. It is the one exception to review
  of every pull request to `main`: the diff is a few lines and does not show what changed in the
  bases, so CI is the check either way.
- **A GitHub App makes that pull request**, because events made with a workflow's own token start no
  other workflows, so the required checks would not run.

### pnpm specifics

Pass-through arguments join the build step only (`pnpm run <build> -- <args>`), each value
shell-quoted: values from a safe allowlist stay unquoted, anything else is POSIX single-quoted. On a
Windows host without `sh`, unsafe values are refused before falling back to `cmd /c`.

Corepack is never enabled at run time and no `packageManager` pin is injected; the image carries one
pinned, SHA-512-verified pnpm. `gol build pnpm` stages test results and lcov coverage (rewriting
`SF:` paths to be repository-relative for projects under `projects/`), not a deployable `dist/`:
each service's Dockerfile builds that.

## Consequences

- The same toolchain builds locally and in CI, and the images are versioned and tested with the CLI
  that drives them. Blood is the exception while it is pre-alpha: a developer's own install can
  differ from the image's release.
- The toolchains in the images move with their bases, so a release of Golem can bring a newer
  language version that no change to the CLI asked for.
- One general pass-through replaces a flag per need. Values are never re-split or evaluated, and
  caller values beat Golem's defaults.
- Pass-through arguments are not validated: a wrong flag fails in the underlying tool.
- pnpm's `--` is narrower than the other languages': it reaches the build step only.
- Java keeps `--build-args` (split on spaces) alongside `--`.
- See the [`gol build` reference](../../../cli-reference/build/) for every flag.
