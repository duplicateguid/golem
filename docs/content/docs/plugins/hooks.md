+++
title = "Hook Consent"
description = "When a plugin's install or update hook runs, and how gol asks before running one from a repo that is not built in."
icon = "gpp_maybe"
date = "2026-12-20T00:00:00+00:00"
lastmod = "2026-12-20T00:00:00+00:00"
draft = false
toc = true
weight = 8
+++

## When a hook runs

A plugin's `hooks.install` and `hooks.update` are shell commands from the plugin, run with your
permissions after the plugin is placed in the [store](../store/) (see
[Lifecycle Hooks](../writing/authoring/#lifecycle-hooks)). They run only for a plugin that is built on your
machine: `--from-source`, a git clone, a local path, or a release package that is not prebuilt.

- A **prebuilt** release package skips its hooks: the command is already in it.
- `gol plugin sync` installs only prebuilt packages and runs no hook.
- `gol plugin rollback` downloads nothing and runs no hook.

Which hooks need consent:

| Source of the plugin | Hooks |
|----------------------|-------|
| A [built-in repo](../repos/#the-layers) | run without asking |
| A local path (`./dir`) | run without asking |
| Any other repo: one you added, `--repo`, `owner/repo:name`, a direct `owner/repo` or URL | run only with consent |

## The prompt

On a terminal, `gol` shows the hook text and the directory it runs in, and asks:

```console
$ gol plugin install notes --repo acme/golem-extras
notes 0.3.0 from acme/golem-extras will run this hook on your machine:

  install: make build
  in:     /home/me/.config/golem/plugin-store/notes/.staging-8f3c1a

This runs code from acme/golem-extras on your machine. Allowing it trusts that repo's code, not only this command.
acme/golem-extras is not a built-in repo. Allow its hooks? [y]es always / [o]nce / [N]o
```

- `y` records `allow` and pins the hook text, for this plugin and this kind of hook only. Another
  plugin from the same repo, or another hook of this one, is still asked about (`hook-new`).
- `o` allows this run only and stores nothing.
- `n`, or anything else, refuses. At a `repo-not-allowed` prompt this stores `deny` for the whole
  repo, so its hooks then stop with `hooks-denied` until you change it with
  [`gol plugin repo hooks`](#setting-a-repos-answer). At a changed-hook prompt it refuses this run.

The `in:` line shows the directory the hook then runs in, the same path `GOLEM_PLUGIN_DIR` holds:
the staging copy of the new version, which becomes the version directory once the install or
update succeeds (see
[What a plugin sees](../store/#what-a-plugin-sees)). Its name is chosen anew for each run. The
question is asked before the directory is created and while the plugin store is not locked, so
another `gol` can use the store meanwhile; the directory exists only once you allow the hook. A
refused install or update leaves the store exactly as it was, with no staging directory and no
empty directory for a plugin that was never installed. The `workingDir` of a `consent-required`
result names that same path, and it is not there afterwards.

A hook that was allowed is asked about again when its text changes (`hook-changed`) or when a
plugin starts running a hook it never ran before (`hook-new`). For a changed hook the prompt
shows the approved text (`was:`) above the new one (`now:`).

### What consent trusts

The recorded text is a tripwire, not a boundary. A hook such as `task build` runs whatever the
plugin's `Taskfile.yml` says at that moment, so a new release can change what the hook does without
changing its text, and `gol` will not ask again. Allowing a repo's hooks trusts the repo's code, not
only the command shown.

## Without a terminal, and with `--json`

With no terminal, or with `--json`, nothing is asked. A hook that needs consent stops that plugin:
nothing is changed for it, and the command exits **3** (`consent-required`). With `--json`, the
result carries a `consent` object with the repo, plugin, version, `reason`
(`repo-not-allowed`, `hook-changed` or `hook-new`), the hook texts, the approved texts, the working
directory and a `retry` command line. The `--allow-hook-sha256` digest in `retry` covers only the
one hook that was about to run; if the retry reaches another hook that needs consent, it stops
again:

```json
"consent": {
  "repo": "acme/golem-extras",
  "plugin": "notes",
  "version": "0.3.0",
  "reason": "hook-changed",
  "hooks": {"install": "", "update": "make build && ./bin/notes migrate --all"},
  "approved": {"update": "make build && ./bin/notes migrate"},
  "workingDir": "/home/u/.config/golem/plugin-store/notes/.staging-8f3c1a",
  "retry": ["plugin", "update", "notes", "--allow-hook-sha256", "6272…be89f", "--remember", "--json"]
}
```

## Flags

`gol plugin install` and `gol plugin update` take:

| Flag | Effect |
|------|--------|
| `--allow-hooks` | Run the hooks of plugins from repos that are not built in, for this run, without asking, **whatever is downloaded**. Meant for scripts and CI that already trust the repo. |
| `--allow-hook-sha256 <hex>` | Run, without asking, only a hook whose text has this SHA-256 (repeatable). Any other hook about to run stops with `consent-required` and nothing runs. This is what `retry` uses, with the digest of the one hook that stopped. |
| `--remember` | With either flag above: also store the allowance for those repos, with the hook texts as they are now. |

```bash
gol plugin update notes --allow-hooks
gol plugin update notes --allow-hook-sha256 6272638386742345995adac7a4c6c020b6280d7f8ca86bacb8e0a82ebc2be89f --remember
```

A hook of a repo whose hooks are denied stops with `hooks-denied`; a changed hook that you refused
at the prompt stops with `hooks-changed-declined`.

## Setting a repo's answer

```bash
gol plugin repo hooks acme/golem-extras allow
gol plugin repo hooks acme/golem-extras allow --plugin notes --plugin lint
gol plugin repo hooks acme/golem-extras deny
gol plugin repo hooks acme/golem-extras ask
```

- `allow` covers the plugins the repo offers now (it refreshes the repo first; if the refresh
  fails the list is empty). For those plugins, a hook seen for the first time runs and its text is
  kept; a later change to it is asked about. A plugin the repo starts offering later is asked about
  like any new hook. The output, and `coveredPlugins` under `--json`, lists the plugins covered.
- `--plugin <name>` (repeatable) makes the cover exactly those plugins. Each must be offered by the
  repo now, otherwise the command fails with `unknown-plugin` and nothing is stored.
- `deny` refuses every hook of the repo.
- `ask` forgets the answer, so the next hook is asked about.

The hooks of built-in repos always run, and their answer cannot be set.

```json
{"schema": 1, "repo": "acme/golem-extras", "hooks": "allow", "coveredPlugins": ["notes"]}
```

`gol plugin info --json` and `gol plugin repo list` show the decision for a plugin's repo:
`trusted` for a built-in repo, otherwise the stored `allow` or `deny`, or `ask` when none is
stored.

## Where answers are stored

Decisions are kept in the `consent` section of the store's `state.json`
(`<config-dir>/plugin-store/state.json`, see [The Plugin Store](../store/)). An older `gol` that
predates the store kept them in `<config-dir>/plugin-consent.json`; the first decision saved by a
current `gol` merges that file into `state.json` and deletes it. Going back to such an older `gol`
therefore forgets the decisions made since: it asks again.

## See Also

- [Authoring Plugins: Lifecycle Hooks](../writing/authoring/#lifecycle-hooks)
- [`gol plugin install`](../../cli-reference/plugin/#gol-plugin-install-source)
- [Plugin Manager](../plugin-manager/): the screen shows the same question
