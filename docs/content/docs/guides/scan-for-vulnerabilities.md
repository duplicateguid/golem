+++
title = "Scan for Vulnerabilities"
description = "Scan the repository and its images, read what was found, and fix or ignore a finding."
icon = "security"
date = "2026-12-31T00:00:00+00:00"
lastmod = "2026-12-31T00:00:00+00:00"
draft = false
toc = true
weight = 140
+++

You end up with a list of the known vulnerabilities in your dependencies and images, and with each one fixed
or ignored for a stated reason.

## What you need

- `grype` and `syft`. The [`tools` plugin](../../plugins/tools/) installs them.
- Network access. Grype downloads its vulnerability database the first time, which can take a minute or two.

The examples use a Go project that requires an old version of `golang.org/x/text`, and an image that holds
its binary.

## Steps

1. **Build, then list what there is to scan.** `gol build sbom` writes a list of packages (an SBOM) for the
   repository and for every image:

   ```console
   $ gol build
   $ gol build sbom
   Generated SBOMs for 1 container image(s)
   SBOM generation complete
   ```

   You can skip this step, but then only the files in the repository are scanned, not the images.

2. **Scan:**

   ```console
   $ gol validate security
   Running security scan...

   === Grype scan: api-1.0.0-dev.3.h422bd24-sbom.spdx ===
   No vulnerabilities found

   === Grype scan: shop-1.0.0-dev.3.h422bd24-sbom.spdx ===
   NAME               INSTALLED  FIXED IN  TYPE       VULNERABILITY        SEVERITY  EPSS         RISK
   golang.org/x/text  v0.3.7     0.3.8     go-module  GHSA-69ch-w2m2-3vjp  High      2.0% (81st)  1.5
   golang.org/x/text  v0.3.7     0.39.0    go-module  GHSA-jpjm-c3r5-q96r  High      0.5% (42nd)  0.4
   golang.org/x/text  v0.3.7     0.41.0    go-module  GO-2026-6629         High      0.5% (41st)  0.3
   ```

3. **Read the result.** There is one table per image and one for the repository, here `shop`.

   - `FIXED IN` is the first version without the problem. Empty means there is no fix yet.
   - `EPSS` estimates how likely the vulnerability is to be exploited, and `RISK` combines that with the
     severity. Start with the highest.
   - The image is clean although its binary uses the same package: for Go, Golem lets Grype leave out
     vulnerable code that is not in the binary. The repository table goes by `go.mod` as well.

   To see which files a finding comes from, read the reports:

   ```console
   $ jq -r '.runs[].results[] | [.ruleId, .locations[0].physicalLocation.artifactLocation.uri] | @tsv' \
       artifacts/sarif/security/*.sarif
   GHSA-jpjm-c3r5-q96r-golang.org/x/text	/artifacts/projects/api/api.exe
   GHSA-jpjm-c3r5-q96r-golang.org/x/text	/projects/api/go.mod
   ...
   ```

4. **Fix what you can.** Update the package to the highest `FIXED IN` version, then build, list and scan
   again. The scan reads the SBOMs, so without a new `gol build sbom` it repeats the old result:

   ```console
   $ (cd projects/api && go get golang.org/x/text@v0.41.0)
   $ gol build
   $ gol build sbom
   $ gol validate security
   ...
   === Grype scan: shop-1.0.0-dev.3.h422bd24-sbom.spdx ===
   No vulnerabilities found
   ```

## Ignore a finding

When a finding does not affect you, or has no fix, name it in a `.grype.yaml` at the root of the repository and
say why:

```yaml
ignore:
  - vulnerability: GHSA-69ch-w2m2-3vjp
    package:
      name: golang.org/x/text
    reason: only fixed language tags are parsed
```

The next `gol validate security` leaves it out, with no new SBOM needed. Commit the file. Grype's documentation
lists [what else a rule can match](https://oss.anchore.com/docs/guides/vulnerability/filter-results/).

To leave out a whole folder, such as vendored samples, use
[`scan.exclude`](../../configuration/golem-yaml/#scan-exclusions) in `.golem.yaml`, and run `gol build sbom` again.
An `exclude:` list in `.grype.yaml` has no effect.

## Make findings fail the command

`gol validate security` succeeds whatever it finds. To make it fail from a severity up, add this to `.grype.yaml`:

```yaml
fail-on-severity: high
```

```console
$ gol validate security
...
  security scan failed: 1 grype scan(s) failed: shop-1.0.0-dev.3.h422bd24-sbom.spdx: exit status 2
$ echo $?
1
```

The generated `ci.yaml` does not run this scan. Add a job of your own if a finding should stop a pull request.

## Check it

`gol validate security` prints one section per image and one for the repository, and each finding left in them is
one you know about. The first lines say `Security scan mode: sbom`. If they say `filesystem`, there were no SBOMs
and the images were not scanned.

## What goes wrong

| You see | Cause and fix |
|---|---|
| `could not determine source` from `gol build sbom`, with `podman: no host address` | Syft cannot reach your container engine. With rootless Podman, start its socket: `systemctl --user start podman.socket` |
| `SARIF report could not be attributed to a cataloguer: ... unexpected end of JSON input` | An SBOM is empty because `gol build sbom` failed earlier. Fix that, and run it again |
| An image has no section | It was not built at the current version, so it got no SBOM. A new commit changes the version: run `gol build images`, then `gol build sbom` |
| A finding you fixed is still there | The SBOM is old, or old output is still in `artifacts/`. Build, then run `gol build sbom` |

## Reference

- [`gol validate security`](../../cli-reference/validate/#gol-validate-security), including
  [`gol validate charts`](../../cli-reference/validate/#gol-validate-charts), which checks Helm charts with Semgrep
- [`gol build sbom`](../../cli-reference/build/#gol-build-sbom) and
  [what a repository scan skips](../../cli-reference/build/#what-a-repository-scan-skips)
- [Scan files](../../configuration/scan-files/): the history of your scans
- [Security scans in the CI stats](../../ci-cd/reusable-workflows/#security-scans-in-the-stats)
