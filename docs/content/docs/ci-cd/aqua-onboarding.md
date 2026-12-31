+++
title = "aqua onboarding"
description = "Which aqua version Golem installs, how to check your tools, and what to do when one is not found."
icon = "rocket_launch"
date = "2026-08-18T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 435
+++

To install the tools Golem needs, follow
[Installing the Toolchain](../../getting-started/installation/#installing-the-toolchain). You do not have to use aqua:
Golem accepts any copy of a tool in the [supported range](../mandatory-tool-preflight/#supported-versions).

This page covers which aqua version Golem installs, and what to do when a tool is not found.

## Which aqua version gets installed

Everything that installs aqua from the toolchain manifest installs a **pinned**
aqua version. It is never "whatever is latest".

That pin is load-bearing, not tidiness. `aqua-installer` always finishes by
running `aqua update-aqua`, and with no version argument that resolves *latest*
through an **unauthenticated** `GET /repos/aquaproj/aqua/releases/latest`. CI
runners share an egress IP and exhaust GitHub's 60 requests/hour anonymous quota,
after which the install dies with a `403 API rate limit exceeded` — even though
the pinned download itself succeeded. Passing the version turns the call into
`aqua update-aqua <version>`, which needs no API lookup at all. Checksum and
SLSA/cosign verification still run exactly as before.

### One source of truth

| Site | How it gets the version |
| --- | --- |
| `toolchain/aqua-version.txt` | **The source of truth** (`v2.66.1`), next to the manifest it installs. Core does not install aqua. |
| `.github/workflows/*.yml` | Read the file via `.github/scripts/aqua-version.sh`. No literal to drift. |
| `images/golem-runner/Dockerfile` | `ARG AQUA_VERSION`, necessarily a literal — `docker build` cannot run a script. |

Because that last one must restate the version, two checks enforce agreement
rather than merely requesting it in a comment:

- **`.github/scripts/check-aqua-version-drift.sh`** compares the Dockerfile's
  `ARG AQUA_VERSION` against `aqua-version.txt`. Static and checkout-only, so it
  runs on **every PR** from every workflow that installs aqua, and catches drift
  in either direction.
- **`images/golem-runner/tests/verify-manifest-current.sh`** compares the
  aqua actually **baked into a candidate image** against `aqua-version.txt`,
  catching an image that was simply never rebuilt. It needs a built image, so it
  runs at image-publish time.

To change the aqua version, edit `aqua-version.txt` **and** the Dockerfile's
`ARG AQUA_VERSION`, then rebuild `golem-runner`. The PR check will tell you if
you forget the second step.

## Verify your setup

Run the explicit environment check at any time:

```bash
gol preflight
```

It bypasses the success cache, **installs nothing**, and prints a report: for
every required tool, the copy that resolves on `PATH`, the version it reports,
the supported range, the verdict, and any other copies it shadows. Use `--check`
to make it fail on a missing or out-of-range tool (suitable for CI gating), and
`--json` for a machine-readable report. See
[`gol preflight`](/docs/cli-reference/preflight/).

## Troubleshooting

**`preflight: 1 required tool missing` on every command**

The preflight warns and lets the command run, and writes no success stamp, so
the warning repeats until the tool is installed. Run the command the warning
prints — typically:

```bash
gol plugin install tools && gol tools install syft
```

If installing or downloading fails with an authentication or rate-limit error,
run `gh auth login`.

**A tool resolves from an unexpected location**

Run `gol preflight` and read the *Tools* section — every other copy later on
`PATH` is listed as shadowed under the copy that wins.

**A tool is in the right place but behaves like the wrong version**

The same section states the version each resolved binary actually reports, so a
copy outside the supported range is flagged `OUT OF RANGE` rather than being
reported as fine. `in range` there means the version was read from that file and
lies inside the range.

## Related

- [Mandatory tool preflight](../mandatory-tool-preflight/) — the check policy
  (CI fail-fast vs. local warn).
- [Golem aqua registry](https://github.com/duplicateguid/golem/blob/main/toolchain/README.md) — how its packages
  are resolved and why the aqua policy allowlist is required.
- [Toolchain manifest](../../contributing/aqua-manifest/) — the pinned versions the `tools` plugin
  and the runner image install.
