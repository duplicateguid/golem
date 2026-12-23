+++
title = "Stats Files"
description = "The format of the files in which gol saves how long builds take."
icon = "monitoring"
date = "2026-12-23T00:00:00+00:00"
lastmod = "2026-12-23T00:00:00+00:00"
draft = false
toc = true
weight = 360
+++

`gol build`, `gol deploy` and `gol test` save how long they took, unless
[`save-stats`](../config-yaml/#fields) is `false`. Other programs may read these files, so
the format is a contract.

## Where they are

`<config directory>/stats/<repository>.jsonl`, for example
`~/.config/golem/stats/github.com_acme_shop.jsonl`. The name comes from the host and path of
the `origin` remote in lower case, or from the directory when there is no remote. In the
name, `/` becomes `_`, `_` becomes `__`, and other special characters become `-`. A long
name is cut and gets a hash. The `repo` field always has the exact name.

## Format

Each line is one JSON object: one command that did some work. This is the first line of
the [sample file](https://github.com/duplicateguid/golem/blob/main/projects/golem/internal/stats/testdata/runs-v1.jsonl),
spread out:

```json
{
  "schema": 1,
  "repo": "github.com/acme/shop",
  "source": "local",
  "at": "2026-01-02T03:04:05Z",
  "command": "build",
  "gol": "1.5.0",
  "commit": "5078047",
  "result": "passed",
  "seconds": 61.2,
  "steps": [
    {
      "name": "Build projects",
      "start": 0.01,
      "seconds": 34.8,
      "result": "passed",
      "items": [
        {
          "kind": "project",
          "name": "api",
          "start": 0.01,
          "seconds": 34.79,
          "result": "passed"
        }
      ]
    },
    {
      "name": "Build container images",
      "start": 34.81,
      "seconds": 26.39,
      "result": "passed",
      "items": [
        {
          "kind": "image",
          "name": "base",
          "start": 34.81,
          "seconds": 8.5,
          "result": "passed"
        },
        {
          "kind": "image",
          "name": "web",
          "start": 43.31,
          "seconds": 17.89,
          "result": "passed"
        }
      ]
    }
  ]
}
```

| Field | Meaning |
|-------|---------|
| `schema` | Version of this format, `1`. |
| `repo` | Host and path of the `origin` remote, such as `github.com/acme/shop`, or the directory of a repository without one. |
| `source` | `local`. |
| `at` | When the run started. |
| `command` | The command without its arguments, such as `build` or `test chart`. |
| `gol` | Version of `gol`. |
| `commit` | Short commit id of `HEAD`. Left out when there is no commit. |
| `result` | `passed`, `failed`, or `stopped` after Ctrl+C. |
| `seconds` | How long it took. |
| `steps` | The steps that ran, in order. |
| `steps[].name`, `.result`, `.seconds` | The same for a step. |
| `steps[].start` | Seconds from the start of the run. |
| `steps[].items` | The projects, images and charts of the step, with the same fields and `kind`: `project`, `image` or `chart`. Left out when there are none. |

## Reading them

- **Ignore fields you do not know.** New ones can be added without a new `schema`.
- **Skip a line with another `schema`**, and a line that is not valid JSON. A crash can leave half a line.
- Lines are in the order in which the runs ended, so `at` can go back in time.
- `gol` only ever adds lines. Deleting a file deletes the history of that repository, and `gol` starts a new one.
