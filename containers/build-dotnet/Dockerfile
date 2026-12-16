# syntax=docker/dockerfile:1
#
# build-dotnet: the .NET build image `gol build dotnet` runs in
# (builder.DefaultDotnetBuildImage). It builds
# locally as localhost/build-dotnet; `gol publish images --registry
# ghcr.io/duplicateguid/golem` gives it its published name.
#
# CLI contract (build_test_publish.sh): --commands build,test,publish,pack
# --version <v> [extra dotnet args...]; the project is mounted at /app. See
# containers/build-dotnet/README.md.
#
# entrypoint.sh is staged into this context from containers/_shared by the root
# taskfile's stage-artifacts-build-dotnet task (run by `gol build images`).
#
# Bases are pinned by digest: the free Chainguard tier publishes no version
# tags, so Renovate moves the digests.
ARG DOTNET_IMAGE=cgr.dev/chainguard/dotnet-sdk:latest-dev@sha256:6c3995e6b75cd0dea612d52529e939011746524cd6319775fce5117fd52ac9c6
ARG GO_IMAGE=cgr.dev/chainguard/go:latest-dev@sha256:8c6110ee798e99781e25bc6e4b2267d5532aa9b605a2950f4d425fbe44f77a76

# ── builder: tools the wrapper needs, built from source ─────────────────────
FROM ${GO_IMAGE} AS builder
ARG YQ_VERSION=v4.55.1
ENV CGO_ENABLED=0 GOBIN=/out GOTOOLCHAIN=local
RUN go install "github.com/mikefarah/yq/v4@${YQ_VERSION}"

# ── runtime ──────────────────────────────────────────────────────────────────
FROM ${DOTNET_IMAGE}

USER root

# The entrypoint remaps this user to the owner of the mounted /app.
RUN grep -q '^nonroot:' /etc/group || echo 'nonroot:x:65532:' >> /etc/group \
    && grep -q '^nonroot:' /etc/passwd || echo 'nonroot:x:65532:65532:nonroot:/home/nonroot:/sbin/nologin' >> /etc/passwd

RUN mkdir -p /app && chown -R nonroot:nonroot /app

# DOTNET_CLI_HOME is under /tmp so it stays writable after the entrypoint
# remaps the runtime UID. The free base ships only the newest runtime, so
# DOTNET_ROLL_FORWARD lets the tests of an older target framework run on it.
ENV DOTNET_CLI_HOME=/tmp \
    DOTNET_ROLL_FORWARD=Major \
    ENTRYPOINT_BUILD_CMD=/build/build_test_publish.sh \
    ENTRYPOINT_WORKDIR=/app

COPY --from=builder /out/yq /usr/bin/yq
COPY --chmod=755 build_test_publish.sh /build/build_test_publish.sh
COPY --chmod=755 entrypoint.sh /usr/bin/entrypoint.sh

WORKDIR /app

ENTRYPOINT ["/usr/bin/entrypoint.sh"]
# Drop the base image's shell CMD, which would reach the wrapper as arguments.
CMD []

# Replace the identity labels inherited from the Chainguard base.
LABEL org.opencontainers.image.title="build-dotnet" \
      org.opencontainers.image.description=".NET build image used by gol build dotnet" \
      org.opencontainers.image.vendor="duplicateguid" \
      org.opencontainers.image.authors="duplicateguid" \
      org.opencontainers.image.source="https://github.com/duplicateguid/golem" \
      org.opencontainers.image.url="https://github.com/duplicateguid/golem"

# Last, because a changing version invalidates every layer after it.
ARG version=0.0.0
LABEL version="$version"
