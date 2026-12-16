# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
#
# golem-runner — the Golem build-and-release container (CI runner).
#
# ── aqua-baked toolchain ────────────────────────────────────────
# The image bakes aqua AND the pinned toolchain (both the required and the
# optional tier) from the Golem toolchain manifest in projects/golem-tools/manifest (staged into
# this build context next to the `gol` binary by the root taskfile's
# `stage-artifacts` task). Core does not embed or read that manifest: it
# declares the version RANGE it supports per tool
# (projects/golem/internal/preflight/toolreq), and a repo guard
# (tests/integration/guard_toolchain_manifest_ranges_test.go) keeps every
# required-tier pin inside core's range. At runtime Golem's preflight then finds
# every required tool already present and in range and does nothing (the
# "near-zero when satisfied" budget), making CI runs fast, offline and
# deterministic. Rebuild the image whenever the manifest changes — see
# containers/golem-runner/README.md and the smoke test under ./tests.
#
# Multi-stage on public, credential-free upstreams only. Every FROM is pinned by
# its multi-arch index digest. The pinned toolchain (task, docker CLI, syft,
# grype, helm, kubectl, jq, yq, gh, hauler) comes from the aqua bake below; the
# final stage adds only what aqua does not manage (bash, curl, git, aws-cli-v2
# and semgrep).

# semgrep: there is no free semgrep image, so it is installed with pip into a
# virtualenv that the final stage copies. The final stage installs the same
# Python minor version (PYTHON_VERSION), so the venv's interpreter link resolves.
FROM cgr.dev/chainguard/python:latest-dev@sha256:8aa291043c782ef184f3a7a1a68ce5c61f39d9e5b6d260d5dcb811a67c45e4b4 AS semgrep
# semgrep and its dependencies are pinned with hashes in semgrep.lock. No renovate manager covers it: bump it by hand,
# regenerating the lock in this stage's image (pip install uv) with the new version:
#   echo 'semgrep==<version>' | uv pip compile - --universal --python-version 3.15 --generate-hashes --no-annotate -o semgrep.lock
USER root
COPY ./semgrep.lock /tmp/semgrep.lock
RUN python -m venv /opt/semgrep && \
    /opt/semgrep/bin/pip install --no-cache-dir --require-hashes --no-deps -r /tmp/semgrep.lock && \
    /opt/semgrep/bin/semgrep --version

FROM cgr.dev/chainguard/wolfi-base:latest@sha256:cfff18f50a493b2187d38f35387a4ba2c906ecbc9fc80c3434fdb526837ed063

# Must match the Python minor version of the semgrep stage above.
ARG PYTHON_VERSION=3.15

RUN apk add --no-cache bash curl git aws-cli-v2 "python-${PYTHON_VERSION}"

COPY --from=semgrep /opt/semgrep /opt/semgrep
# Only semgrep goes on PATH: the whole venv bin directory would shadow the system python3 and pip.
RUN mkdir -p /usr/local/bin && ln -s /opt/semgrep/bin/semgrep /usr/local/bin/semgrep

# semgrep's default log and settings files live under XDG_CONFIG_HOME (/opt/config, root-owned), which a non-root user
# cannot write, so they go to /tmp. Metrics and the version check stay off so a scan never waits on semgrep.dev.
ENV SEMGREP_LOG_FILE=/tmp/.semgrep/semgrep.log \
    SEMGREP_SETTINGS_FILE=/tmp/.semgrep/settings.yml \
    SEMGREP_SEND_METRICS=off \
    SEMGREP_ENABLE_VERSION_CHECK=0

# Fail the build if the venv does not run on this stage's Python (PYTHON_VERSION mismatch) or aws is broken.
RUN semgrep --version && aws --version && rm -rf /tmp/.semgrep

ARG WORKDIR=/app
WORKDIR ${WORKDIR}

# Needs elevated privileges to run because we mount the repo
USER root

