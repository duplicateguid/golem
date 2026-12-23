+++
title = "Versioning"
description = "How Golem computes semantic versions for your project."
icon = "history"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 310
+++

Golem delegates semantic version computation to the **`semver` plugin** (golem-semver), using a `version.yaml` file in the project root. Install it with `gol plugin install semver`.

## How It Works

The `name` field in `version.yaml` drives whether a build is a release or prerelease:

| `name` field | `VERSION_TAG` | `IS_RELEASE` |
|--------------|---------------|--------------|
| **Absent** | `1.2.3` (clean) | `true` |
| **Present** (e.g. `alpha`) | `1.2.3-alpha.<height>.h<sha>` | `false` |

Where:
- **height** is the total first-parent commit count
- **sha** follows the platform convention of the first 8 characters of the commit hash; see the limitation below

`--prerelease-name <name>` takes precedence over the `name` field. With neither,
the build is a release.

A `tagPrefix` in `version.yaml` is put in front of `VERSION_TAG`: `tagPrefix: v` gives
`v1.2.3`. It names the git tag and the release, and the images and charts take it too.
Programs that Golem builds get the version without it, `1.2.3`.

The version output is identical whether you build locally or in CI.

A single Golem command resolves the version once per repository and
prerelease name, then reuses it. For example, `gol build` no longer
re-runs the plugin for every project it builds. A failed resolution isn't
reused, so the next step that needs the version tries again.

The same applies to the commit SHA and `origin` URL that Golem stamps into
Go build metadata and container image labels: each is read from git once per
directory per command, not once per project or image. A failed git lookup
isn't reused either.

### SHA width limitation

Golem-owned Go build metadata and report diagnostics use exactly the first
8 characters of the full commit SHA, independently of Git's abbreviation
settings. The root Taskfile uses the same convention.

Repository version coordinates are the `semver` plugin's responsibility.
golem-semver reads the short SHA with `git rev-parse --short HEAD` and inserts
that variable-length abbreviation unchanged, so the eight-character examples
here describe the platform target, not a guarantee. Golem does not rewrite the
plugin's output or reimplement version calculation.

The eight-character version-coordinate convention therefore remains
**unresolved** in golem-semver: it has to truncate the full SHA to exactly eight
characters. `--short=8` alone would only request a minimum width and is not
equivalent.

### Git Tag Side-Effect

Version computation does not create a tag by default. Pass `--tag` to
`gol repo-version` to create the tag locally.
Tags are **not pushed** — pushing is left to your pipeline.

## Release Workflow

```yaml
# 1. During development
major: 1
minor: 3
patch: 0
name: dev

# 2. Release candidate
major: 1
minor: 3
patch: 0
name: rc1

# 3. Release — remove name
major: 1
minor: 3
patch: 0

# 4. Post-release — bump version, add name
major: 1
minor: 4
patch: 0
name: dev
```

## Environment Variables

Golem computes three version-related environment variables, used by all build and publish commands:

| Variable | Description | Example |
|----------|-------------|---------|
| `VERSION_TAG` | Full computed version string | `1.3.0` or `1.3.0-alpha.5.h3b51683d` |
| `BASE_VERSION` | Base version (major.minor.patch only) | `1.3.0` |
| `IS_RELEASE` | Whether this is a release build | `true` or `false` |

### Viewing Version Information

```bash
# Human-readable output
gol repo-version

# JSON output for scripting
gol repo-version --json
```

## Examples

### New Project

```bash
cat > version.yaml << 'EOF'
major: 0
minor: 1
patch: 0
name: dev
EOF

gol repo-version
# Output: 0.1.0-dev.1.habc12345
```

### Release

```bash
cat > version.yaml << 'EOF'
major: 1
minor: 0
patch: 0
EOF

git add version.yaml && git commit -m "release: v1.0.0"
gol repo-version
# Output: 1.0.0 (IS_RELEASE=true)
```

### Post-Release Development

```bash
cat > version.yaml << 'EOF'
major: 1
minor: 1
patch: 0
name: dev
EOF

git add version.yaml && git commit -m "chore: start 1.1.0 development"
gol repo-version
# Output: 1.1.0-dev.5.hdef56789 (IS_RELEASE=false)
```

### Force Prerelease in CI

```bash
gol repo-version --prerelease-name alpha
# Output: 1.2.3-alpha.42.h3b51683d (even if version.yaml has no name)
```

## See Also

- [`gol repo-version`](../../cli-reference/repo-version/) — View computed version
- [version.yaml Reference](../version-yaml/) — File schema
