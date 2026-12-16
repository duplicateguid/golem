# golem-helm-build: a multi-stage build on public, credential-free upstreams only. Every FROM is pinned by its
# multi-arch index digest; bump a digest (and the tag next to it) to take an upstream update.

# Base for the builder stages and the final image.
ARG WOLFI_BASE=cgr.dev/chainguard/wolfi-base:latest@sha256:cfff18f50a493b2187d38f35387a4ba2c906ecbc9fc80c3434fdb526837ed063

# helm and kubectl: Chainguard maintains these images, so the binaries are copied rather than installed.
FROM cgr.dev/chainguard/helm:latest@sha256:da8192650a9f85cc9a17aa0725f09d1495fd82717384bc1f34a296e941c4f99b AS helm
FROM cgr.dev/chainguard/kubectl:latest@sha256:d1c68e7c6d9d49b41be63b97b038aa47529e67de66375970569536306303832e AS kubectl

# kubeconform: there is no free Chainguard image, so the binary comes from the upstream image.
FROM ghcr.io/yannh/kubeconform:v0.8.0@sha256:faffaf43f95aa6425306e1ab8d6fcad72acb9049158f38e574c085ea1ec0f64e AS kubeconform

# task: downloaded from its GitHub release and checked against the sha256 pinned here (from the release's
# task_checksums.txt). Keep TASK_VERSION in step with go-task/task in projects/golem-tools/manifest/aqua.yaml.
FROM ${WOLFI_BASE} AS task
ARG TARGETARCH
# No renovate manager covers TASK_VERSION: bump it and both checksums by hand.
ARG TASK_VERSION=v3.54.0
ARG TASK_SHA256_AMD64=680859dbb4d881a9c72d4d9a8f510825450849af8567deacd7302c01124416fb
ARG TASK_SHA256_ARM64=d7189d439d4a6058e39e1b2acd7c8b27acd4856691b408f23b242e4294e1df5b
RUN set -eu; \
    arch="${TARGETARCH:-amd64}"; \
    case "$arch" in \
      amd64) sum="${TASK_SHA256_AMD64}" ;; \
      arm64) sum="${TASK_SHA256_ARM64}" ;; \
      *) echo "ERROR: unsupported TARGETARCH '$arch'" >&2; exit 1 ;; \
    esac; \
    apk add --no-cache curl; \
    curl -sSfL -o /tmp/task.tar.gz \
      "https://github.com/go-task/task/releases/download/${TASK_VERSION}/task_linux_${arch}.tar.gz"; \
    echo "${sum}  /tmp/task.tar.gz" | sha256sum -c -; \
    mkdir -p /usr/local/bin; \
    tar -xzf /tmp/task.tar.gz -C /usr/local/bin task; \
    /usr/local/bin/task --version

# semgrep: there is no free semgrep image, so it is installed with pip into a virtualenv that the final stage copies.
# The final stage installs the same Python minor version (PYTHON_VERSION), so the venv's interpreter link resolves.
FROM cgr.dev/chainguard/python:latest-dev@sha256:8aa291043c782ef184f3a7a1a68ce5c61f39d9e5b6d260d5dcb811a67c45e4b4 AS semgrep
# semgrep and its dependencies are pinned with hashes in semgrep.lock. No renovate manager covers it: bump it by hand,
# regenerating the lock in this stage's image (pip install uv) with the new version:
#   echo 'semgrep==<version>' | uv pip compile - --universal --python-version 3.15 --generate-hashes --no-annotate -o semgrep.lock
USER root
COPY ./semgrep.lock /tmp/semgrep.lock
RUN python -m venv /opt/semgrep && \
    /opt/semgrep/bin/pip install --no-cache-dir --require-hashes --no-deps -r /tmp/semgrep.lock && \
    /opt/semgrep/bin/semgrep --version

FROM ${WOLFI_BASE}

# Must match the Python minor version of the semgrep stage above (python -V in cgr.dev/chainguard/python).
ARG PYTHON_VERSION=3.15

# Runtime tools the taskfile and scripts call: bash, git, jq and yq, plus the Python the semgrep venv runs on.
RUN apk add --no-cache bash git jq yq "python-${PYTHON_VERSION}"

ARG WORKDIR=/app
WORKDIR ${WORKDIR}

# Set HOME to /tmp so that tools (helm, semgrep, git) can write caches and
# config even when the container is run as an arbitrary UID via docker run -u.
ENV HOME=/tmp

# Keep semgrep fully offline: without egress, the post-scan version check (semgrep.dev/api/check-version) waits on a
# DNS/connect timeout, stalling every run (build-time ones included). Metrics are disabled for the same reason.
ENV SEMGREP_SEND_METRICS=off SEMGREP_ENABLE_VERSION_CHECK=0

COPY --from=helm /usr/bin/helm /usr/bin/
COPY --from=kubectl /usr/bin/kubectl /usr/bin/
COPY --from=kubeconform /kubeconform /usr/bin/
COPY --from=task /usr/local/bin/task /usr/bin/
COPY --from=semgrep /opt/semgrep /opt/semgrep
# Only semgrep goes on PATH: the whole venv bin directory would shadow the system python3 and pip.
RUN mkdir -p /usr/local/bin && ln -s /opt/semgrep/bin/semgrep /usr/local/bin/semgrep

COPY . $WORKDIR/

# Use --global so the safe.directory setting is stored in $HOME/.gitconfig
# (/tmp/.gitconfig, since HOME=/tmp above). This applies to any UID because
# the HOME env var is baked into the image and persists at runtime even with
# docker run -u uid:gid.
# When semgrep later runs git -C /app/repo ls-files -z --cached, git will recognize /app/repo
# as a trusted directory regardless of ownership differences between the host and the container.
# This is necessary because of Git's safe.directory security check (introduced in Git 2.35.2 for CVE-2022-24765)
RUN git config --global --add safe.directory ${WORKDIR}/repo && \
    mkdir -p ${WORKDIR}/artifacts/charts/build ${WORKDIR}/repo && \
    chmod 777 ${WORKDIR} && \
    chmod -R 777 ${WORKDIR}/artifacts ${WORKDIR}/repo && \
    semgrep validate ./semgrep-rules/general && \
    semgrep validate ./semgrep-rules/helm && \
    semgrep validate ./semgrep-rules/k8s && \
    semgrep --test --config ./semgrep-rules/general ./tests/general && \
    semgrep --test --config ./semgrep-rules/helm ./tests/helm && \
    semgrep --test --config ./semgrep-rules/k8s ./tests/k8s && \
    bash ./tests/charts/smoke.sh && \
    rm -rf /tmp/.semgrep

ENTRYPOINT ["task"]

# OCI image labels — static metadata for the published image.
LABEL org.opencontainers.image.title="golem-helm-build"
LABEL org.opencontainers.image.description="Helm chart builder and validator with kubectl, kubeconform, and semgrep rules"
LABEL org.opencontainers.image.vendor="duplicateguid"
# Override the values inherited from the Chainguard base image.
LABEL org.opencontainers.image.url="https://github.com/duplicateguid/golem"
LABEL org.opencontainers.image.authors="duplicateguid"
LABEL golem.depends-on=""
# Dynamic labels (version, revision, source, created) are injected at
# build time via docker build --label flags to avoid cache busting.

# Always apply the version label last since it causes cache misses during the build process on each version change.
ARG   version=1.0.9999
LABEL version="$version"