# ── aqua + toolchain layout ──────────────────────────────────────────────────
# aqua's root (binaries + registry cache) and its baked config directory
# both live under /opt/aqua so they are world-readable and usable by a NON-ROOT
# user: no sudo, no dependence on $HOME.
#
#   AQUA_ROOT_DIR        aqua installs pinned tools under here; ${AQUA_ROOT_DIR}/bin
#                        is put on PATH so aqua-pinned tools win resolution ahead
#                        of any other copy on PATH.
#   XDG_CONFIG_HOME      selects /opt/config for XDG-aware tools, Golem
#                        included: with no --config or GOLEM_CONFIG_DIR,
#                        Golem uses /opt/config/golem. /opt/config is baked
#                        root-owned 0755 below; /opt/config/golem is NOT baked
#                        (its config.yaml can hold cluster credentials, so it
#                        must never be world-writable). The image's default
#                        user is root, so the first root golem run creates it,
#                        root-owned 0700; a non-root user cannot, so
#                        Golem falls back to ~/.config/golem with a warning.
#   AQUA_GLOBAL_CONFIG   points aqua at the baked aqua.yaml in /opt/aqua/config,
#                        so `aqua install` / `aqua which` resolve tools with no
#                        local aqua.yaml in the mounted repo.
#   AQUA_POLICY_CONFIG   the baked policy that allowlists the local `gol`
#                        registry.
#   AQUA_DISABLE_TRACKING  stops aqua recording a "last used" timestamp under
#                        /opt/aqua/metadata each time a shim runs. That tree is
#                        root-owned and only a+rX, so a non-root user's every
#                        `jq` printed `WRN update the last used datetime ...
#                        permission denied` to stderr and broke anything
#                        capturing `2>&1`. The timestamps only feed
#                        `aqua vacuum`, which this image never runs. Needs
#                        aqua >= v2.63.0 (asserted at build time below).
#                        /opt/aqua/metadata is deliberately NOT made
#                        world-writable: that is a bad trade in an image whose
#                        entrypoint is root, and timestamp files a root run
#                        created 0664 would re-trigger the warning for every
#                        other user. See
#                        https://aquaproj.github.io/docs/guides/vacuum/#disable-tracking
#
# The manifest deliberately lives under /opt/aqua/config, NOT under Golem's
# config dir (/opt/config/golem), which holds the user's configuration only and
# is never baked into the image.
ENV AQUA_ROOT_DIR=/opt/aqua \
    XDG_CONFIG_HOME=/opt/config \
    AQUA_GLOBAL_CONFIG=/opt/aqua/config/aqua.yaml \
    AQUA_POLICY_CONFIG=/opt/aqua/config/aqua-policy.yaml \
    AQUA_DISABLE_TRACKING=true \
    PATH=/opt/aqua/bin:$PATH

# aqua-installer performs aqua's built-in checksum + cosign verification of the
# aqua binary. Pin both the installer and the aqua version for a deterministic,
# reproducible bake.
#
#   AQUA_INSTALLER_VERSION  the aqua-installer release the workflows' aqua
#                           installer steps also use. Kept in step by review.
#   AQUA_VERSION            MUST equal projects/golem-tools/manifest/aqua-version.txt,
#                           the one aqua pin (core no longer bootstraps aqua).
#                           `docker build` cannot read that file, so this stays a
#                           literal — and because a literal drifts silently, it
#                           is gated twice: .github/scripts/check-aqua-version-drift.sh
#                           compares this line against the file on every PR, and
#                           containers/golem-runner/tests/verify-manifest-current.sh
#                           compares the aqua baked into a candidate image
#                           against it and fails the image as out of date on
#                           mismatch. Change the file, not this line alone.
#
# Pinning aqua's version is not cosmetic: unpinned, aqua-installer resolves
# "latest" via an unauthenticated GitHub API call that 403s on shared-IP CI
# runners.
ARG AQUA_INSTALLER_VERSION=v3.1.2 # renovate: depName=aquaproj/aqua-installer
ARG AQUA_VERSION=v2.66.1          # renovate: depName=aquaproj/aqua

