// Package docsagreement holds the guards that assert a documentation page
// agrees with the source of truth it cites — a pinned version, a task name —
// and the sweep that keeps removed commands out of hand-written text.
//
// They are kept apart from the integration package for one reason: to run on
// docs-only pull requests. ci.yaml skips its build and tests when a change is
// only docs/** and root *.md, so a guard that lives only there never runs on
// the very edit it exists to catch; the drift merges green and fails the next
// unrelated PR instead. ci.yaml calls docs-link-check.yml on every pull request,
// and that runs this package directly. The integration tier runs
// ./tests/integration/..., so these guards also run with the other tests.
//
// That job has no golem binary, so this package must never need one: no
// TestMain, no harness.MustResolveGolemBin, nothing that execs GOLEM_BIN.
// Anything that does belongs in the integration package. A guard added here is
// picked up by the docs job automatically — it runs the whole package, not a
// list of test names that could silently stop matching.
package docsagreement
