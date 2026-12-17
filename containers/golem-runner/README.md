# golem-runner

The Golem runner: the CI build-and-release container that pipelines run
inside. It bakes [aqua](https://aquaproj.github.io) and the **pinned
toolchain**, required and optional tools alike, from the Golem toolchain manifest in
[`projects/golem-tools/manifest`](../../projects/golem-tools/manifest/README.md). The CLI does not embed that manifest: it declares the version range
it supports per required tool, and a repo guard keeps every required pin baked
here inside those ranges. The manifest is baked into `/opt/aqua/config`
(`AQUA_GLOBAL_CONFIG` / `AQUA_POLICY_CONFIG`), never into Golem's config dir,
which holds the user's configuration only.

## Base image

The Dockerfile is a multi-stage build on public upstreams only, so it builds
with no credentials (mintaka aside, see below). Every `FROM` is pinned by its
multi-arch index digest:

- the final stage is `cgr.dev/chainguard/wolfi-base`, plus `bash`, `curl`,
  `git`, `aws-cli-v2` and Python from Wolfi packages;
- `semgrep` is installed with pip from the hash-pinned `semgrep.lock`
  (`--require-hashes --no-deps`) into `/opt/semgrep` in a
  `cgr.dev/chainguard/python:latest-dev` stage and copied in; only
  `/opt/semgrep/bin/semgrep` is linked onto `PATH`. `PYTHON_VERSION` must match
  that stage's Python minor version, and the build runs `semgrep --version` and
  `aws --version` to prove it. No renovate manager covers the lock: bump it by
  hand with the command in the Dockerfile;
- semgrep's log and settings files go to `/tmp/.semgrep` (the default under
  `/opt/config` is not writable by a non-root user), with metrics and the
  version check off;
- every pinned tool (task, docker CLI, syft, grype, helm, kubectl, jq, yq, gh,
  hauler) comes from the aqua bake described here.

## Golem config directory

The image exports `XDG_CONFIG_HOME=/opt/config`, so with no `--config` or
`GOLEM_CONFIG_DIR` Golem uses **`/opt/config/golem`**.

- `/opt/config` is baked empty, root-owned `0755`.
- `/opt/config/golem` is **not** baked: its `config.yaml` can hold cluster
  credentials, so it must never be world-writable. The image's default user is
  root, so the first root `gol` command that writes there creates it,
  root-owned `0700`.
- A non-root user cannot create it, so Golem falls back to `~/.config/golem`
  and warns. Pass `--config` or `GOLEM_CONFIG_DIR` to choose a directory.

Full documentation: **docs → CI/CD → [CI runner image](../../docs/content/docs/ci-cd/ci-runner-image.md)**.

## Toolchain beyond aqua

The image is the toolchain: CI runs no runtime installs and has no sudo, so
every tool a job needs has to be in the image. Beyond the aqua-pinned toolchain
it installs, via `apk`:

- `gpg`, `gpg-agent`, `gnupg-dirmngr` and Info-ZIP `unzip`: the Sonar scanner
  action's signature verification and extraction.
- `openssh-keygen` and `coreutils`: `ssh-keygen` for scripts that
  generate keys, and GNU `timeout`, because the BusyBox applet rejects GNU
  options such as `--kill-after`. The build fails if `ssh-keygen` is missing or
  `timeout` is not GNU, and the smoke test checks both as a non-root user.

## Non-root behaviour