# Install aqua itself into ${AQUA_ROOT_DIR}/bin. Download the installer to a
# file (rather than curl | bash) so failures are diagnosable and pipefail is a
# non-issue.
#
# The last step asserts the installed aqua is >= v2.63.0, the first release that
# honours AQUA_DISABLE_TRACKING. An older aqua ignores the variable and
# silently brings the permission-denied stderr noise back for non-root users, so
# a downgrade of AQUA_VERSION fails the build instead. `aqua --version` prints
# `aqua version 2.64.0 (<commit>)`.
RUN curl -sSfL \
      "https://raw.githubusercontent.com/aquaproj/aqua-installer/${AQUA_INSTALLER_VERSION}/aqua-installer" \
      -o /tmp/aqua-installer \
    && bash /tmp/aqua-installer -v "${AQUA_VERSION}" \
    && rm -f /tmp/aqua-installer \
    && aqua --version \
    && { aqua --version | awk '{ v = $3; sub(/^v/, "", v); split(v, p, "."); exit !(p[1] > 2 || (p[1] == 2 && p[2] >= 63)) }' \
         || { echo "ERROR: aqua must be >= v2.63.0 to honour AQUA_DISABLE_TRACKING; got AQUA_VERSION=${AQUA_VERSION}" >&2; exit 1; }; }

# Copy the toolchain manifest into aqua's baked config dir. These are staged
# into the build context from projects/golem-tools/manifest/{aqua.yaml,
# registry.yaml,aqua-policy.yaml} by the root taskfile's `stage-artifacts` task
# (mirroring how `gol` is staged below). All three land in ONE directory
# because aqua.yaml and aqua-policy.yaml name the local registry by a path
# relative to themselves (`path: registry.yaml`). aqua-policy.yaml (referenced
# by AQUA_POLICY_CONFIG above) allowlists the local `golem` registry so `aqua
# install` of the private mintaka is not rejected with aqua's code-002 "this
# package isn't allowed". See the layout note above for why this is not
# /opt/config/golem.
COPY ./aqua.yaml        /opt/aqua/config/aqua.yaml
COPY ./registry.yaml    /opt/aqua/config/registry.yaml
COPY ./aqua-policy.yaml /opt/aqua/config/aqua-policy.yaml

# Bake every PUBLIC tool in the manifest, required and optional alike.
# `--exclude-tags private` drops mintaka (the one private, token-gated
# package); everything else is public (hauler resolves through the local golem
# registry, the rest through aqua's standard registry). A GitHub token is still used when present:
# aqua verifies GitHub artifact attestations via the GitHub API, and the
# unauthenticated rate limit 403s on shared runner IPs. The same
# optional `aqua_github_token` BuildKit secret as the mintaka step below is
# mounted and exported (AQUA_GITHUB_TOKEN for aqua) for this RUN only — never
# an ARG/ENV. GITHUB_TOKEN/GH_TOKEN are exported explicitly as well so `gh` is
# authenticated even if aqua's AQUA_GITHUB_TOKEN->GITHUB_TOKEN fallback changes. Local
# builds without the secret still work, subject to the anonymous rate limit.
#
# This step does NOT guarantee the tools landed. `aqua install` logs a package
# it cannot resolve ("package isn't found in the registry") and still exits 0,
# so a green layer here can be missing a tool. The guarantee
# comes from the smoke test at the end of this file (`golem-runner-smoke
# --build`), which derives the required set from the golem binary itself
# (`gol preflight --list-mandatory`), adds its guarded list of the optional
# tools, and fails the build unless every public tool resolves to an executable
# pinned binary.
RUN --mount=type=secret,id=aqua_github_token,required=false \
    set -eu; \
    if [ -s /run/secrets/aqua_github_token ]; then \
      AQUA_GITHUB_TOKEN="$(cat /run/secrets/aqua_github_token)"; \
      GITHUB_TOKEN="$AQUA_GITHUB_TOKEN"; GH_TOKEN="$AQUA_GITHUB_TOKEN"; \
      export AQUA_GITHUB_TOKEN GITHUB_TOKEN GH_TOKEN; \
    fi; \
    aqua install --all --exclude-tags private; \
    unset AQUA_GITHUB_TOKEN GITHUB_TOKEN GH_TOKEN

