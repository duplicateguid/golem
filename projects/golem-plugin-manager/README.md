# golem-plugin-manager

Interactive TUI for managing Golem plugins.

## Features

- View installed plugins and their status
- Install, update, and remove plugins
- Enable/disable plugins
- Filter and search plugins

## Usage

```bash
# Launch the plugin manager TUI
gol plugin-manager
```

## Key Bindings

| Key | Action |
|-----|--------|
| `1`-`4`, `]`, `[` | Switch tab: Installed, Available, Updates, Repos |
| `Tab` | Move between the list and the detail pane |
| `i` | Install selected plugin (on Installed: a missing required plugin) |
| `u` | Update selected plugin |
| `x` | Remove selected plugin |
| `e` | Toggle enable/disable |
| `b` | Roll back to the previous version |
| `f` | Reinstall the selected plugin |
| `s` | Sync the workspace when the current directory has a plugin lock |
| `U` | Update every plugin that has an update |
| `Space` | Mark or unmark the row; actions apply to the marked rows |
| `Ctrl+A` | Mark every visible row; again to clear |
| `Enter` | Preview the tab's main action, or show plugin details |
| `r` | Refresh plugin list |
| `R` | Refresh repo data (on Repos, the selected repo; `enter` does the same) |
| `a` | On Repos: add a repo, typed as `owner/name` |
| `x` | On Repos: remove the selected repo (not a built-in one) |
| `h` | On Repos: change its hook consent (ask, allow, deny) |
| `/` | Filter plugins |
| `l` | Open or close the log of finished actions (`c` clears it) |
| `Esc` | Back to plugin list from details view |
| `?` | Show every key |
| `q` | Quit (asks first while an action runs) |

Every change opens a preview first (`enter` or `y` confirms, `esc` or `n`
cancels). `enter` and `y` are taken only after about 0.7 s with no other key,
so that a double press does not confirm, nor an `enter` held down where the
keyboard starts repeating sooner than that. Actions run one at a time and the
list stays usable meanwhile. Marks belong to the tab they were made on. While the
terminal is smaller than 60×16, only `q` and `ctrl+c` do anything.

When a plugin from a repo that is not built in wants to run an install or
update hook, the screen shows the whole hook text and asks: `a` allows hooks
from that repo from now on, `o` allows this run only, `n` cancels. An answer
is taken only after a second with no key other than scrolling, so typing that
was under way when the question appeared does not answer it; `a` and `o` also
wait until the whole text has been on screen. The permission is only for the
hook shown: the rerun carries the SHA-256 of that text, so a different hook is
asked about again.

A hook containing control characters other than tab and newline, or zero-width
or text-reordering characters, cannot be allowed from the screen. Run the
install or update from the command line instead.

## Repo data

Available and Updates come from cached repo data. It is refreshed once in the
background when the screen opens if it is stale or missing, and on `R`. The
title bar spins while a refresh runs, and those two tabs show a banner when the
data is old or a repo could not be refreshed. Refreshing changes only the
cache, so it has no preview and quitting does not ask about it.

Allowing the hooks of a repo shows the plugins it covers and a warning, and is
confirmed like a hook: after a second, once all of it has been on screen.
Exactly the names shown are passed to `gol plugin repo hooks … --plugin`, so
exactly those are covered; if the repo no longer offers one, nothing is stored.
When none was shown, the core records what the repo offers when the command
runs, and the status line says so if that holds a name.

A problem with a layer of the plugin index, a warning included, is shown in a
banner on the Repos tab and in full in its detail pane.

## Plain output

When stdout is not a terminal, `TERM` is `dumb` or `--plain` is given, the
installed plugins, updates, available plugins and repos are printed as plain
tables: words instead of symbols, no colour, no questions. It reads only the
local state and changes nothing. `--tab installed|available|updates|repos`
prints that one section, on a terminal too.

```bash
gol plugin-manager --plain
gol plugin-manager --tab updates
```

The exit code is 1 when the list of installed plugins could not be read (or a
flag is wrong), otherwise 0; a section that cannot be read says so.

## Colour

True colour, 256 and 16 colours are supported. With `NO_COLOR` set, to any
value, there is no colour: symbols and words only.

## Building

```bash
task build
```
