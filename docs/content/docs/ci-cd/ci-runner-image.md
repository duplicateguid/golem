+++
title = "CI runner image (golem-runner)"
description = "The CI runner image bakes aqua and the pinned toolchain from the toolchain manifest, with a preflight smoke test that gates publication."
icon = "deployed_code"
date = "2026-08-14T00:00:00+00:00"
lastmod = "2026-12-16T00:00:00+00:00"
draft = false
toc = true
weight = 422
+++

`golem-runner` is the Golem build-and-release container — the image build and
release workloads are intended to run inside. In CI the Golem preflight **fails
fast** when a required tool is missing or outside the version range the CLI
supports, and Golem **never installs tools** — so the runner image must ship the
[pinned toolchain](../aqua-manifest/) **before or with** the CLI release
that needs it. The image installs that toolchain with
[aqua](https://aquaproj.github.io) at build time. This page documents what the
image must contain, how it is built, and how to rebuild it when the toolchain
changes.

> **This is not the image every workflow runs in.** GitHub Actions jobs that
> declare only `runs-on: ubuntu-latest` and no `container:` key execute on
> the runner's own image, not in `golem-runner`. That includes this
> repository's own `build_golem` job. What makes those jobs work is the
> [operation-scoped required-tool gate](../mandatory-tool-preflight/) — a command is only
> required to have the tools its own operation needs — not the contents of this
> image. Check for a `container:` key before assuming a pipeline gets these tools.

- **Dockerfile:** `containers/golem-runner/Dockerfile`
- **Smoke test:** `containers/golem-runner/tests/smoke.sh`
- **Staleness gate:** `containers/golem-runner/tests/verify-manifest-current.sh`

## What the image must contain

The required-tool gate is [scoped per operation](../mandatory-tool-preflight/): a command
requires only the tools its own operations need. So what a runner
image must hold is **the union of the tools its CI jobs actually run**: the
required tools of those operations, looked up in the
[required-tool table](../mandatory-tool-preflight/#what-it-checks) (and mirrored in
the operation tags of [`aqua.yaml`](../aqua-manifest/#current-membership)), plus
whatever else those commands call. The preflight does not check the latter
(docker, helm, kubectl, gh, hauler), so a missing one fails at the call, not up
front. An image that only runs `gol build go` needs `task`, `mintaka` and
docker; it does not need `kubectl`, `helm` or `hauler`.

`golem-runner` is the general-purpose Build And Release Container: its
consumers build, test, generate SBOMs, scan, package charts, deploy,
publish and resolve versions. That union is currently every package in the
manifest, which is why the image bakes both tiers. That is a consequence of what
the image is for, not a rule: a new tool belongs in this image only if a command
its consumers run needs it, and a narrower-purpose image should bake only its
own union.

## Bake *with* aqua (single source of truth)

The image build runs `aqua install` against the
[toolchain manifest](../aqua-manifest/) (`projects/golem-tools/manifest/aqua.yaml`,
with its `registry.yaml` and `aqua-policy.yaml`), staged into the build context
by the root taskfile's `stage-artifacts` task alongside the `gol` binary.
Tools are therefore baked (fast, offline-capable, deterministic) with a **single
source of truth** for exact versions. The CLI itself does not read the manifest;
it checks its required tools against its own supported ranges, and a repository
guard keeps every required pin inside those ranges, so the image can never bake a version
the CLI rejects. At runtime the preflight finds everything present and in range
and does nothing (the "near-zero when satisfied" budget).

> **Two staging entry points, and only one of them is the generic task.**
> `gol build images <name>` runs the **per-image** `stage-artifacts-<name>`
> task *instead of* `stage-artifacts` (`cmd/build/images.go`).
> `stage-artifacts-golem-runner` therefore delegates to `stage-artifacts`, so
> both entry points stage the identical files. Without that delegation,
> building the image by name leaves the build context empty and the build fails
> on `COPY ./gol`.

Baking manually (apt/curl) or installing at runtime in CI were both rejected:
the former reintroduces version drift; the latter makes every pipeline run
network-dependent and re-downloads identical pinned binaries.

## What the image provides

| Concern | How |
| --- | --- |
| aqua | Installed via the pinned `aqua-installer` into `AQUA_ROOT_DIR=/opt/aqua` (checksum + cosign verified). |
| Toolchain | `aqua install --all --exclude-tags private` bakes the public tools of both [tiers](../aqua-manifest/#tiers) at their pinned versions — every one of them, because the image serves every operation (see [above](#what-the-image-must-contain)). That command exits 0 even when a package fails to resolve, so it is the [smoke test](#smoke-test), not the install, that guarantees the tools are present. |
| `PATH` | `ENV PATH=/opt/aqua/bin:$PATH` so aqua-pinned tools win resolution ahead of the base image's own copies (for example the manifest's helm v4.3.1 over the base image's floating helm v4). Golem never edits `PATH` or shell profiles itself. |
| aqua config | The manifest is baked into `/opt/aqua/config/` (`aqua.yaml`, `registry.yaml`, `aqua-policy.yaml`). `AQUA_GLOBAL_CONFIG=/opt/aqua/config/aqua.yaml` points aqua at it and `AQUA_POLICY_CONFIG=/opt/aqua/config/aqua-policy.yaml` allowlists the [Golem registry](https://github.com/duplicateguid/golem/blob/main/projects/golem-tools/manifest/README.md), so `aqua which` / `aqua install` work with no `aqua.yaml` in the mounted repository. |
| Golem config | The image exports `XDG_CONFIG_HOME=/opt/config`, so Golem uses `/opt/config/golem` by default (see the [platform defaults](../../configuration/config-yaml/#file-location)); `GOLEM_CONFIG_DIR` or `--config` override it. `/opt/config` is baked root-owned `0755`; `/opt/config/golem` is not baked (its `config.yaml` can hold cluster credentials), so the first root `gol` command that writes there creates it (the image's default user is root; the directory is root-owned `0700`) and a non-root user falls back to `~/.config/golem`. The manifest is deliberately **not** under Golem's config dir. |
| Tools beyond aqua | `apk add` installs `openssh-keygen` and `coreutils` so scripts that relied on Ubuntu CI's `ssh-keygen` and GNU `timeout` keep working (the BusyBox `timeout` rejects `--kill-after`); the build asserts `ssh-keygen` exists and `timeout` is GNU. The Sonar scanner's `gpg`, `gpg-agent`, `gnupg-dirmngr` and Info-ZIP `unzip` are installed the same way. |
| Non-root | Everything under `/opt` is world-readable (`chmod -R a+rX`); the smoke test runs — and the build self-checks — as a non-root user. `AQUA_DISABLE_TRACKING=true` stops aqua shims warning on stderr that they cannot write their last-used timestamp under the read-only `/opt/aqua/metadata`; that tree is deliberately not made world-writable. The image also warms aqua's registry cache as root at build time (every baked shim is resolved once), so non-root shims do not try to rewrite it; this relies on the manifest using canonical package names such as `kubernetes/kubernetes/kubectl`. Known limitation: a repo with its own `aqua.yaml` uses a separate cache and may still warn for non-root users. |

### mintaka is special (private, token-gated)

`mintaka` is a **required** tool but lives in the **private** repo
`duplicateguid/mintaka`, so aqua needs `AQUA_GITHUB_TOKEN` to download it. In
`aqua.yaml` it carries an extra non-tier `private` tag (ignored by tier
resolution) purely so the image build can separate it:

- Public tools bake with `--exclude-tags private` — **no token
  required**, and a failure fails the build. The optional `aqua_github_token`
  secret is also used by the public install when present, to authenticate
  `gh attestation verify` and avoid GitHub API rate-limit 403s; builds
  without it still work.
- mintaka bakes with `--tags private` using a BuildKit secret (never an
  `ARG`/`ENV`, which would bake the token into an image layer):
  ```bash
  docker build --secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN ...
  ```

#### Two gates, because one silent skip shipped a broken image

The bake used to be *unconditionally* soft: no token meant a `WARNING` and an
image that shipped without mintaka, on the assumption that "it will install on
first authenticated run". The publishing pipeline passed no token, so **every**
published image took that branch — and the assumption was wrong for the only
environment that matters. In CI there is no `AQUA_GITHUB_TOKEN` at runtime
either, so the deferred install is an *unauthenticated* GitHub API call that
403s on a shared runner IP. (The same trap as an unpinned `AQUA_VERSION`, one
layer down.) Two independent gates now close it:

**1. Golem refuses to build without the secret in CI.** The Dockerfile declares

```dockerfile
LABEL golem.required-secrets="aqua_github_token"
```

`gol build images` parses every `--mount=type=secret,id=<id>` in a Dockerfile
and forwards each from its conventional environment variable
(`aqua_github_token` → `AQUA_GITHUB_TOKEN`). Ids named in
`golem.required-secrets` are mandatory: in CI, a missing value aborts the build
*before docker runs*, with a message naming the image, the id and the variable.
Outside CI it is a warning — building without the private tooling is a
deliberate developer affordance. A secret the Dockerfile never mounts is a hard
error in both, so a typo in the label cannot pose as an enforced gate.

**2. The build itself fails rather than warns.** `--build-arg GOLEM_IMAGE_MODE`:

| `GOLEM_IMAGE_MODE` | Behavior |
| --- | --- |
| `auto` (default) | Published iff the secret is present. Token ⇒ mintaka MUST bake; no token ⇒ skipped, image marked not publishable. |
| `published` | Secret **required**. No token, or a failed install, **fails the build**. |
| `local` | Never require mintaka, even with a token. |

`gol build images` passes `GOLEM_IMAGE_MODE=published` for every CI build of
a Dockerfile that declares the ARG. Dockerfiles that do not declare it never see
it, so this cannot warn about an unused build argument in consumer repos.

That explicit pass is load-bearing, not decorative. BuildKit deliberately
excludes a secret's *content* from the layer cache key — that is what keeps
secrets out of the cache — but it means a `RUN` step which behaves differently
with and without a secret has one cache key for both outcomes. On a persistent
builder (a self-hosted runner, a developer daemon) a tokenless local build's
mintaka-less layer can therefore be reused verbatim by a publishing build of
`auto`, resurrecting this exact defect with a green build. Making the mode a
build arg puts it in the cache key, so a CI build can never reuse a local one's
layer.

`aqua install` exiting 0 is not proof the payload landed, so the step also
asserts `aqua which mintaka` resolves an executable file before writing the
`/opt/aqua/.mintaka-baked` marker.

The mode is written to `/opt/aqua/.image-mode` **before** the install is
attempted, so it records what the image *claims to be* independently of whether
the bake worked. That is what the smoke test keys off.

## Smoke test

`tests/smoke.sh` (installed in the image as `golem-runner-smoke`) mirrors the
`bin` → aqua container smoke pattern from
[`duplicateguid/linux-workstation-docs`](https://github.com/duplicateguid/linux-workstation-docs)
(`scripts/test/wsl-container-smoke.sh`). As a **non-root** user it asserts:

1. it is not running as root;
2. aqua is on `PATH` and runnable;
3. the baked `aqua.yaml`/`registry.yaml` are present (under `/opt/aqua/config`,
   or wherever `AQUA_GLOBAL_CONFIG` points);
4. every public tool of both tiers resolves through `/opt/aqua/bin` to an
   executable pinned binary (for a required tool the report shows core's
   supported range beside the pin);
5. mintaka is present **whenever the image claims to be published** — see below;
6. tools resolve with **no network** (re-checked inside a network namespace via
   `unshare` when available) and `gol` is runnable;
7. `gol preflight --check` passes — the same full-table, version-range gate
   consumers run — whenever the image claims to be published. It covers mintaka,
   so an image that is not publishable skips it, exactly like check 5;
8. with no `--config` or `GOLEM_CONFIG_DIR`, `gol` resolves its default
   config directory without error: as root it selects a writable
   `/opt/config/golem`; as a non-root user it falls back to
   `~/.config/golem`. `/opt/config` must be root-owned `0755`. The check uses a throwaway
   `HOME` and removes any config directory it created;
9. an aqua-pinned tool (`jq --version`) writes **nothing to stderr** as the
   invoking user. The image sets `AQUA_DISABLE_TRACKING=true` so a non-root
   user's shim does not try to record a last-used timestamp under the
   read-only `/opt/aqua/metadata` and warn about it; the Dockerfile
   also fails the build if the pinned aqua is older than v2.63.0, the first
   release that honours the variable;
10. `ssh-keygen` can generate an ed25519 key, `timeout --kill-after=1 1 true`
    succeeds, and `timeout --version` reports GNU coreutils. Ubuntu CI runners
    provide both and repo taskfile targets rely on them, but BusyBox `timeout`
    rejects `--kill-after`.

Check 4 has two lists. The **required** one is not kept in the script. It comes
from `gol preflight --list-mandatory` run against the `gol` binary baked
into the image — `<binary>\t<range>\t<public|private>` per line — so it is derived
from the required-tool table compiled into that binary, minus the `private`
tools. A repository guard keeps that table's binaries identical to the
manifest's required tier, so adding or removing a required tool changes what the
smoke test checks without anyone editing it. A CLI that cannot
produce the list fails the test rather than checking nothing.

The **optional** one is `OPTIONAL_PUBLIC_CMDS` in the script, because core does
not check those tools and so cannot list them. A repository guard
(`tests/integration/runner_smoke_test.go`) keeps it equal to the public
`optional` packages of the manifest.

`gol` is run against a throwaway config dir with auto-update disabled, so the
test never touches a real configuration and never swaps in a different CLI.

A process that already has no network (only `lo`, plus any placeholder tunnel
devices that are down, as under `docker run --network=none`) counts as offline
too, so the checks need no `unshare` there. Docker's default seccomp profile
usually blocks `unshare` inside a container anyway. When neither holds, checks 5
and 6 fall back to running **with** network, and say so: the success lines read
"offline sandbox unavailable — not proof of a baked payload" and "offline
resolution NOT checked" instead of claiming an offline run. Pass
`--require-offline` to make that fallback a failure instead.

### Why check 5 is not gated on the bake marker

It used to be. `check_mintaka` ran only `if [ -f /opt/aqua/.mintaka-baked ]` —
but that marker is written *only when the bake succeeded*. Gating the assertion
on the very condition that can fail makes it unfalsifiable: a published image
with no mintaka reported `SMOKE TEST PASSED`, shipped, and 403'd in every
consumer pipeline. This is the same weakness as the presence-only required-tool
gate.

It now requires mintaka when `/opt/aqua/.image-mode` reads `published` (or when
invoked with `--require-mintaka`), and the marker's *absence* is then a
failure rather than a reason to skip.

It also asserts mintaka **runs**, not merely that it resolves. Every tool in the
image is the same `aqua-proxy` shim, so `command -v mintaka` succeeds whether or
not the payload was ever downloaded — the shim just installs it over the network
on first use, which is the failure being tested for. Running it inside the
offline namespace distinguishes a baked payload from a shim that will phone
home.

It runs twice: as a **build-time gate** (`golem-runner-smoke --build`, as
`USER 65532`, then `golem-runner-smoke --config-dir-only` as root, the user the
entrypoint runs as) so a broken bake fails `docker build`, and in CI against the image
just built, before it is published (see [CI wiring](#ci-wiring)). By hand:

```bash
docker run --rm --user 65532:65532 --entrypoint golem-runner-smoke <image>

# strongest form — --network=none supplies the offline guarantee, and
# --require-offline fails rather than silently skipping it if it is missing:
docker run --rm --network=none --user 65532:65532 --entrypoint golem-runner-smoke <image> \
  --require-mintaka --require-offline
```

## Staleness gate

`tests/verify-manifest-current.sh <image-ref>` runs on the CI host (repo checked
out) and diffs the manifest **baked into the image** against the **canonical
source of truth** in the repo. A stale image (manifest changed but image not
rebuilt) fails with a clear *"runner image is out of date"* message so CI blocks
publication:

```bash
containers/golem-runner/tests/verify-manifest-current.sh <image-ref>
```

It checks three things: the baked `aqua.yaml`, the baked `registry.yaml`, and the
**version of aqua itself** — the last against
`projects/golem-tools/manifest/aqua-version.txt`, which is the single source of
truth for aqua's version (see
[aqua onboarding](../aqua-onboarding/#which-aqua-version-gets-installed)). The Dockerfile's
`ARG AQUA_VERSION` has to be a literal because `docker build` cannot run a script
to resolve it, so it is the one site that can drift; this gate catches an image
that was never rebuilt after a version bump.

Its cheaper counterpart, `.github/scripts/check-aqua-version-drift.sh`, compares
the Dockerfile's `ARG AQUA_VERSION` against that same file statically. It
needs no image and no Docker, so it runs on **every PR** from the `build_golem`
workflow and catches the drift before it is ever built.

## CI wiring

`.github/workflows/build_docker.yml` builds every image with `gol build
images`, then — before `gol publish images` runs, and on pull requests too —
the **Verify golem-runner image** step runs both gates against the image it
just built:

```bash
containers/golem-runner/tests/verify-manifest-current.sh "$image"
docker run --rm --network=none --user 65532:65532 --entrypoint golem-runner-smoke "$image" \
  --require-mintaka --require-offline
```

A CI build is always a publishing build, so `--require-mintaka` holds it to the
full required set, including `gol preflight --check`. `--network=none` runs the smoke
test with no network even though Docker's default seccomp profile denies the
`unshare` sandbox, and `--require-offline` fails the gate rather than degrading
to an online run, so the baked payload is proven offline on every build. Either gate failing
stops the job, so a stale or broken runner image is never published.

`TestBuildDockerVerifiesRunnerImageBeforePublish` pins this step: it must run
whenever an image is built, must not tolerate its own failure, must come before
**Publish Docker images**, and must run both gates with all three flags.

## Rebuild procedure

Rebuild and republish `golem-runner` whenever the
[toolchain manifest](../aqua-manifest/) changes (a tool added, removed, or
version-bumped), or whenever the pinned aqua version
(`projects/golem-tools/manifest/aqua-version.txt` and `ARG AQUA_VERSION` in the
Dockerfile) changes.

Renovate proposes those bumps: the manifest's packages and registry ref, every
`ARG … # renovate: depName=…` line in the Dockerfile, and `aqua-version.txt`
grouped with `ARG AQUA_VERSION`, so the two aqua pins always arrive in one pull
request. The [toolchain manifest](../aqua-manifest/#how-pins-get-bumped) page lists
what is tracked and grouped. A Renovate pull request rebuilds and verifies the
image in CI like any other change (see [CI wiring](#ci-wiring)). A proposal that
leaves core's range fails the range guard before the image is built.

To rebuild by hand:

1. Build the CLI and stage artifacts so the current `aqua.yaml`,
   `registry.yaml` and `aqua-policy.yaml` land in the build context:
   ```bash
   task build            # builds the CLI and runs stage-artifacts
   ```
2. Build the image, passing the mintaka token as a secret so mintaka is baked:
   ```bash
   AQUA_GITHUB_TOKEN=<token> \
   docker build \
     --secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN \
     -t <registry>/golem-runner:<tag> \
     containers/golem-runner
   ```
   The build self-gates on `golem-runner-smoke --build`.
3. Verify and publish:
   ```bash
   containers/golem-runner/tests/verify-manifest-current.sh <registry>/golem-runner:<tag>
   docker run --rm --user 65532:65532 --entrypoint golem-runner-smoke <registry>/golem-runner:<tag>
   ```

> **Sequencing:** roll the rebuilt image out **before or with** any CLI release
> that adds a required tool or raises a range minimum, or that starts calling a
> tool the image does not bake. Because the preflight
> fails fast in CI on a missing or out-of-range tool, an old runner image would
> break every pipeline the moment the CLI ships. Bumping a pin *within* its range
> needs no such coordination.
