# syntax=docker/dockerfile:1
#
# build-pnpm: the pnpm/Node build image `gol build pnpm` runs in
# (builder.DefaultPnpmBuildImage). It builds
# locally as localhost/build-pnpm; `gol publish images --registry
# ghcr.io/duplicateguid/golem` gives it its published name.
#
# CLI contract: golem runs `--entrypoint sh <image> -c <pnpm install && ...>`
# as the host user with the project mounted at /app, so there is no wrapper and
# no privilege-dropping entrypoint. See images/build-pnpm/README.md.
#
# The base follows its tag, without a digest (the free Chainguard tier publishes
# no version tags), so a fresh build takes the newest base. To hold back a bad
# one, add its @sha256 digest to the ARG for a while.
# There is no free pnpm image.
ARG NODE_IMAGE=cgr.dev/chainguard/node:latest-dev

# ── builder: the pinned pnpm, fetched and verified by corepack ──────────────
FROM ${NODE_IMAGE} AS builder

USER root

# Move both together. The hash is the hex form of the release's npm
# dist.integrity; corepack refuses a download that does not match it.
ARG PNPM_VERSION=11.29.1
ARG PNPM_SHA512=c13adfdbf6ba9addb9714ca4dc9538819d49c16ed3f142ff1d509c259df825378f6884aa6c673b0c67ded5d08e7ca5e052393a4d638f72ef3981472989836c73

ENV COREPACK_HOME=/tmp/corepack \
    COREPACK_ENABLE_DOWNLOAD_PROMPT=0

RUN corepack install -g "pnpm@${PNPM_VERSION}+sha512.${PNPM_SHA512}" \
    && mkdir -p /out \
    && mv "${COREPACK_HOME}/v1/pnpm/${PNPM_VERSION}" /out/pnpm

# ── runtime ──────────────────────────────────────────────────────────────────
FROM ${NODE_IMAGE}

USER root

# Replace the base's own pnpm, so there is one pnpm and it is the pinned one.
# It is called directly, not through a corepack shim.
RUN apk del --no-network "$(apk info -qW /usr/bin/pnpm)"

COPY --from=builder /out/pnpm /usr/lib/node_modules/pnpm

# The store and pnpm home are sticky-writable, so any UID can use them and a
# host cache can be mounted on either. golem passes its own --store-dir.
RUN ln -s ../lib/node_modules/pnpm/bin/pnpm.mjs /usr/bin/pnpm \
    && ln -s ../lib/node_modules/pnpm/bin/pnpx.mjs /usr/bin/pnpx \
    && mkdir -p /app /tmp/pnpm-store /tmp/pnpm-home \
    && chown 65532:65532 /app \
    && chmod 1777 /tmp/pnpm-store /tmp/pnpm-home

ENV PNPM_HOME=/tmp/pnpm-home \
    pnpm_config_store_dir=/tmp/pnpm-store \
    pnpm_config_update_notifier=false

WORKDIR /app

# The base's non-root user. golem passes --user with the host's UID and GID.
USER 65532

ENTRYPOINT ["/usr/bin/pnpm"]

# Replace the identity labels inherited from the Chainguard base.
LABEL org.opencontainers.image.title="build-pnpm" \
      org.opencontainers.image.description="pnpm build image used by gol build pnpm" \
      org.opencontainers.image.vendor="duplicateguid" \
      org.opencontainers.image.authors="duplicateguid" \
      org.opencontainers.image.source="https://github.com/duplicateguid/golem" \
      org.opencontainers.image.url="https://github.com/duplicateguid/golem"

# Last, because a changing version invalidates every layer after it.
ARG version=0.0.0
LABEL version="$version"