# ── mintaka: the PRIVATE mandatory tool ──────────────────────────────────────
# duplicateguid/mintaka is a PRIVATE repo, so aqua needs AQUA_GITHUB_TOKEN to
# download it. It is passed as a BuildKit secret (never an ARG/ENV, which would
# bake the token into an image layer):
#
#   docker build --secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN ...
#
# `gol build images` forwards it automatically from AQUA_GITHUB_TOKEN, and
# LABEL golem.required-secrets below makes its absence FAIL a CI build rather
# than degrade it.
#
# GOLEM_IMAGE_MODE decides how strict this step is:
#
#   auto       (default) published iff the secret is present. A developer build
#              with no token skips mintaka; a build WITH a token must bake it.
#   published  the secret is REQUIRED. No token, or a failed install, fails the
#              build. This is the mode a publishing pipeline wants, and the mode
#              the negative test uses to prove the gate has teeth.
#   local      never require mintaka, even if a token is present.
#
# `gol build images` passes GOLEM_IMAGE_MODE=published for every CI build of
# an image that declares this ARG, so a publishing build never relies on `auto`
# guessing right. That is not belt-and-braces: a BuildKit secret is deliberately
# excluded from the layer cache key, so a tokenless local build and a publishing
# build of `auto` share one key. On a persistent builder the local build's
# mintaka-less layer would be reused verbatim by the publishing build — the
# original defect, restored by cache. Passing the mode makes it part of the key.

# The mode is recorded in /opt/aqua/.image-mode BEFORE the install is attempted,
# so it describes what the image CLAIMS to be, independently of whether the bake
# worked. The smoke test keys its mintaka assertion off that, not off the
# success marker — a check gated on the very thing that can fail reports green
# on a broken image, which is exactly how a runner image shipped without mintaka
# and 403'd in every consumer pipeline.
#
# Why this must be baked rather than left to install at runtime: in CI there is
# no AQUA_GITHUB_TOKEN either, so "it will install on first authenticated run"
# is an *unauthenticated* run that 403s on the shared runner IP. Same trap as
# the unpinned AQUA_VERSION above, one layer down.
#
# `aqua install` exiting 0 is not proof the payload landed, so the step also
# asserts the pinned binary exists and is executable. That absence is what
# turned every runtime invocation into a network install.
ARG GOLEM_IMAGE_MODE=auto

RUN --mount=type=secret,id=aqua_github_token \
    set -eu; \
    case "${GOLEM_IMAGE_MODE}" in \
      auto|published|local) : ;; \
      *) echo "ERROR: invalid GOLEM_IMAGE_MODE '${GOLEM_IMAGE_MODE}' (want: auto|published|local)" >&2; exit 2 ;; \
    esac; \
    token=''; \
    if [ -s /run/secrets/aqua_github_token ]; then \
      token="$(cat /run/secrets/aqua_github_token)"; \
    fi; \
    mode="${GOLEM_IMAGE_MODE}"; \
    if [ "$mode" = auto ]; then \
      if [ -n "$token" ]; then mode=published; else mode=local; fi; \
    fi; \
    echo "$mode" > /opt/aqua/.image-mode; \
    if [ "$mode" != published ]; then \
      echo "WARNING: mintaka not baked (GOLEM_IMAGE_MODE=${mode}); this image is NOT publishable."; \
      exit 0; \
    fi; \
    if [ -z "$token" ]; then \
      echo "ERROR: GOLEM_IMAGE_MODE=published but no aqua_github_token secret was mounted." >&2; \
      echo "       mintaka lives in the PRIVATE duplicateguid/mintaka and CANNOT install at" >&2; \
      echo "       runtime in CI (no token there either — the unauthenticated GitHub API 403s on" >&2; \
      echo "       shared runner IPs). Pass it:" >&2; \
      echo "         docker build --secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN ..." >&2; \
      exit 1; \
    fi; \
    AQUA_GITHUB_TOKEN="$token"; export AQUA_GITHUB_TOKEN; \
    aqua install --all --tags private; \
    unset AQUA_GITHUB_TOKEN; \
    mintaka_bin="$(aqua which mintaka)"; \
    [ -x "$mintaka_bin" ] || { echo "ERROR: aqua install succeeded but mintaka payload is missing at '${mintaka_bin}'" >&2; exit 1; }; \
    : > /opt/aqua/.mintaka-baked; \
    echo "mintaka baked into image: $mintaka_bin"

