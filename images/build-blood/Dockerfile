# syntax=docker/dockerfile:1
#
# build-blood: the Blood build image `gol build blood` runs in (published as
# ghcr.io/duplicateguid/golem/build-blood:<MAJOR>-latest). It builds locally as
# localhost/build-blood; `gol publish images --registry
# ghcr.io/duplicateguid/golem` gives it its published name.
#
# The image holds one Blood release in /opt/blood. build.sh uses it unless the
# build asks for another one or brings its own (see the README).
#
# CLI contract (build.sh): --commands check,test,lint,build --name <n>
# [--entry <e>] [--workdir <dir>] and the repeatable --test-arg, --lint-arg,
# --build-arg; the project is mounted at /app. See images/build-blood/README.md.
#
# entrypoint.sh is staged into this context from images/_shared by the root
# taskfile's stage-artifacts-build-blood task (run by `gol build images`).
#
# The base follows its tag: the free Chainguard tier publishes no version tags,
# and every build of the image takes the newest one.
ARG BASE_IMAGE=cgr.dev/chainguard/gcc-glibc:latest-dev

# The Blood release the image holds, and the SHA-256 of its linux-x86_64
# archive. Only the weekly image refresh workflow or a person changes these two
# lines, and it changes both together.
ARG BLOOD_RELEASE=0.0.30
ARG BLOOD_SHA256=634709a5df3dcea0b6922ad6d48c426cfe92987f1457c4a13e678ab4915cf1ab

# Blood's installer, at the commit whose copy was tested, checked against its
# hash: the script that runs is a known one. It installs the releases a build
# asks for and updates a developer's ~/.blood.
ARG INSTALLER_COMMIT=aef02b824ed436df57b154a36580a511dbbbef96
ARG INSTALLER_SHA256=aa370ee4ec5204e7c76273840e27af55ca55a72f8171f29de323aae0ad6a2a6e

# Unpacked in its own stage, so the archive adds no layer to the image.
FROM ${BASE_IMAGE} AS blood

ARG BLOOD_RELEASE
ARG BLOOD_SHA256

USER root

ADD --checksum=sha256:${BLOOD_SHA256} \
    https://github.com/anomalyco/blood/releases/download/v${BLOOD_RELEASE}/blood-${BLOOD_RELEASE}-linux-x86_64.tar.gz \
    /tmp/blood.tar.gz

# Every build user reads it and none writes it. The version check fails the image
# build when the two ARG lines do not describe the same release.
RUN mkdir -p /opt/blood \
    && tar -xzf /tmp/blood.tar.gz -C /opt/blood --no-same-owner \
    && chmod -R a+rX,go-w /opt/blood \
    && BLOOD_TOOLCHAIN=local /opt/blood/blood --version | grep -q "^blood ${BLOOD_RELEASE}\b"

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

COPY --from=blood /opt/blood /opt/blood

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
