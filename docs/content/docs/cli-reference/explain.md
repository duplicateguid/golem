+++
title = "gol explain"
description = "Explain a failed command with AI."
icon = "psychology"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 234
+++

## Synopsis

```bash
gol explain [log-file]
```

## Description

Explains why a command failed. The log is passed to the [GitHub Copilot CLI](https://github.com/github/copilot-cli), which must be installed and signed in. The answer has a summary of the errors, the likely cause, and suggested fixes.

Without a file, Golem uses the log of the last command that failed in this repository: the newest `logs/*-failure.log`.

The model is the [`ai-model`](../../configuration/config-yaml/) setting.

## Examples

```bash
gol build                              # fails
gol explain                            # explains that failure
gol explain logs/deploy-failure.log    # explains another one
```
