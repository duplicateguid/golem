+++
title = "Scan Files"
description = "The format of the files in which gol saves what security scans found."
icon = "security"
date = "2026-12-26T00:00:00+00:00"
lastmod = "2026-12-26T00:00:00+00:00"
draft = false
toc = true
weight = 365
+++

[`gol validate security`](../../cli-reference/validate/#the-saved-record) saves what each scan
found, unless [`save-stats`](../config-yaml/#fields) is `false`. Other programs may read these
files, so the format is a contract.

## Where they are

`<config directory>/scans/<repository>.jsonl`, for example
`~/.config/golem/scans/github.com_acme_shop.jsonl`. The file is named by the same rule as a
[stats file](../stats-files/#where-they-are), and only you can read it. `--record-dir <dir>`
saves in `<dir>/<repository>.jsonl` instead.

A file names the vulnerable packages of a repository and its images.

## Format

Each line is one JSON object: one scan. This is the first line of the
[sample file](https://github.com/duplicateguid/golem/blob/main/projects/golem/internal/scans/testdata/scans-v1.jsonl),
spread out:

```json
{
  "schema": 1,
  "repo": "github.com/acme/shop",
  "source": "local",
  "at": "2026-12-26T10:00:00Z",
  "gol": "1.16.0",
  "commit": "5078047",
  "grype": "0.121.2",
  "db": "2026-12-25T08:00:00Z",
  "targets": [
    {
      "name": "shop",
      "kind": "repo",
      "mode": "sbom",
      "symbols": false,
      "packages": 180,
      "counts": {
        "critical": 0,
        "high": 0,
        "medium": 0,
        "low": 0,
        "negligible": 0,
        "unknown": 0
      },
      "fixable": 0,
      "findings": []
    },
    {
      "name": "web",
      "kind": "image",
      "mode": "sbom",
      "symbols": true,
      "packages": 412,
      "counts": {
        "critical": 0,
        "high": 1,
        "medium": 0,
        "low": 1,
        "negligible": 0,
        "unknown": 0
      },
      "fixable": 1,
      "findings": [
        {
          "id": "GO-2026-5970",
          "severity": "high",
          "package": "golang.org/x/text",
          "version": "0.38.0",
          "type": "go-module",
          "fixed": "0.39.0"
        },
        {
          "id": "CVE-2026-1234",
          "severity": "low",
          "package": "zlib1g",
          "version": "1:1.3.1",
          "type": "deb"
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
| `source` | `local` or `ci`. |
| `id`, `attempt` | The GitHub Actions run and its attempt. Only there for a scan in one. |
| `at` | When the scan started, in UTC. |
| `gol` | Version of `gol`. |
| `commit` | Short commit id of `HEAD`. In CI, a scan outside a checkout takes the commit of the run from `GITHUB_SHA`. Left out when there is no commit. |
| `grype` | Version of Grype. |
| `db` | When the vulnerability database was built. Left out when unknown. |
| `targets` | What was scanned, sorted by name. |
| `targets[].name` | The image, or the name that the repository SBOM has. `filesystem` for a filesystem scan. |
| `targets[].kind` | `repo`, `image` or `filesystem`. |
| `targets[].mode` | `sbom`, or `filesystem` when there was no SBOM. |
| `targets[].symbols` | Whether Grype read the [scan SBOM](../../cli-reference/validate/#which-file-grype-reads), which removes Go findings in code that is not linked in. |
| `targets[].packages` | How many packages the SBOM lists. Left out when unknown, as for a filesystem scan. |
| `targets[].counts` | Findings by severity: `critical`, `high`, `medium`, `low`, `negligible` and `unknown`. |
| `targets[].fixable` | How many findings have a fix. |
| `targets[].findings` | The findings, empty when there are none. A program that copies a record may leave it out to keep only the counts. |
| `findings[].id` | The advisory, such as `GO-2026-5970`, `GHSA-...` or `CVE-...`. |
| `findings[].severity` | One of the names in `counts`. |
| `findings[].package`, `.version`, `.type` | The package, its version, and its kind in Grype, such as `go-module`, `npm` or `deb`. |
| `findings[].fixed` | The version with the fix, or several separated by `, `. Left out when there is none. |

Counts are per package version: a finding counts once per target and package version, however
many copies of that version the target has. Findings that the `.grype.yaml` read by the scan
ignores are not in the record. [CI scans for the stats](../../reusable-workflows/workflows/#security-scans-in-the-stats)
do not read the repository's `.grype.yaml`.

A target whose scan failed is left out, and a scan of which no target finished is not saved.
A scan that failed only because of what it found is saved. When the SBOM directory holds SBOMs
of several versions of one image or repository, only the newest is in the record. If the scan
of the newest one fails, no older version is recorded in its place. When an SBOM cannot be read,
`gol` cannot tell what it describes, so it saves nothing of that scan. A scan that you stop, with
Ctrl+C for example, is not saved.

## Reading them

- **Ignore fields you do not know.** New ones can be added without a new `schema`.
- **Skip a line with another `schema`**, and a line that is not valid JSON. A crash can leave half a line.
- **Tell targets apart by `kind` and `name`.** A repository and an image can have the same name.
- **Compare findings only between scans with the same `symbols`.** Without the symbols, Grype reports many more for Go.
- Lines are in the order in which the scans ended, so `at` can go back in time.
- `gol` only ever adds lines. Deleting a file deletes the scan history of that repository, and `gol` starts a new one.
