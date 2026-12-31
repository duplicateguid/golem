+++
title = "version.yaml Reference"
description = "Schema reference for the version.yaml configuration file."
icon = "description"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-02-26T00:00:00+00:00"
draft = false
toc = true
weight = 320
+++

The `version.yaml` file defines your project's version. It must be placed in the project root.

## Schema

| Property | Type | Required | Description |
|----------|------|----------|-------------|
| `major` | integer | Yes | Major version number |
| `minor` | integer | Yes | Minor version number |
| `patch` | integer | Yes | Patch version number |
| `name` | string | No | Prerelease identifier (e.g., `alpha`, `beta`, `rc1`). When present, `IS_RELEASE` is `false`. |
| `tagPrefix` | string | No | Text put in front of `VERSION_TAG`, such as `v`. See [Versioning](versioning/#how-it-works). |

## How It Works

The `name` field drives release vs prerelease:

| `name` field | `VERSION_TAG` | `IS_RELEASE` |
|--------------|---------------|--------------|
| **Absent** | `1.2.3` | `true` |
| **Present** | `1.2.3-<name>.<height>.h<sha>` | `false` |

Where:
- **height** — total first-parent git commit count
- **sha** — platform convention: first 8 characters of the commit hash

The examples below use that convention. Golem delegates version calculation to
the `semver` plugin, which uses Git's variable-length abbreviation instead.
See the [SHA width limitation](../versioning/#sha-width-limitation).

## Examples

### Release Version

```yaml
major: 1
minor: 2
patch: 3
```

| Variable | Value |
|----------|-------|
| `VERSION_TAG` | `1.2.3` |
| `BASE_VERSION` | `1.2.3` |
| `IS_RELEASE` | `true` |

With `--tag`, the plugin also creates the local git tag.

### Prerelease Version

```yaml
major: 1
minor: 2
patch: 3
name: alpha
```

| Variable | Value (example: 42 commits, SHA `3b51683d`) |
|----------|------|
| `VERSION_TAG` | `1.2.3-alpha.42.h3b51683d` |
| `BASE_VERSION` | `1.2.3` |
| `IS_RELEASE` | `false` |

### Development Version

```yaml
major: 2
minor: 0
patch: 0
name: dev
```

| Variable | Value |
|----------|-------|
| `VERSION_TAG` | `2.0.0-dev.100.ha1b2c3d4` |
| `BASE_VERSION` | `2.0.0` |
| `IS_RELEASE` | `false` |

## Release Workflow

1. **Development** — `name: dev`
2. **Release candidate** — `name: rc1`
3. **Release** — remove `name` field
4. **Post-release** — bump version, add `name: dev`

## See Also

- [Versioning Guide](../versioning/) — Full versioning documentation
- [`gol repo-version`](../../cli-reference/repo-version/) — View computed version