**Quiet aqua shims.** `/opt/aqua` is only `a+rX`, so a non-root user's
aqua shim cannot write its "last used" timestamp and used to print
`WRN update the last used datetime ... permission denied` to stderr, corrupting
any captured `2>&1` output (for example `jq`'s). The image sets
`AQUA_DISABLE_TRACKING=true` (aqua ≥ v2.63.0; the build fails if the pinned aqua
is older). `/opt/aqua/metadata` is deliberately not made world-writable.

A second source of the same noise is aqua's registry cache
(`/opt/aqua/registry-cache`). The Dockerfile resolves every baked shim as root at
build time to warm it. That only works if the manifest names each package by its
canonical registry name: aqua saves the cache under the canonical name but looks
it up by the name in `aqua.yaml`, so the alias `kubernetes/kubectl` always missed
and rewrote the cache (the manifest uses `kubernetes/kubernetes/kubectl`). Smoke
check 9 runs `aqua which` for every baked public tool as a non-root user and fails
on any stderr.

Known limitation: a repository with its own `aqua.yaml` uses a separate registry
cache that is not warmed, so non-root shims there may still warn.

## Layout

| Path | Purpose |
| --- | --- |
| `Dockerfile` | Installs aqua into `/opt/aqua`, bakes the toolchain via `aqua install`, wires `PATH`/config, and self-gates on the smoke test as a non-root user. |
| `tests/smoke.sh` | In-image smoke test (`golem-runner-smoke`): asserts aqua + every baked public tool (mandatory and optional) resolve, offline, as a non-root user, and that the default config directory resolves as described below, and that aqua shims print nothing to stderr for the invoking user, and that `ssh-keygen` and GNU `timeout` work, and that `semgrep` runs as the invoking user. `--config-dir-only` runs just that check (the build runs it as root). |
| `tests/verify-manifest-current.sh` | Host-side staleness gate: fails if the manifest or aqua baked into an image has drifted from `projects/golem-tools/manifest` (incl. `aqua-version.txt`). |
| `aqua.yaml`, `registry.yaml`, `aqua-policy.yaml`, `gol` | Staged (git-ignored) into the build context by the root taskfile's `stage-artifacts` task, the manifest files from `projects/golem-tools/manifest`. `stage-artifacts-golem-runner` delegates to it, so `gol build images golem-runner` stages the same four files. |

## Build

```bash
task build            # builds the CLI + stages aqua.yaml/registry.yaml/aqua-policy.yaml/golem here

AQUA_GITHUB_TOKEN=<token> \
docker build \
  --secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN \
  -t <registry>/golem-runner:<tag> \
  containers/golem-runner
```

`gol build images` passes that secret for you: the Dockerfile mounts
`aqua_github_token` and declares it mandatory via
`LABEL golem.required-secrets`, so in CI Golem refuses to build at all unless
`AQUA_GITHUB_TOKEN` is set.

### `GOLEM_IMAGE_MODE` — publishable vs. local

`AQUA_GITHUB_TOKEN` bakes the private `mintaka` tool. Whether its absence is
fatal is decided by `--build-arg GOLEM_IMAGE_MODE`:

| `GOLEM_IMAGE_MODE` | Behavior |
| --- | --- |
| `auto` (default) | Published iff the secret is present. Token ⇒ mintaka MUST bake; no token ⇒ skipped, and the image is marked not publishable. |
| `published` | The secret is **required**. No token, or a failed install, **fails the build**. |
| `local` | Never require mintaka, even with a token. |

`gol build images` passes `GOLEM_IMAGE_MODE=published` automatically for any
CI build of a Dockerfile that declares the ARG, so a publishing build never
depends on `auto` guessing right. That matters for a non-obvious reason: BuildKit
deliberately keeps a secret out of the layer cache key, so a tokenless local
build and a publishing build of `auto` produce the *same* key. On a persistent
builder the local build's mintaka-less layer would be reused by the publishing
build — the original defect, restored by cache. Passing the mode explicitly makes
it part of the key.

The mode is written to `/opt/aqua/.image-mode` **before** the bake is attempted,
and `smoke.sh` requires mintaka whenever it reads `published` there. Do not
re-couple that assertion to the `/opt/aqua/.mintaka-baked` success marker: a
check gated on the thing that can fail cannot fail, which is how an image
shipped with no mintaka and passed its own smoke test.

> **Never left to install at runtime.** In CI there is no `AQUA_GITHUB_TOKEN`
> either, so a deferred install is an *unauthenticated* call to a private repo
> that 403s on shared runner IPs. The payload has to be in the image.

## Verify (publication gate)

`--entrypoint` is required: the image's entrypoint is bash, so passing
`golem-runner-smoke` as the command only sources the script, which runs nothing
and exits 0.

```bash
containers/golem-runner/tests/verify-manifest-current.sh <registry>/golem-runner:<tag>
docker run --rm --user 65532:65532 --entrypoint golem-runner-smoke <registry>/golem-runner:<tag>

# assert mintaka regardless of what the image claims to be:
docker run --rm --network=none --user 65532:65532 --entrypoint golem-runner-smoke \
  <registry>/golem-runner:<tag> --require-mintaka

# also fail, rather than degrade to an online run, if the checks could not run
# without network (--network=none provides that even where unshare is blocked):
docker run --rm --network=none --user 65532:65532 --entrypoint golem-runner-smoke \
  <registry>/golem-runner:<tag> --require-mintaka --require-offline
```

Rebuild and republish whenever `projects/golem-tools/manifest` changes — see the full docs for the
sequencing requirement relative to the CLI release.
