# syntax=docker/dockerfile:1
#
# build-blood: the Blood build image `gol build blood` runs in (published as
# ghcr.io/duplicateguid/golem/build-blood:<MAJOR>-latest). It builds locally as
# localhost/build-blood; `gol publish images --registry
# ghcr.io/duplicateguid/golem` gives it its published name.
#
# The image holds no Blood compiler: build.sh installs one, or uses the mounted
# host install.
#
# CLI contract (build.sh): --commands check,test,lint,build --name <n>
# [--entry <e>] [--workdir <dir>] and the repeatable --test-arg, --lint-arg,
# --build-arg; the project is mounted at /app. See images/build-blood/README.md.
#
# entrypoint.sh is staged into this context from images/_shared by the root
# taskfile's stage-artifacts-build-blood task (run by `gol build images`).
#
# The base is pinned by digest: the free Chainguard tier publishes no version
# tags. Move the digest by hand.
ARG BASE_IMAGE=cgr.dev/chainguard/gcc-glibc:latest-dev@sha256:f6918858dfdbc45ee8b6726a3f75cf648a25500147f61090ae9c46654234decb

# Blood's installer, at the commit whose copy was tested, checked against its
# hash: the script that runs is a known one and only the compiler it fetches is
# the latest.
ARG INSTALLER_COMMIT=aef02b824ed436df57b154a36580a511dbbbef96
ARG INSTALLER_SHA256=aa370ee4ec5204e7c76273840e27af55ca55a72f8171f29de323aae0ad6a2a6e

FROM ${BASE_IMAGE}

ARG INSTALLER_COMMIT
ARG INSTALLER_SHA256

USER root

# The entrypoint remaps this user to the owner of the mounted /app.
RUN grep -q '^nonroot:' /etc/group || echo 'nonroot:x:65532:' >> /etc/group \
    && grep -q '^nonroot:' /etc/passwd || echo 'nonroot:x:65532:65532:nonroot:/home/nonroot:/sbin/nologin' >> /etc/passwd

# clang and lld compile what blood emits; curl fetches Blood; jq reads its test
# report. Wolfi's Clang config turns off Blood's cache, so it is emptied (the
# file name carries Clang's major version).
RUN apk add --no-cache clang lld curl jq \
    && set -- /etc/clang-*/x86_64-unknown-linux-gnu-clang.cfg \
    && test -f "$1" \
    && for cfg in "$@"; do : > "$cfg"; done

ENV BLOOD_CACHE_DIR=/tmp/blood-cache \
    BLOOD_TOOLCHAIN_AUTO=1 \
    ENTRYPOINT_BUILD_CMD=/usr/bin/build.sh \
    ENTRYPOINT_WORKDIR=/app \
    ENTRYPOINT_CACHE_DIRS="/app/artifacts"

WORKDIR /app

ADD --checksum=sha256:${INSTALLER_SHA256} --chmod=755 \
    https://raw.githubusercontent.com/anomalyco/blood/${INSTALLER_COMMIT}/tools/install/install.sh \
    /usr/share/blood/install.sh
COPY --chmod=755 build.sh /usr/bin/build.sh
COPY --chmod=644 blood-compiler.sh /usr/bin/blood-compiler.sh
COPY --chmod=755 entrypoint.sh /usr/bin/entrypoint.sh

RUN mkdir -p /app/artifacts \
    && chown -R nonroot:nonroot /app \
    && chmod 1777 /tmp

ENTRYPOINT ["/usr/bin/entrypoint.sh"]

# Replace the identity labels inherited from the Chainguard base.
LABEL org.opencontainers.image.title="build-blood" \
      org.opencontainers.image.description="Blood build image used by gol build blood" \
      org.opencontainers.image.vendor="duplicateguid" \
      org.opencontainers.image.authors="duplicateguid" \
      org.opencontainers.image.source="https://github.com/duplicateguid/golem" \
      org.opencontainers.image.url="https://github.com/duplicateguid/golem"

# Last, because a changing version invalidates every layer after it.
ARG version=0.0.0
LABEL version="$version"