# Make the whole toolchain + its baked config (/opt/aqua/config) world-readable
# / traversable so a non-root user can resolve and run every baked tool.
#
# /opt/config is XDG_CONFIG_HOME, the parent of Golem's default config dir. It
# is baked empty, root-owned 0755, so the root entrypoint has a stable parent to
# create /opt/config/golem under, and a non-root user cannot create it there
# (and falls back to ~/.config/golem). Never bake /opt/config/golem itself.
#
# The same step warms aqua's registry cache as root. The first `aqua which`
# of a tool (which every shim invocation performs) writes
# ${AQUA_ROOT_DIR}/registry-cache/<config>.json; a non-root user cannot create
# that directory, so each shim run printed `WRN write a registry cache file ...
# permission denied` to stderr, the same noise AQUA_DISABLE_TRACKING removes for
# the last-used timestamps. Resolving every baked shim here caches the lookups
# read-only for non-root users. The manifest must name each package by its
# canonical registry name (kubernetes/kubernetes/kubectl, not the alias
# kubernetes/kubectl): aqua saves the cache under the canonical name but looks it
# up by the manifest name, so an alias always misses and rewrites the file.
# `aqua` itself is not a package shim.
RUN set -eu; \
    for shim in /opt/aqua/bin/*; do \
      cmd="$(basename "$shim")"; \
      [ "$cmd" = aqua ] && continue; \
      aqua which "$cmd" > /dev/null; \
    done; \
    chmod -R a+rX /opt/aqua && \
    mkdir -p /opt/config && \
    chown root:root /opt/config && \
    chmod 0755 /opt/config

# Sonar scanner toolchain contract.
#
# SonarSource/sonarqube-scan-action downloads the scanner CLI, verifies its detached
# OpenPGP signature, then extracts the zip. Each step needs a package that the action
# fails hard without:
#
#   gpg, gpg-agent   - `gpg --version` gates verification; without gpg-agent every
#                      invocation emits "can't connect to the gpg-agent".
#   gnupg-dirmngr    - the action imports SonarSource's public key from a keyserver
#                      (`gpg --recv-keys`), and GnuPG 2.x delegates all keyserver access
#                      to dirmngr. With gpg present but dirmngr absent the import fails
#                      with "keyserver receive failed: No dirmngr".
#   unzip            - must be Info-ZIP, not the busybox applet. The scanner zip bundles a
#                      JRE containing compressed symlinks; busybox unzip prints
#                      "compressed symlink is not supported" *and still exits 0*.
#
# All four are still installed explicitly: this image is the toolchain contract for
# Golem CI jobs, which run without sudo and refuse runtime tool installs, so the
# contract must not depend on what the base image happens to ship.
# Packages already present in the base resolve to a no-op.
#
# On Wolfi the gpg binary ships in a package named `gpg` (not `gnupg`) and dirmngr in
# `gnupg-dirmngr` (not `dirmngr`); `apk add gnupg` succeeds while leaving no gpg on PATH.
#
# The final checks fail the build rather than ship an image that silently breaks Sonar
# analysis; the grep guards against unzip resolving to the busybox applet.
RUN apk add --no-cache gpg gpg-agent gnupg-dirmngr unzip && \
    gpg --version > /dev/null && \
    dirmngr --version > /dev/null && \
    gpg-agent --version > /dev/null && \
    unzip -v | grep -q Info-ZIP

# Tools for CI scripts.
#
# Repo `taskfile` targets run by `gol build projects` are commonly written
# against an Ubuntu host, and CI installs nothing at runtime (no sudo), so the
# image ships two things the base lacks:
#
#   openssh-keygen   - `ssh-keygen`. Only the key tool is needed, not the full
#                      client. (On Wolfi it is a separate package from
#                      `openssh-client`.)
#   coreutils        - GNU `timeout`. The BusyBox applet rejects GNU options such
#                      as `--kill-after`, which scripts written against Ubuntu's
#                      coreutils use; it failed 11 checks of a shell regression
#                      suite.
#
# The final checks fail the build rather than ship an image that breaks those
# scripts; the `--version | grep -q GNU` guards against `timeout` resolving to the
# BusyBox applet, like the Info-ZIP guard on unzip above.
RUN apk add --no-cache openssh-keygen coreutils && \
    command -v ssh-keygen > /dev/null && \
    timeout --kill-after=1 1 true && \
    timeout --version | grep -q GNU

# Copy the golem CLI (staged by the root taskfile's `stage-artifacts` task).
COPY --chmod=755 ./gol /usr/bin/gol

# In-image smoke test: verifies aqua + the pinned toolchain of both tiers
# (required, derived from `gol preflight --list-mandatory`; optional,
# from the script's guarded list) resolve as a non-root user with no network and,
# for a publishable image, that `gol preflight --check` passes. Runnable against the published image in CI and, below, as a
# build-time self-check that gates publication.
COPY --chmod=755 ./tests/smoke.sh /usr/local/bin/golem-runner-smoke

# Build-time gate: run the smoke test as a NON-ROOT user so a regression in the
# bake (missing tool, broken PATH, unreadable file) fails the build itself, not
# just a later CI step.
USER 65532:65532
RUN golem-runner-smoke --build
# This runner image intentionally runs privileged: it bind-mounts the consuming
# repo and must manage its permissions, so the entrypoint stays root. The image
# is nonetheless proven usable as a non-root user by the smoke test above.
# hadolint ignore=DL3002
USER root

# The entrypoint runs as root, so prove the default config dir as root too:
# /opt/config/golem is selected and writable. The check
# removes the directory it created, so nothing is baked under /opt/config.
RUN golem-runner-smoke --config-dir-only

# We must add `git config --global --add safe.directory /app/repo` before the rest of the setup.
# e.g. if semgrep or some other tool, later runs git -C /app/repo ls-files -z --cached, git will recognize /app/repo
# as a trusted directory regardless of ownership differences between the host and the container.
# This is necessary because of Git's safe.directory security check (introduced in Git 2.35.2 for CVE-2022-24765)

RUN mkdir -p ${WORKDIR}/artifacts ${WORKDIR}/repo && \
    chmod -R 777 ${WORKDIR}/artifacts ${WORKDIR}/repo && \
    git config --global --add safe.directory ${WORKDIR}/repo

# This is a special image that is meant to be very flexible, so the entrypoint is just the bash shell
ENTRYPOINT ["/bin/bash"]

# OCI image labels — static metadata for the published image.
LABEL org.opencontainers.image.title="golem-runner"
LABEL org.opencontainers.image.description="Build And Release Container — CI runner with golem CLI, aqua-baked pinned toolchain, docker, helm, semgrep, and git tooling"
LABEL org.opencontainers.image.vendor="duplicateguid"
# Override the values inherited from the Chainguard base image.
LABEL org.opencontainers.image.url="https://github.com/duplicateguid/golem"
LABEL org.opencontainers.image.authors="duplicateguid"
LABEL golem.depends-on="golem"
# The BuildKit secret this Dockerfile mounts is MANDATORY for a CI/publishing
# build: without it mintaka is not baked and every consumer pipeline 403s trying
# to install it at runtime. `gol build images` reads this label and refuses
# to build in CI unless AQUA_GITHUB_TOKEN is set. See internal/builder/secrets.go.
LABEL golem.required-secrets="aqua_github_token"
# Dynamic labels (version, revision, source, created) are injected at
# build time via docker build --label flags to avoid cache busting.

# Always apply the version label last since it causes cache misses during the build process on each version change.
ARG   version=1.0.9999
ENV   GOLEM_RUNNER_VERSION=$version
LABEL version="$version"
