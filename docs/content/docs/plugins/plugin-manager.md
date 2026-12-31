+++
title = "Plugin Manager"
description = "A terminal screen for installed plugins, the plugins the index offers, updates and repos, with plain output for scripts."
icon = "widgets"
date = "2026-03-21T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 5
+++

## Overview

The plugin manager is a plugin that puts the `gol plugin` commands on one screen. Every change it
makes runs the matching `gol plugin` command, so the screen and the command line always agree.

```bash
gol plugin install plugin-manager
gol plugin-manager
```

It is installed prebuilt from the Golem release matching your CLI (see
[Plugins released with Golem](../writing/distribution/#plugins-released-with-golem)). Use
`--from-source duplicateguid/golem` only on platforms without a prebuilt package; it needs Go and
task. Its index of the Golem plugins is the `manager` layer of the [plugin index](../repos/), so
installing it registers `duplicateguid/golem-plugins` as the repo of `cluster`, `report`, `stats`
and `tools`, fetches what the indexed repos offer, and moves an existing install of one of them on
its next update.

## The screen

Four tabs, each a list with a detail pane:

| Tab | Shows |
|-----|-------|
| **Installed** | Installed plugins with version, status and health, and required plugins that are missing |
| **Available** | What the indexed repos offer that is not installed |
| **Updates** | Installed plugins with a newer version in the cache |
| **Repos** | The repos of the index, their layer, track, hook consent and last refresh |

| Icon | Meaning |
|------|---------|
| `●` | Installed and enabled |
| `○` | Installed but disabled |
| `✗` | Cannot be loaded |
| `↑` | An update is available |
| `◇` | Available, not installed |
| `⚠` | Stale data |

A plugin that holds a [reserved name](../repos/#reserved-names) from a repo that is not built in
is marked `reserved name`, with the reason in its detail pane. Nothing is removed or disabled.

A plugin whose repo [no longer offers it](../repos/#plugins-no-longer-offered) is marked
`not offered`, with a `Warning` line in its detail pane naming that repo. It keeps working and is
never removed for you.

With a locale that is not UTF-8 the screen uses ASCII instead (`*`, `o`, `x`, `^`, `+`, `!`).
While the terminal is smaller than 60×16 it shows only a notice, and only `q` and `ctrl+c` work.

## Keys

`?` shows every key on the screen.

| Key | Where | Action |
|-----|-------|--------|
| `1`-`4`, `]`, `[` | everywhere | Switch tab |
| `tab` | everywhere | Move between the list and the detail pane |
| `up` `down` `k` `j`, `pgup` `pgdown`, `home` `end` `g` `G` | everywhere | Move |
| `/` | everywhere | Filter; `esc` clears |
| `enter` | everywhere | Preview the tab's main action, or open the detail |
| `space`, `ctrl+a` | everywhere | Mark or unmark the row; mark every visible row. Actions apply to the marked rows |
| `r` | everywhere | Reload the installed plugins |
| `R` | everywhere | Refresh the repos (on Repos: the selected repo) |
| `l` | everywhere | Open or close the log of finished actions; `c` clears it |
| `q` | everywhere | Quit; asks first while an action runs |
| `i` | Installed | Install a missing required plugin |
| `u`, `U` | Installed, Updates | Update the selected plugin; update every plugin that has an update |
| `e` | Installed | Disable or enable |
| `x` | Installed | Remove |
| `b` | Installed | Roll back to the previous version |
| `f` | Installed | Reinstall (`gol plugin install --force`) |
| `s` | Installed | Sync the [workspace](../workspace/) whose lock covers the current directory |
| `i` | Available | Install |
| `a` | Repos | Add a repo, typed as `owner/name` |
| `x` | Repos | Remove the selected repo (not a built-in one) |
| `h` | Repos | Set the repo's hook consent: ask, allow or deny |

Marks belong to the tab they were made on.

### Previews

Every change opens a preview of what will run first: `enter` or `y` confirms, `esc` or `n`
cancels. A confirm is taken only after about 0.7 seconds with no other key, so a double press or a
held `enter` does not confirm. Actions run one at a time; the list stays usable meanwhile.

### Hook consent

When a plugin from a repo that is not built in wants to run an install or update hook, the screen
shows the whole hook text and asks: `a` allows that repo's hooks from now on, `o` allows this run
only, `n` cancels. The answer is taken only after a second with no key other than scrolling, and
`a` and `o` only once the whole text has been on screen. The permission covers only the hook shown:
the action is run again with that text's SHA-256 (`--allow-hook-sha256`), so a different hook is
asked about again. A hook with control characters other than tab and newline, or with zero-width or
text-reordering characters, cannot be allowed from the screen; run the command line instead. See
[Hook Consent](../hooks/).

Allowing a repo's hooks with `h` lists the plugins it covers and is confirmed the same way. Exactly
the names shown are passed to `gol plugin repo hooks … --plugin`.

### Repo data

Available and Updates come from the cache of the [plugin index](../repos/#the-cache). It is
refreshed once in the background when the screen opens, if it is stale or missing, and on `R`. The
title bar spins while a refresh runs, and those tabs show a banner when the data is old or a repo
could not be refreshed. A refresh changes only the cache, so it has no preview.

A problem with a layer of the index, a `warning` included, is shown in a banner on the Repos tab
and in full in its detail pane.

## Plain output

When stdout is not a terminal, `TERM` is `dumb`, or `--plain` is given, the installed plugins,
updates, available plugins and repos are printed as plain tables: words instead of symbols, no
colour, no questions. It reads only local state and changes nothing. `--tab` prints one section, on
a terminal too.

```bash
gol plugin-manager --plain
gol plugin-manager --tab updates
gol plugin-manager | grep disabled
```

| Flag | Description |
|------|-------------|
| `--plain` | Print plain tables instead of opening the screen |
| `--tab installed\|available\|updates\|repos` | Print only that section |

The exit code is 1 when the installed plugins cannot be read or a flag is wrong, otherwise 0; a
section that cannot be read says so.

## Colour

True colour, 256 colours and 16 colours are supported. With `NO_COLOR` set, to any value, there is
no colour: symbols and words only.

## See Also

- [Plugin Overview](../) — How plugins work
- [CLI Reference](../../cli-reference/plugin/) — The `gol plugin` commands the screen runs
