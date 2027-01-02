# build-go

The Go build image `gol build go` runs in by default
(`builder.DefaultGoBuildImage`, `ghcr.io/duplicateguid/golem/build-go:<MAJOR>-latest`),
and the image this repository's own Go tasks use (`.github/go-build-image/Dockerfile`).

Multi-stage on `cgr.dev/chainguard/go:latest-dev`. The base follows that tag,
without a digest (the free tier has no version tags), so each release of the
image takes the newest Go. `gotestsum` is built in a builder stage.

## Build

```sh
gol build images build-go
```

This runs the root taskfile's `stage-artifacts-build-go` task first, which
copies `images/_shared/entrypoint.sh` into this context (the copy is
git-ignored).

The image is tagged without a registry, which Podman stores as
`localhost/build-go:<tag>`. `gol build go` (and the other builders) use that
local copy in place of the published default when it is present (not in CI), and pull it
with `missing` instead of `always`, since no registry serves `localhost/`. With
Docker, tag it under that name yourself:
`docker tag build-go:1-latest localhost/build-go:1-latest`.
`gol publish images --registry ghcr.io/duplicateguid/golem` adds the
registry when pushing, so no registry-qualified alias is needed.

## CLI contract (`build.sh`)

The project is mounted at `/app`, and `build.sh` runs from
`$ENTRYPOINT_WORKDIR` (`/app` by default). `gol build go --mount-repo` mounts the
git repository read-only at `/repo`, the project read-write at its own path
under it, and sets `ENTRYPOINT_WORKDIR` and `TEST_RESULTS_DIR` to that path;
golem computes the value and `--env ENTRYPOINT_WORKDIR` is then an error.
Without the flag, a caller's value is passed through, and `build.sh` also
changes into that directory. Images
built before this change always run from `/app`, so `--mount-repo` needs a
build-go image that includes it.

| Argument | Meaning |
|---|---|
| `build` / `test` / `test-only` | build only; build then test with coverage (default); test only |
| `-ldflags <value>` | passed to `go build` as one argument |
| `-o <path>` | output path (default `artifacts/`) |
| `--test-arg <value>` | one argument for `go test`, repeatable |
| `--skip-coverage` | run tests without coverage |
| anything else | `go build` arguments (`build`, `test`), `go test` arguments (`test-only`) |

Test results go to `$TEST_RESULTS_DIR` (default `/app/artifacts/test-results`):
`TEST-results.xml` and `coverage.out`. Arguments are never evaluated by a
shell; only a single-string CMD is split into words.

## Entrypoint

`/usr/bin/entrypoint.sh` (shared, see `images/_shared/entrypoint.sh`) runs
as root, reads the owner of `/app`, remaps the `nonroot` user to that UID/GID
and drops to it with `su`, so build output belongs to the caller. A root-owned
mount (rootless Docker/Podman) builds as container root. A non-root owner with
group 0 keeps `nonroot`'s own group, and the build fails if the image has no
`nonroot` user. Started with `--user`, it needs a writable `/app`.

## Tests

```sh
images/_shared/tests/entrypoint-args.test.sh   # host, no container
images/build-go/tests/smoke.sh [IMAGE]         # build, test, test-only on the full-repo fixture
```
