+++
title = 'The CLI Updates Itself Within Its Major Line'
draft = false
icon = "description"
weight = 70
description = 'Golem updates itself daily, never crosses a major version without being asked, and installs only binaries whose release attestation verifies.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["cli", "release", "supply-chain"]
+++

## Context

A CLI that keeps itself current spares users from running stale builds, but self-update is also a
way to put new code on a machine during an unrelated command. Two risks follow. GitHub's "latest
release" is global, so an install on an older major line would jump into breaking changes as soon
as a new major is published. And a checksum published in the same release as the binary can be
replaced together with it, so it proves nothing about where the binary came from.

## Decision

- **On by default, once a day.** With `auto-update` enabled in `config.yaml` (the default), the CLI
  checks GitHub releases at most once every 24 hours. When a newer release is found it downloads the
  binary, regenerates shell completion and re-executes the current command. The automatic check
  never interrupts the command: a failed query is logged at debug level.
- **On demand.** `gol update` updates regardless of the setting and the daily throttle.
- **Never across a major line without a request.** When the newest release is on another major, the
  CLI installs the newest release on its current major and says the new major exists.
  `gol update --allow-major` or `gol update --version <tag>` crosses the line; the two flags are
  mutually exclusive.
- **Verified before installed.** No downloaded binary is installed until
  `gh attestation verify` succeeds against the release workflow's signing identity, matched exactly
  as a certificate identity pinned to the release ref (`refs/heads/main`). A failure leaves the
  existing binary untouched.
- **One exception while the repository is private.** GitHub offers no artifact attestations on a
  private repository owned by a personal account, so releases cut while `duplicateguid/golem` is
  private carry none. A failed verification is let through, with a warning, only when GitHub,
  asked through the user's authenticated `gh`, reports both that no attestation exists for the
  downloaded bytes and that the repository is private. Any other outcome is the usual rejection.
- **System directories.** A binary in a directory the user cannot write is downloaded as the user
  and placed with `sudo install`.

## Consequences

- Updating needs `gh`. Without it on `PATH`, the automatic check is skipped.
- A new major reaches a user only when they ask for it.
- An attestation cannot be swapped with the binary the way a checksum can, so a compromised release
  asset is refused once the repository is public. While it is private, a replaced release asset is
  installed with only the warning: this risk is accepted until the repository is made public, and
  releases cut while private stay unattested.
- The signing workflow path and source ref are constants in
  `projects/golem/internal/updater/verify.go`; moving the release workflow means changing them.
- See the [`gol update` reference](../../../cli-reference/update/) for the flags.
