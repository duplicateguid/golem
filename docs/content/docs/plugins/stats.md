+++
title = "Stats"
description = "Show how long builds take and how often they pass, from the times gol saves."
icon = "monitoring"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 7
+++

## Overview

The Stats plugin (`gol stats`) shows how long the builds, deploys and tests of a
repository take, how often they pass, what is slowest and what fails most. The numbers
come from the runs on your machine. See
[Saved Times](../../configuration/config-yaml/#saved-times) for what `gol` saves and where.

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
gol stats --clear      # delete the saved runs of this repository
```

```text
acme/shop  last 30 days

148                 87%                 1m 09s              2h 49m
runs                passed              typical build       spent running

gol build, latest 40
█ ▇ ▅ █ ▆ ▆ ▆ ▇ ▅ █ ▆ █ █ ▄ ▅ █ ▇ ▅ ▆ ▇ ▅ ▇ ▆ █ █ █ ▆ ▅ ▆ ▄ ▆ █ ▇ ▇ ▇ ▅ ▆ ▆ ▆ ▆
█ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █ █
                      ✗ ✗     ✗         ✗           ✗                 ✗
longest 1m 16s

Slowest                                 Fails most
web image                 35.5s         web image                 19 times
api project               25.6s
```

**Typical** is the median time of the passing runs of the command that ran most often.
Runs that were stopped with Ctrl+C count as neither passed nor failed.

## In GitHub Actions

`gol stats ci` keeps the times of a repository's workflow runs and draws them as an SVG
for its README. The
[`golem-stats.yaml`](../../reusable-workflows/workflows/#build-stats-in-the-readme)
reusable workflow runs it for you.

The [plugin's README](https://github.com/duplicateguid/golem-plugins/blob/main/projects/golem-stats/README.md)
describes every flag and file.
