# syntax=docker/dockerfile:1
#
# build-maven: the Maven build image `gol build java` runs in
# (builder.DefaultJavaBuildImage). It builds
# locally as localhost/build-maven; `gol publish images --registry
# ghcr.io/duplicateguid/golem` gives it its published name.
#
# CLI contract (build.sh): <comma-separated goals> [--version <v>]
# [--name <n>] [--exec <mvn>] [--workdir <dir>] [extra mvn args...]; the project
# is mounted at /home/build and the Maven cache at /app/.m2. See
# containers/build-maven/README.md.
#
# entrypoint.sh is staged into this context from containers/_shared by the root
# taskfile's stage-artifacts-build-maven task (run by `gol build images`).
#
# The base is pinned by digest: the free Chainguard tier publishes no version
# tags, so Renovate moves the digest.
ARG MAVEN_IMAGE=cgr.dev/chainguard/maven:latest-dev@sha256:162b49f8655eff39a99f0adaf1553d3d5da2ca8181d02afafe03f4d271945569

FROM ${MAVEN_IMAGE}

USER root

# The entrypoint remaps this user to the owner of the mounted project.
RUN grep -q '^nonroot:' /etc/group || echo 'nonroot:x:65532:' >> /etc/group \
    && grep -q '^nonroot:' /etc/passwd || echo 'nonroot:x:65532:65532:nonroot:/home/nonroot:/sbin/nologin' >> /etc/passwd

# CI=true tells a project that opted into automatic code formatting to only
# check the format: golem formats on the host, never inside this image.
ENV CI=true \
    ENTRYPOINT_BUILD_CMD=/app/build.sh \
    ENTRYPOINT_WORKDIR=/home/build \
    ENTRYPOINT_CACHE_DIRS=/app/.m2

WORKDIR /home/build

# The global settings put the local repository under /app/.m2, which gol
# mounts from the host's M2_HOME.
COPY settings.xml /usr/share/java/maven/conf/settings.xml
COPY --chmod=755 build.sh /app/build.sh
COPY --chmod=755 entrypoint.sh /usr/bin/entrypoint.sh

# The cache is writable by any UID so builds also work with --user.
RUN mkdir -p /app/.m2/repository \
    && chown -R nonroot:nonroot /app/.m2 /home/build \
    && chmod 1777 /app/.m2 /app/.m2/repository

ENTRYPOINT ["/usr/bin/entrypoint.sh"]

# Replace the identity labels inherited from the Chainguard base.
LABEL org.opencontainers.image.title="build-maven" \
      org.opencontainers.image.description="Maven build image used by gol build java" \
      org.opencontainers.image.vendor="duplicateguid" \
      org.opencontainers.image.authors="duplicateguid" \
      org.opencontainers.image.source="https://github.com/duplicateguid/golem" \
      org.opencontainers.image.url="https://github.com/duplicateguid/golem"

# Last, because a changing version invalidates every layer after it.
ARG version=0.0.0
LABEL version="$version"
