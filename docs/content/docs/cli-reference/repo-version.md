+++
title = "repo-version (mintaka)"
description = "gol repo-version forwards to the external mintaka CLI, which owns repository version computation."
icon = "tag"
date = "2026-02-26T00:00:00+00:00"
lastmod = "2026-09-30T00:00:00+00:00"
draft = false
toc = true
weight = 250
+++

{{% alert context="info" %}}
**`gol repo-version` forwards to `mintaka repo-version`.** Version-control
operations live in a dedicated CLI, **`mintaka`**
([`duplicateguid/mintaka`](https://github.com/duplicateguid/mintaka)).
Golem does not compute versions itself;
`gol repo-version` is a **thin convenience delegator** that forwards every
argument and flag verbatim to `mintaka repo-version`, streams its output and
propagates its exit code. Invoking `gol repo-version` and `mintaka
repo-version` are therefore interchangeable — use whichever is convenient.

See the [Versioning Is Delegated to mintaka ADR](../../adrs/versioning-is-delegated-to-mintaka/)
for the rationale.
{{% /alert %}}

## Why it delegates

`repo-version` resolution is consumed well beyond the Golem CLI (CI actions,
Orion workflows, the Rigel `deconflict` step). Extracting it into `mintaka`
gives version-control logic a single authoritative home with its own release
cadence, decoupled from the Golem major version. `mintaka` is a **required
tool**, checked at preflight against the supported range `>=1.2.0`; both the
internal build/publish pipeline and the user-facing `gol repo-version` command
delegate to `mintaka repo-version` as a subprocess — the command is a
passthrough, not a reimplementation.

Golem does not install mintaka (core installs no tools). Install it
with the opt-in `tools` plugin, or download the release archive manually and
extract `mintaka` onto your `PATH` — `gol preflight` prints both commands. If mintaka is not on `PATH` when Golem runs it, the command fails
with:

```text
mintaka not found on PATH: it is a required tool for version resolution; install it with `gol plugin install tools && gol tools install mintaka` (`gol preflight` also shows the manual download) and retry: …
```

See [Mandatory tool preflight](/docs/ci-cd/mandatory-tool-preflight/).

## Synopsis

```bash
gol repo-version [flags]   # forwards to → mintaka repo-version [flags]
# equivalently:
mintaka repo-version [flags]
```

Calculates and displays the semantic version for your project from the
`version.yaml` file in the project root. Because flags are forwarded verbatim,
run `gol repo-version --help` to see mintaka's own flags.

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

The global `--prerelease-name` flag behaves as it did under Golem: it takes
precedence over the `version.yaml` `name` field. Calling `mintaka repo-version`
directly with the same flags produces identical stdout and exit codes.

**Failures are attributed.** mintaka renders its errors in the same error box
Golem uses, so without help a mintaka failure looks exactly like a Golem one.
When mintaka exits non-zero, `gol repo-version` therefore adds one final line
to **stderr** (never stdout, so `--json` consumers are unaffected):

```
gol: mintaka repo-version exited with status 4. Any error above was reported by mintaka, not by golem.
```

Report such errors against [`duplicateguid/mintaka`](https://github.com/duplicateguid/mintaka).

The platform convention is `<name>.<git-height>.h<8-character-sha>` for
prereleases, using exactly the first 8 characters of the full commit hash.
However, pinned `mintaka@v1.2.0` still uses Git's variable-length abbreviation:
Golem passes that version through unchanged and cannot guarantee the width.
See the [SHA width limitation](../../configuration/versioning/#sha-width-limitation).
Version computation does not create a git tag unless `--tag` is passed.

## See Also

- [Versioning Guide](../../configuration/versioning/) — Full versioning documentation
- [version.yaml Reference](../../configuration/version-yaml/) — Version file format
- [Versioning Is Delegated to mintaka ADR](../../adrs/versioning-is-delegated-to-mintaka/)
