# The Go build image for THIS repository's own builds and test tiers.
#
# This file is never built. It is the single place the image is pinned, and it
# is a Dockerfile only so Renovate's dockerfile manager tracks the FROM line and
# proposes bumps as reviewable PRs. Everything else reads it through
# .github/scripts/go-build-image.sh: taskfile.yml (the go:* tasks and
# integration:*; build-cli passes it too but compiles with --local, which
# ignores it), .github/scripts/run-helm-equivalence.sh, build_golem.yml and
# integration_tests.yml.
#
# Pin an immutable version tag or a digest, never a rolling tag. The rolling
# tags (`latest`, `2-latest`) drifted to different Go versions and left `task
# integration:local` red on a clean tree; the script refuses them, except
# this repository's own <MAJOR>-latest images (tagged from version.yaml).
#
# Go version rule: projects/golem/go.mod's `go` directive is the floor, and
# every consumer runs with GOTOOLCHAIN=auto, so an image older than go.mod
# downloads the go.mod toolchain instead of failing. Move go.mod first, then
# bump this pin to an image that ships at least that Go, so the build uses the
# image's own toolchain rather than one fetched at run time.
#
# This does not change `gol build go`'s built-in default
# (builder.DefaultGoBuildImage), which is what consumer repositories get.
FROM ghcr.io/duplicateguid/golem/build-go:1-latest
