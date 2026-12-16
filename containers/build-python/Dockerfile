# syntax=docker/dockerfile:1
#
# build-python: the Python build image `gol build python` runs in
# (builder.DefaultPythonBuildImage). It builds
# locally as localhost/build-python; `gol publish images --registry
# ghcr.io/duplicateguid/golem` gives it its published name.
#
# CLI contract (build-python.sh): --commands test,lint,wheel,onefile
# --version <v> --name <n> --build-system <uv|poetry|requirements|auto>
# [--linter <ruff|pylint>] [--pytest-marker <expr>] [--workdir <dir>] and the
# repeatable --install-arg, --test-arg, --lint-arg, --wheel-arg, --onefile-arg;
# the project is mounted at /app. See containers/build-python/README.md.
#
# entrypoint.sh is staged into this context from containers/_shared by the root
# taskfile's stage-artifacts-build-python task (run by `gol build images`).
#
# The base is pinned by digest: the free Chainguard tier publishes no version
# tags, so Renovate moves the digest.
ARG PYTHON_IMAGE=cgr.dev/chainguard/python:latest-dev@sha256:8aa291043c782ef184f3a7a1a68ce5c61f39d9e5b6d260d5dcb811a67c45e4b4

# ── builder: the tools the wrapper runs, from hash-pinned requirements ──────
FROM ${PYTHON_IMAGE} AS builder

USER root

ENV UV_NO_CACHE=1 \
    UV_LINK_MODE=copy \
    UV_COMPILE_BYTECODE=1 \
    UV_PYTHON_DOWNLOADS=never

COPY requirements.txt poetry-requirements.txt /tmp/

RUN uv pip install --require-hashes --prefix /out -r /tmp/requirements.txt \
    && uv venv /opt/poetry \
    && uv pip install --require-hashes --python /opt/poetry/bin/python -r /tmp/poetry-requirements.txt

# PyInstaller resolves shared libraries with ldd, which the base leaves out.
# Only the script is copied, so the runtime's glibc stays the base's.
RUN apk add --no-cache posix-libc-utils

# ── runtime ──────────────────────────────────────────────────────────────────
FROM ${PYTHON_IMAGE}

USER root

# The entrypoint remaps this user to the owner of the mounted /app.
RUN grep -q '^nonroot:' /etc/group || echo 'nonroot:x:65532:' >> /etc/group \
    && grep -q '^nonroot:' /etc/passwd || echo 'nonroot:x:65532:65532:nonroot:/home/nonroot:/sbin/nologin' >> /etc/passwd

# UV_PYTHON_DOWNLOADS=never: the tools are installed for the image's Python
# only, so a project that needs another one must fail at install time.
ENV PYTHONFAULTHANDLER=1 \
    PYTHONUNBUFFERED=1 \
    PYTHONHASHSEED=random \
    PIP_NO_CACHE_DIR=off \
    PIP_DISABLE_PIP_VERSION_CHECK=on \
    PIP_DEFAULT_TIMEOUT=100 \
    POETRY_NO_INTERACTION=1 \
    POETRY_VIRTUALENVS_CREATE=false \
    POETRY_CACHE_DIR=/app/cache/pypoetry \
    UV_CACHE_DIR=/app/cache/uv \
    UV_PYTHON_DOWNLOADS=never \
    ENTRYPOINT_BUILD_CMD=/usr/bin/build-python.sh \
    ENTRYPOINT_WORKDIR=/app \
    ENTRYPOINT_CACHE_DIRS="/app/cache /app/cache/pypoetry /app/cache/uv /app/cache/pip /app/artifacts /app/artifacts/runtime"

WORKDIR /app

COPY --from=builder /out /usr
COPY --from=builder /opt/poetry /opt/poetry
COPY --from=builder /usr/bin/ldd /usr/bin/ldd
COPY --chmod=755 build-python.sh /usr/bin/build-python.sh
COPY --chmod=755 entrypoint.sh /usr/bin/entrypoint.sh

RUN ln -s /opt/poetry/bin/poetry /usr/bin/poetry \
    && mkdir -p /app/artifacts/runtime /app/cache/pypoetry /app/cache/uv /app/cache/pip \
    && chown -R nonroot:nonroot /app

ENTRYPOINT ["/usr/bin/entrypoint.sh"]

# Replace the identity labels inherited from the Chainguard base.
LABEL org.opencontainers.image.title="build-python" \
      org.opencontainers.image.description="Python build image used by gol build python" \
      org.opencontainers.image.vendor="duplicateguid" \
      org.opencontainers.image.authors="duplicateguid" \
      org.opencontainers.image.source="https://github.com/duplicateguid/golem" \
      org.opencontainers.image.url="https://github.com/duplicateguid/golem"

# Last, because a changing version invalidates every layer after it.
ARG version=0.0.0
LABEL version="$version"
