# syntax=docker/dockerfile:1
#
# build-go: the Go build image `gol build go` runs in (builder.DefaultGoBuildImage,
# published as ghcr.io/duplicateguid/golem/build-go:<MAJOR>-latest).
#
# CLI contract (build-and-test): build|test|test-only, -ldflags <value>,
# -o <path>, --test-arg <value> (repeatable), --skip-coverage; the project is
# mounted at /app. See containers/build-go/README.md.
#
# entrypoint.sh is staged into this context from containers/_shared by the root
# taskfile's stage-artifacts-build-go task (run by `gol build images`).
#
# The base is pinned by digest: the free Chainguard tier publishes no version
# tags, so Renovate moves the digest.
ARG GO_IMAGE=cgr.dev/chainguard/go:latest-dev@sha256:8c6110ee798e99781e25bc6e4b2267d5532aa9b605a2950f4d425fbe44f77a76

# ── builder: tools the wrapper needs, built from source ─────────────────────
FROM ${GO_IMAGE} AS builder
ARG GOTESTSUM_VERSION=v1.13.0
ENV CGO_ENABLED=0 GOBIN=/out GOTOOLCHAIN=local
RUN go install "gotest.tools/gotestsum@${GOTESTSUM_VERSION}"

# ── runtime ──────────────────────────────────────────────────────────────────
FROM ${GO_IMAGE}

USER root

# The entrypoint remaps this user to the owner of the mounted /app.
RUN grep -q '^nonroot:' /etc/group || echo 'nonroot:x:65532:' >> /etc/group \
    && grep -q '^nonroot:' /etc/passwd || echo 'nonroot:x:65532:65532:nonroot:/home/nonroot:/sbin/nologin' >> /etc/passwd

# Set as ENV (not `go env -w`) so they stay visible after the entrypoint
# remaps the runtime UID.
ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64 \
    GOTOOLCHAIN=auto \
    GOPROXY=https://proxy.golang.org,direct \
    GOSUMDB=sum.golang.org \
    GOPATH=/tmp/go \
    GOCACHE=/tmp/go-cache \
    GOMODCACHE=/tmp/go-mod-cache \
    TEST_RESULTS_DIR=/app/artifacts/test-results \
    ENTRYPOINT_BUILD_CMD=/usr/bin/build-and-test \
    ENTRYPOINT_WORKDIR=/app \
    ENTRYPOINT_CACHE_DIRS="/tmp/go-cache /tmp/go-mod-cache"

WORKDIR /app

RUN mkdir -p "${TEST_RESULTS_DIR}" \
    && chown -R nonroot:nonroot /app \
    && mkdir -p /tmp/go-cache /tmp/go-mod-cache \
    && chmod 1777 /tmp/go-cache /tmp/go-mod-cache

COPY --from=builder /out/gotestsum /usr/bin/gotestsum
COPY --chmod=755 build-and-test /usr/bin/build-and-test
COPY --chmod=755 entrypoint.sh /usr/bin/entrypoint.sh

ENTRYPOINT ["/usr/bin/entrypoint.sh"]

# Replace the identity labels inherited from the Chainguard base.
LABEL org.opencontainers.image.title="build-go" \
      org.opencontainers.image.description="Go build image used by gol build go" \
      org.opencontainers.image.vendor="duplicateguid" \
      org.opencontainers.image.authors="duplicateguid" \
      org.opencontainers.image.source="https://github.com/duplicateguid/golem" \
      org.opencontainers.image.url="https://github.com/duplicateguid/golem"

# Last, because a changing version invalidates every layer after it.
ARG version=0.0.0
LABEL version="$version"
