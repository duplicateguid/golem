# build-pnpm

The pnpm/Node build image `gol build pnpm` runs in
(`builder.DefaultPnpmBuildImage`, `build-pnpm:<MAJOR>-latest`).

Built on `cgr.dev/chainguard/node:latest-dev`. The base follows that tag,
without a digest (the free tier has no version tags), so each release of the
image takes the newest Node.js. There is no free pnpm image, so a builder stage
fetches a pinned pnpm with corepack, which verifies its SHA-512, and it replaces
the pnpm the base ships. `pnpm` is called directly, not through a corepack shim.
To move the pin, change `PNPM_VERSION` and
`PNPM_SHA512` in the Dockerfile together:

```sh
npm view pnpm@<version> dist.integrity | sed 's/^sha512-//' | base64 -d | od -An -v -tx1 | tr -d ' \n'
```

## Build

```sh
gol build images build-pnpm    # localhost/build-pnpm:<version>
```

Publishing with `gol publish images --registry ghcr.io/duplicateguid/golem`
gives the image its published name.

## Contract

golem replaces the entrypoint with `sh -c "pnpm install ... && pnpm run ..."`
and runs as the host user with the project mounted at `/app`, so the image has
no wrapper script and no privilege-dropping entrypoint.

Run by hand, the entrypoint is `pnpm` and the user is the base's non-root
UID 65532; pass `--user "$(id -u):$(id -g)"` to write into a mount you own.

The store (`/tmp/pnpm-store`) and `PNPM_HOME` (`/tmp/pnpm-home`) are writable by
any user, so a host cache can be mounted on either. `gol build pnpm` passes
its own `--store-dir`.

## pnpm behaviour to know about

- A `packageManager` entry in `package.json` makes pnpm download and run that
  version instead of the pinned one.
- pnpm 11 fails an install when a dependency has a build script the project has
  not approved (`ERR_PNPM_IGNORED_BUILDS`). Approve it with
  `pnpm approve-builds` and commit the resulting configuration.

## Tests

```sh
images/build-pnpm/tests/smoke.sh [IMAGE]   # builds the golem e2e fixtures
```
