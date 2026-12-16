+++
title = 'Test Tiers and Isolation From the Machine'
draft = false
icon = "description"
weight = 110
description = 'How tests are tiered, how they are kept away from the real configuration, and how test instruments are written and proven.'
[params]
  status = "Accepted"
  deciders = ""
  tags = ["testing", "test-instruments", "isolation"]
+++

## Context

A test that resolves the real config directory can overwrite a developer's
live configuration. In CI, tests run with the repository mounted read-only and
as uid 0, so assumptions that only hold on a developer's host either fail or
pass vacuously. Coverage numbers cannot show what a test instrument is blind
to: a snapshot helper that skips directories cannot see a directory mode
change, however often it runs.

## Decision

### Tiers

- **Unit tests** run in the pinned Go build image as part of
  `gol build go golem` in CI, and locally with `go test ./...` in
  `projects/golem`.
- **Integration tests** (build tag `integration`) and **golden tests** (tag
  `golden`) run the built binary (`GOLEM_BIN`) against fixtures in
  `projects/golem/tests/fixtures`, with `task integration:local`, or with
  `task integration:run` in the pinned Go build image with the repository
  mounted read-only, as CI runs them.
- **End-to-end tests** (tag `e2e`) are opt-in and run against real build
  images; each skips when its image is absent.
- **Binary coverage** comes from `task integration:local-cover`.
- **Repository invariants** (banned terms, bootstrap wiring, toolchain pins,
  docs agreeing with sources, removed vocabulary) are guards in the integration
  tier.

### Isolation

- In a test binary every config-directory resolver panics when it resolves a
  directory outside the temp dir (`guardTestDir`).
- A package whose tests touch configuration has a `TestMain` that calls
  `os.Exit(config.RunIsolated(m))`. It points `HOME`, `XDG_CONFIG_HOME` and
  `XDG_DATA_HOME` at a fresh temp dir and unsets `GOLEM_CONFIG_DIR`, for the
  test binary and any `gol` it starts (see
  [Per-User Configuration Directory](../per-user-config-directory/)).
- Every writable path is a `t.TempDir()`.
- A test never creates a failure with `chmod`, because CI runs as uid 0; it
  nests paths or uses a seam instead. The few unavoidable root skips are
  counted in `tests/harness/rootskip_ledger_test.go`.

### Test instruments

- Snapshot helpers copy the reference shape (`snapshotTree` in
  `internal/chartprofile`, `snapshotRepo` in `cmd/deploy`): every entry's
  mode, directories included, plus the size and sha256 of regular files.
- Token and version checks extract the value and compare with `==`, or use
  `harness.ContainsWholeToken`.
- `if info.IsDir() { return nil }` in a snapshot helper, or a bare
  `strings.Contains` or `grep -q` against a version, is a finding on sight.
- Copies of an instrument are audited as a set.
- An instrument is proven by mutating the behaviour it guards. One with no
  production path on an axis is recorded as "not load-bearing on axis X",
  together with the trigger for re-checking it.

## Consequences

- A new package that touches configuration needs the isolating `TestMain`; a
  new snapshot helper starts from the reference shape.
- Tests behave the same on a developer machine and in CI, because neither the
  real home directory nor the current user's privileges decide the outcome.

## Alternatives considered

- **One shared helper per instrument.** Rejected: the copies span shell, test
  and production code, and the test suites cannot import each other's test
  helpers.
