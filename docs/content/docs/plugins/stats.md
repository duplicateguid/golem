+++
title = "Stats"
description = "Show how long builds take, how often they pass and what security scans found, from what gol saves."
icon = "monitoring"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-26T00:00:00+00:00"
draft = false
toc = true
weight = 7
+++

## Overview

The Stats plugin (`gol stats`) shows how long the builds, deploys and tests of a
repository take, how often they pass, what is slowest, fails most or is flaky, what the
security scans found, and which achievements you have earned. The numbers come from the
runs and [security scans](#security-stats) that `gol` saves on your machine. See
[Saved Times](../../configuration/config-yaml/#saved-times) and
[Saved Scans](../../configuration/config-yaml/#saved-scans) for what `gol` saves and where.

This page describes version 1.3.0 of the plugin. Its security stats need `gol` 1.18.0 or
newer.

## Installation

```bash
# Prebuilt, by name (from duplicateguid/golem-plugins)
gol plugin repo refresh
gol plugin install stats

# From a golem-plugins checkout (local)
gol plugin install ./projects/golem-stats
```

## Usage

```bash
gol stats              # this repository, last 30 days
gol stats --all        # every repository on this machine
gol stats --days 7     # the last week
gol stats --days 0     # everything that was saved
gol stats security     # the security stats alone
gol stats achievements # the achievements alone
gol stats --json       # everything as JSON, for other programs
gol stats --clear      # delete the saved runs and security scans of this repository
```

`gol stats` prints everything: the totals, the latest runs, the work that is slowest,
fails most or is flaky, then the security stats, the reliability and time stats and every
achievement. `--all` replaces the chart and the lists with one line per repository, and
`--clear --all` deletes what was saved for every repository. Deleting cannot be undone.

```text
acme/shop  last 30 days, arrows against the 30 days before

44                  90% ↑ 2 pts         1m 09s ↓ 16%        50m 33s
runs                passed              typical build       spent running

gol build, latest 40
▇ ▇ ▇ █ █ █ ▇ ▇ ▇ ▇ █ █ ▇ ▇ ▇ ▇ █ █ █ ▇ ▇ ▇ █ █ █ ▇ ▇ ▇ ▇ █ █ ▇ ▇ ▇ ▇ █ █ █ ▇ ▇
█ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █
                ✗               ✗               ✗               ✗
longest 1m 12s

Slowest                             Fails most                          Flaky
web image                 34.5s     web image                 4 times   web image                 4 times
api image                 27.6s

Security
Open findings     1 high, 1 medium
Over scans        ▅█▅  from 2 to 2 open in 3 scans
Fixable           2 of 2 (100%)
New and fixed     1 new, 1 fixed in the period
Time to fix       median critical 18.0 days (1 fixed)
Oldest open       GO-2026-2 high golang.org/x/text in web image, first seen 20d ago
Worst packages
  golang.org/x/text                     1 high
  openssl                               1 medium
Most vulnerable
  web image                             1 high, 1 medium
SBOM packages
  web image                             300, first 420
Last scan         2d ago, database 1d old at that scan, 3 scans in the period
Scan coverage     1 of 2 images built have a scan (50%), missing api
With symbols      1 of 1 target (100%)

Reliability and time
Flaky             failed, then passed on the same commit: 4 times
Time lost         4m 37s in failed runs
Recovery          typically 15h 59m from a failure to the next pass (4 times)
Stopped           no run was stopped
Trend             typical build 1m 09s (was 1m 22s), 90% passed (was 88%), over 30 days
Deploys           4, 0.9 a week, typically 15h 58m after a build
Runs by hour          █       ▇       █     0-23h, most at 04:00
Runs by weekday   ▆▆▆▆▆█▆  Mon-Sun, most on Saturday
Step share        of a typical passing run
  Build container images            70%     48.3s  1.3 at once
By gol version    typical passing run
  1.18.0             1m 09s  36 runs

Achievements  3 of 22 earned
  ≡ Ten in a row           ten passing runs without a failure    ━━━━━━━━━━━───  best 8
  ↯ Quick fix              back to passing within 2 minutes      ──────────────  fastest 15h 59m
✓ ☼ Early bird             a run between 4am and 6am             ━━━━━━━━━━━━━━
...
```

**Typical** is the median time of the passing runs of the command that ran most often.
Runs that were stopped with Ctrl+C count as neither passed nor failed. The plugin's
README explains
[every number](https://github.com/duplicateguid/golem-plugins/blob/main/projects/golem-stats/README.md#what-the-numbers-mean).

## Security stats

`gol stats security` prints the security section alone, and takes `--all` and `--days`
like `gol stats`.

The stats need scans: run [`gol validate security`](../../cli-reference/validate/#gol-validate-security),
which saves [a record of each scan](../../configuration/scan-files/) unless
[`save-stats`](../../configuration/config-yaml/#fields) is `false`. They show:

- the open findings by severity, over the scans too, and how many have a fix
- the findings that are new and fixed, the time to fix them and the oldest open one
- the most vulnerable targets and the packages that bring the most findings
- the packages in each SBOM, the age of the last scan and of its vulnerability database
- the images built that have a scan, and the targets scanned
  [with symbols](../../cli-reference/validate/#which-file-grype-reads)

New and fixed, time to fix, the oldest open finding and the worst packages need the single
findings, and are reported as not available when the scans keep none. Scan coverage needs
runs that name the images they built.

## Achievements

`gol stats achievements` prints every achievement, the tier it reached and how far it has
come towards the next one. Achievements look at everything that was saved, so `--days`
does not change them. Those about single findings are only listed when the scans keep
findings, and Polyglot only with `--all`.

```bash
gol stats achievements                  # this repository
gol stats achievements --all            # every repository on this machine
gol stats achievements --icons badges   # write every badge as SVG into badges/
gol stats achievements --images never   # symbols in every terminal
```

`--icons <dir>` writes the badge of every achievement in every state as an SVG file, and
prints no achievement list. It creates the directory and overwrites files of the same name.

Each achievement has a symbol in the colour of its tier. In a terminal that can draw
images (kitty, Ghostty, WezTerm, iTerm2 or Konsole), `gol stats achievements` shows its
badge instead. `--images` chooses:

| `--images` | What is drawn |
|------------|---------------|
| `auto` (default) | Badges where the terminal can draw them, symbols when unsure: for example in tmux, in an editor's terminal, in CI or when the output is not a terminal |
| `always` | Images without asking the terminal, also into a file or a pipe |
| `never` | Symbols |

`gol stats` itself always draws the symbols.

## JSON

`gol stats --json` prints one object with everything `gol stats` prints, for other
programs to read. It takes `--all` and `--days`, and includes each achievement's badge as
SVG unless you add `--no-icons`. The plugin's README describes
[the format](https://github.com/duplicateguid/golem-plugins/blob/main/projects/golem-stats/README.md#json).

## In GitHub Actions

`gol stats ci` keeps the times and security scans of a repository's workflow runs and
draws them as an SVG for its README. The
[`golem-stats.yaml`](../../reusable-workflows/workflows/#build-stats-in-the-readme)
reusable workflow runs it for you, and
[scans the SBOMs of the run](../../reusable-workflows/workflows/#security-scans-in-the-stats).

Two keys in [`.golem.yaml`](../../configuration/golem-yaml/#ci-stats-detail) say what is
kept and what is drawn. A file with them needs `gol` 1.18.0 or newer.

```yaml
stats:
  ci:
    detail: full  # what scans.jsonl keeps: full (default) or summary
    card: summary # what stats.svg draws: summary (default) or full
```

| `detail` | Kept in `scans.jsonl` for each scan |
|----------|-------------------------------------|
| `full` (default) | For each target: its name, kind and how it was scanned, the number of packages, the findings by severity, how many have a fix, and every finding with its id, severity, package, versions and package type |
| `summary` | The same without the list of findings, which makes a smaller file. It also removes findings from records saved earlier |

| `card` | What `stats.svg` draws |
|--------|------------------------|
| `summary` (default) | The builds of the last 30 days, the latest 40 runs, the jobs that are slowest or fail most, and every achievement that CI runs can earn as its badge. With scans, also a security row and the security achievements. |
| `full` | The same with longer job lists, the reliability and time stats, and each achievement with its goal and progress. With scans, also every security stat. It makes a longer picture than `summary`. |

The security stats that need the list of findings are left out with `detail: summary`.
[Scan Files](../../configuration/scan-files/) describes the records.

The [plugin's README](https://github.com/duplicateguid/golem-plugins/blob/main/projects/golem-stats/README.md)
describes every flag and file.
