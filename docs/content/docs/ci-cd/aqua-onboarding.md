+++
title = "aqua onboarding"
description = "The single place a new developer is pointed to for a working Golem toolchain: authenticate gh, install the tools plugin, and let it install the required toolchain with aqua."
icon = "rocket_launch"
date = "2026-08-18T00:00:00+00:00"
lastmod = "2026-11-15T00:00:00+00:00"
draft = false
toc = true
weight = 423
+++

This is the one page to read to get a working Golem toolchain as a new
developer. The goal is **minimal manual work**, with every step explicit: Golem
core checks your tools, but it never installs them behind your back.

## TL;DR

```bash
gh auth login
gol plugin install tools && gol tools install
```

The opt-in `tools` plugin installs every tool Golem checks — including the
private `mintaka` — at the versions pinned in the
[toolchain manifest](../aqua-manifest/), using your [aqua](https://aquaproj.github.io)
and your aqua **global config**. It adds a tool only when it is missing or
below the minimum, and never downgrades one. `docker` is only checked: install
Docker Engine or Docker Desktop yourself. If your shell still needs aqua's
`bin/` on `PATH` or the `AQUA_GLOBAL_CONFIG` / `AQUA_POLICY_CONFIG` exports, the
plugin prints the lines and the file to add them to. Then confirm:

```bash
gol preflight
```

`gh` has to be authenticated with access to the `duplicateguid` organisation
because `mintaka` lives in the **private** `duplicateguid/mintaka` repository.

Core installs no tools: it only checks what is on your `PATH` against
[minimum supported versions](../mandatory-tool-preflight/#supported-versions).
Installing is the `tools` plugin's job, and you run it when you choose to.

## You do not have to use aqua

Core checks **whatever resolves first on `PATH`**. A tool installed by your
package manager or downloaded by hand is fine, as long as its version is inside
the supported range. When one is missing or out of range, the preflight prints a
copy-pasteable fix with both options — the plugin, which installs the tool, and
a manual download of the range's minimum version, which only fetches the
archive as a starting point (you extract the binary onto your `PATH` yourself):

```text
    → gol plugin install tools && gol tools install mintaka
      or download manually: gh release download v1.2.0 --repo duplicateguid/mintaka --pattern 'mintaka_1.2.0_linux_amd64.tar.gz' (then extract `mintaka` onto your PATH)
```

The prebuilt `tools` plugin is published for linux/amd64. On other platforms the
hint offers only the manual download. See
[the remediation hint](../mandatory-tool-preflight/#the-remediation-hint).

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
| `projects/golem-tools/manifest/aqua-version.txt` | **The source of truth** (`v2.66.1`), next to the manifest it installs. Core does not install aqua. |
| `.github/workflows/*.yml` | Read the file via `.github/scripts/aqua-version.sh`. No literal to drift. |
| `containers/golem-runner/Dockerfile` | `ARG AQUA_VERSION`, necessarily a literal — `docker build` cannot run a script. |

Because that last one must restate the version, two checks enforce agreement
rather than merely requesting it in a comment:

- **`.github/scripts/check-aqua-version-drift.sh`** compares the Dockerfile's
  `ARG AQUA_VERSION` against `aqua-version.txt`. Static and checkout-only, so it
  runs on **every PR** from every workflow that installs aqua, and catches drift
  in either direction.
- **`containers/golem-runner/tests/verify-manifest-current.sh`** compares the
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
gol plugin install tools && gol tools install mintaka
```

If installing or downloading `mintaka` fails with a not-found or authentication
error, `gh` is probably not authenticated with access to the private repository;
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
- [Golem aqua registry](https://github.com/duplicateguid/golem/blob/master/projects/golem-tools/manifest/README.md) — how private packages like `mintaka`
  are resolved and why the aqua policy allowlist is required.
- [Toolchain manifest](../aqua-manifest/) — the pinned versions the `tools` plugin
  and the runner image install.
