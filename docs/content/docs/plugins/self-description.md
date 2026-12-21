+++
title = "Self-description and Version Ranges"
description = "How a plugin tells gol its commands and flags with __golem-describe, and the version range grammar used by golemVersion, name@range and workspace declarations."
icon = "description"
date = "2026-12-20T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 14
+++

## Overview

A plugin's manifest lists its `subcommands`, but nothing about its flags. A plugin can do better by
**describing itself**: `gol` runs it once with `__golem-describe` and reads back its commands,
arguments and flags. `gol` then shows them in `--help` and offers them in shell completion. Flag
parsing still belongs to the plugin (see
[Flags](../authoring/#flags-your-plugin-must-reject-what-it-does-not-understand)).

A plugin that does not opt in, or that fails to answer, works exactly as before, from its manifest.

## Opting in

Add `describe: true` to `plugin.yaml`:

```yaml
describe: true
```

Only a plugin that opts in is ever run with `__golem-describe`. A plugin that ignores its arguments
would otherwise run its default action.

## The call

```bash
<command> __golem-describe
```

- The plugin's resolved command runs with the normal plugin environment plus `GOLEM_DESCRIBE=1`,
  in the version directory, with stdin from the null device.
- It must exit 0 and print one JSON document on stdout within **5 seconds**. Output over 1 MiB is
  refused; stderr goes to the debug log.
- Anything else (a timeout, a non-zero exit, invalid JSON, a document that breaks a rule below)
  is a failed describe: `gol` warns
  ("cluster 1.3.0 did not describe itself (…); using its manifest") and uses the manifest. A failed
  describe never fails the install.

Answer the call before doing anything else: no flag parsing, no network, no `task`.

## The document

```json
{
  "protocol": "golem.udit.ca/describe/v1",
  "name": "cluster",
  "version": "1.3.0",
  "golemVersion": ">=1.2.0 <2.0.0",
  "commands": [
    {
      "name": "up",
      "description": "Create the local cluster",
      "default": false,
      "args": {"min": 0, "max": 1, "completion": {"kind": "dynamic"}},
      "flags": [
        {"name": "wait", "shorthand": "w", "type": "bool", "description": "Wait until ready", "default": "false"},
        {"name": "profile", "type": "string", "description": "Profile name", "default": "",
         "completion": {"kind": "static", "values": ["small", "large"]}}
      ],
      "commands": []
    }
  ]
}
```

| Rule | |
|------|--|
| `protocol` | Must be `golem.udit.ca/describe/v1`. Unknown keys are ignored. |
| `name`, `version` | Must equal the manifest's. |
| Command and flag names | Lower-case letters, digits and `-`, at most 64 characters. The flag names `help` and `version` and the shorthands `h` and `v` are taken by `gol` (a command may be named `help`). |
| Flag `type` | `bool`, `string`, `int`, `float`, `duration` or `stringSlice`. |
| `completion.kind` | `none`, `files`, `dirs`, `static` (with `values`) or `dynamic`. For `dynamic`, `gol` runs `<command> __complete <command path…> <args…>` and passes Cobra's completion protocol through, so a Cobra-based plugin gets it for free. |
| Limits | Commands nest at most 3 deep; at most 500 commands in all, 100 flags per command and 100 completion values. A completion value is at most 200 characters, does not start with `-` and holds no `/` or `\`. Descriptions are cut to 200 characters and made printable. |

A plugin with no subcommands answers with an empty `commands` list.

### A shell plugin

A bash plugin can answer from its manifest:

```sh
#!/bin/sh
PLUGIN_DIR="$(cd "$(dirname "$0")/.." && pwd)"
field() { sed -n "s/^$1:[[:space:]]*//p" "$PLUGIN_DIR/plugin.yaml" | head -n 1 | tr -d "\"'"; }

if [ "${1:-}" = "__golem-describe" ]; then
  cat <<EOF
{"protocol":"golem.udit.ca/describe/v1","name":"$(field name)","version":"$(field version)","commands":[
{"name":"check","description":"Run all checks","default":true,"flags":[],"commands":[]}
]}
EOF
  exit 0
fi
```

`projects/golem-repo-health/bin/golem-repo-health` is a complete example.

## When `gol` asks

Describing runs the plugin's code, so `gol` does it only where you asked for that plugin's code:

- after an explicit `gol plugin install` or `gol plugin update` of an enabled plugin;
- during `gol plugin sync`, only for a plugin from a repo that is built in or that you added.

It never runs at start-up, during the [store migration](../store/#migration-from-the-flat-directory),
for a disabled plugin, or for a [workspace-only](../workspace/#gol-plugin-sync) plugin.

The answer is cached beside the version, as `<config-dir>/plugin-store/<name>/<version>.describe.json`,
keyed by the version and the SHA-256 of the binary that answered. Start-up reads that file and runs
nothing; a cache whose binary changed is ignored and the manifest is used.

A plugin with `describe: true` that has not been described yet (installed by a migration or by a
workspace sync, say) works from its manifest and shows `described: false`; it is described at its
next update.

## What you see

- `gol <plugin> --help` and shell completion show the described commands and flags.
- `gol plugin list --json` gives `describe` (`static`: not asked or not opted in; `ok`; `failed`)
  and `described`.
- `gol plugin info` prints a `Described` line; `--json` adds `described` and `commands`, each with
  its flags.

`gol plugin search --json` also has a `described` field, but it means something else: that the
offering repo publishes a `golem-plugins.yaml` [descriptor](../publishing/#the-repo-descriptor).

The plugins of `duplicateguid/golem` (`cluster`, `plugin-manager`, `repo-health`, `report`,
`setup-dev`, `tools` and `update-branches`) all describe themselves.

## Version ranges

One range grammar is used everywhere a range appears: a plugin's `golemVersion`, `name@range` on
`gol plugin install`, the plugins of a [workspace declaration](../workspace/), and the range `gol`
requires of a required plugin.

```
range      = set *( " || " set )
set        = comparator *( " " comparator )      ; a space means AND
comparator = [ op ] version | "^" partial | "~" partial | wildcard
op         = ">=" | "<=" | ">" | "<" | "="
version    = major.minor.patch[-prerelease][+build]   ; a leading v is accepted
partial    = major[.minor[.patch[-prerelease]]]
wildcard   = major.x | major.minor.x | "*"           ; x, X or *
```

| Range | Means |
|-------|-------|
| `^1.2.3` | `>=1.2.3 <2.0.0-0` |
| `^0.2.3` | `>=0.2.3 <0.3.0-0` |
| `^1` | `>=1.0.0 <2.0.0-0` |
| `~1.2.3` | `>=1.2.3 <1.3.0-0` |
| `~1.2` | `>=1.2.0 <1.3.0-0` |
| `1.x` | `>=1.0.0 <2.0.0-0` |
| `>=1.4.0 <2.0.0 \|\| >=3.0.0` | either set |
| `*` | any version |

Versions compare by semver precedence: a prerelease is lower than its release, and prereleases are
not excluded otherwise.

### `golemVersion` and `golemMajor`

`golemVersion` gives the range of `gol` versions a plugin supports. It replaces `golemMajor`, which
stays valid:

- At least one of the two is required.
- `golemMajor: N` alone means every version of major N (`>=N.0.0-0 <N+1.0.0-0`).
- When both are present, `golemVersion` wins; a `golemMajor` outside it is a warning.
- `gol` shows a range without the `-0` floor its comparisons use (`>=1.0.0 <2.0.0`); a
  prerelease you write, such as `>=1.0.0-rc.1`, is shown as written.

```yaml
golemVersion: ">=1.2.0 <2.0.0"
```

The check is report-only. A plugin whose range does not hold the running `gol` is still installed,
registered and run, with a warning and `health` `incompatible` in `gol plugin list --json`
(`compatibility.status` `incompatible`). A `gol` that is not a release build (`dev`) cannot be
judged: `unknown`. `gol build plugin` copies the range into the
[release descriptor](../publishing/#the-repo-descriptor).

## See Also

- [Authoring Plugins](../authoring/): the manifest
- [Publishing a Plugin Repo](../publishing/)
