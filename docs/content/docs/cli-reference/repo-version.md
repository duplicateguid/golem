+++
title = "repo-version"
description = "gol repo-version forwards to the semver plugin, which owns repository version computation."
icon = "tag"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-12-17T00:00:00+00:00"
draft = false
toc = true
weight = 250
+++

{{% alert context="info" %}}
**`gol repo-version` forwards to the `semver` plugin's `repo-version`.**
Version-control logic lives in that plugin, **golem-semver**. Golem does not
compute versions itself; `gol repo-version` is a **thin convenience delegator**
that forwards every argument and flag verbatim, streams the plugin's output and
propagates its exit code. `gol semver repo-version` runs the same plugin.

See the [Versioning Is Delegated to the semver Plugin ADR](../../contributing/adrs/versioning-is-delegated-to-the-semver-plugin/)
for the rationale.
{{% /alert %}}

## Why it delegates

`repo-version` resolution is consumed well beyond the Golem CLI (the CI
actions and reusable workflows). Keeping it in a plugin gives version-control
logic a single authoritative home with its own release cadence, decoupled from
the Golem major version. Both the internal build/publish pipeline and the
user-facing `gol repo-version` command run the plugin as a subprocess: the
command is a passthrough, not a reimplementation.

Install the plugin with:

```bash
gol plugin install semver
```

If it is not installed when a command needs a version, the command fails with:

```text
the semver plugin is not installed: install it with `gol plugin install semver`
```

See [Mandatory tool preflight](/docs/ci-cd/mandatory-tool-preflight/#semver-plugin-check).

## Synopsis

```bash
gol repo-version [flags]   # forwards to the semver plugin's repo-version
```

Calculates and displays the semantic version for your project from the
`version.yaml` file in the project root. Because flags are forwarded verbatim,
run `gol repo-version --help` to see the plugin's own flags.

## Output Fields

| Field | Description | Example |
|-------|-------------|---------|
| `VERSION_TAG` | Full computed version string | `1.3.0` or `1.3.0-dev.5.h3b51683d` |
| `BASE_VERSION` | Base version (major.minor.patch) | `1.3.0` |
| `IS_RELEASE` | Whether this is a release build | `true` or `false` |

## Examples

```bash
# Display the computed version
gol repo-version

# JSON output
gol repo-version --json

# Use in scripts
VERSION=$(gol repo-version --json | jq -r '.version_tag')
echo "Building version: $VERSION"

# Force a prerelease name
gol repo-version --prerelease-name alpha --json
```

The global `--prerelease-name` flag takes precedence over the `version.yaml`
`name` field.

**Failures are attributed.** The plugin renders its errors in the same error box
Golem uses, so without help a plugin failure looks exactly like a Golem one.
When it exits non-zero, `gol repo-version` therefore adds one final line to
**stderr** (never stdout, so `--json` consumers are unaffected):

```
gol: golem-semver repo-version exited with status 4. Any error above was reported by golem-semver, not by golem.
```

The platform convention is `<name>.<git-height>.h<8-character-sha>` for
prereleases, using exactly the first 8 characters of the full commit hash.
However, golem-semver still uses Git's variable-length abbreviation: Golem
passes that version through unchanged and cannot guarantee the width. See the
[SHA width limitation](../../configuration/versioning/#sha-width-limitation).
Version computation does not create a git tag unless `--tag` is passed.

## See Also

- [Versioning Guide](../../configuration/versioning/) — Full versioning documentation
- [version.yaml Reference](../../configuration/version-yaml/) — Version file format
- [Versioning Is Delegated to the semver Plugin ADR](../../contributing/adrs/versioning-is-delegated-to-the-semver-plugin/)
