// Package cmd — preflight.go is the composition root for the Golem
// preflight. It runs once, centrally, from the root command's
// PersistentPreRunE (see root.go) so every non-trivial command benefits from a
// single, consistent environment gate.
//
// It composes the individual checks — required-tool ranges, mintaka version
// skew and plugin verification — into one preflight.Run
// call, honoring the success cache and the --skip-preflight /
// GOLEM_SKIP_PREFLIGHT bypass. The preflight only CHECKS: it never
// installs tools, bootstraps aqua, syncs a manifest, edits shell profiles or
// changes PATH, so golem checks and runs exactly the tools the user's shell
// resolves. The report-only workspace-drift check runs every invocation because
// it performs no subprocess or network call.
package cmd

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
	"github.com/spf13/cobra"
)

// configDirFn is the seam for resolving the config dir the success stamp lives
// in. Overridable in tests.
var configDirFn = config.ConfigDir

// ── preflight orchestration seams ──────────────────────────────────────────
//
// The composed preflight is assembled from these variables so tests can drive
// the wiring — ordering, the CI/local split, the skip bypass and the cache-hit
// short-circuit — without any real tools, network or filesystem work.

// preflightRunFn is the seam for the cache-gated preflight policy. Overridable
// in tests so the composed check runs (or is skipped) deterministically.
var preflightRunFn = preflight.Run

// isCIFn reports whether Golem runs in CI; it selects each check's fail-fast
// (CI) vs warn-and-continue (local) policy.
var isCIFn = preflight.IsCI

// preflightCacheTTLFn sources the stamp TTL from Golem config.
var preflightCacheTTLFn = config.PreflightCacheTTL

// pluginDirFn resolves the directory scanned for installed plugins.
var pluginDirFn = config.PluginDir

// requiresBinaryFn resolves whether the operation-scoped requirements include a
// given binary, gating the mintaka check. Overridable in tests.
var requiresBinaryFn = toolreq.Requires

// The composed checks, each behind a seam so the composition order and the
// short-circuit-on-first-failure behaviour are unit-testable in isolation.
var (
	// toolCheckFn verifies the required tools against their ranges — scoped
	// to the operations the running command performs. Locally it warns;
	// in CI it fails fast. It never installs.
	toolCheckFn = func(ci bool, ops []toolreq.Operation, w io.Writer) error {
		return preflight.ToolCheck{CI: ci, Operations: ops, Stderr: w}.Check()
	}

	// mintakaSkewFn verifies the installed mintaka MAJOR is compatible with this
	// CLI's repo-version JSON contract. It runs AFTER toolCheckFn; a definite
	// skew hard-fails in CI and warns locally.
	mintakaSkewFn = func(ci bool, w io.Writer) error {
		return preflight.MintakaSkewCheck{CI: ci, Stderr: w}.Check()
	}

	// pluginCheckFn reports on mandatory/recommended plugins (report-only) and,
	// when cliMajor > 0, warns on any plugin whose golemMajor differs.
	pluginCheckFn = func(ci bool, pluginDir string, cliMajor int, w io.Writer) error {
		return preflight.PluginCheck{CI: ci, PluginDir: pluginDir, CLIMajor: cliMajor, Stderr: w}.Check()
	}
)

// skipPreflightCommands lists the command PATHS that must keep working in a
// broken environment and therefore never run the preflight at all: the
// version/help/completion utilities, `preflight` itself, and
// `ci detect`, which CI invokes to inspect repo shape before any
// toolchain exists. Every other command — build, deploy, publish, test, init,
// generate, eject, config, cluster, plugin — runs the gate so a misconfigured
// toolchain is reported early and consistently.
//
// This list stays small by design. It answers "must this command survive a
// broken environment?", NOT "does this command need tools" — that second
// question is answered per operation by [commandOperations], so a
// metadata-only command demands no tools without needing an entry here.
//
// Keys are command paths (see [commandPath]), matched against the whole parent
// chain, so an entry covers its subtree — `completion bash` is exempt via
// `completion` — and a leaf name can never exempt an unrelated command
// elsewhere in the tree.
var skipPreflightCommands = map[string]bool{
	"version":    true,
	"help":       true,
	"completion": true,
	"preflight":  true,
	"ci detect":  true,
}

// skipPreflightExactCommands are exempt themselves but, unlike
// [skipPreflightCommands], NOT their subtree.
//
// `update` is the CLI self-updater, and it is the way out of a broken
// environment, so it must never be blocked by one. `update workspace` manages
// repository files and keeps the gate.
var skipPreflightExactCommands = map[string]bool{
	"update": true,
}

// skipsPreflight reports whether cmd is listed in [skipPreflightExactCommands],
// or cmd or any of its ancestors is listed in [skipPreflightCommands].
func skipsPreflight(cmd *cobra.Command) bool {
	if skipPreflightExactCommands[commandPath(cmd)] {
		return true
	}
	for c := cmd; c != nil; c = c.Parent() {
		if skipPreflightCommands[commandPath(c)] {
			return true
		}
		if !c.HasParent() {
			break
		}
	}
	return false
}

// runPreflight is the central preflight entry point invoked from the root
// command's PersistentPreRunE. It short-circuits for the skip-list utilities and
// for an explicit bypass (--skip-preflight / GOLEM_SKIP_PREFLIGHT), otherwise it
// runs the cache-gated composed check and the report-only drift nag. A non-nil return
// aborts the command with the check's actionable error (the CI hard gates);
// local checks warn and continue, returning nil without stamping the cache.
func runPreflight(cmd *cobra.Command) error {
	// Recorded before any early return: a tool the preflight does not check can
	// be missing in any command, and its error names that command.
	toolexec.SetCommand(cmd.CommandPath())

	if skipsPreflight(cmd) {
		// The skip list answers "must this command survive a broken
		// environment?", which is a question about subprocesses and the network.
		// Drift detection is neither — it is pure file I/O — so it can and must
		// still run here. Sitting downstream of this return is the only reason
		// --fail-on-drift was advertised on `version`, `preflight`, `completion`
		// and `ci detect` while being structurally unable to fire on them.
		// An explicit bypass still short-circuits it, as below.
		if !preflight.SkipRequested() {
			runDriftPreflight(cmd)
		}
		return nil
	}

	// An explicit bypass short-circuits *everything* — the composed check and the
	// drift nag — so debugging with --skip-preflight leaves the
	// environment untouched. It is still announced unmissably.
	if preflight.SkipRequested() {
		preflight.WarnSkip(os.Stderr)
		return nil
	}

	if err := preflightRunFn(preflight.Options{
		ConfigDir: configDirFn(),
		TTL:       preflightCacheTTLFn(),
		Scope:     preflightScope(cmd),
		Check:     composedPreflightCheck(cmd),
		Stderr:    os.Stderr,
	}); err != nil {
		return err
	}

	// Report-only workspace drift check. Detection is pure file I/O — no
	// subprocess, no network — so it is safe on the cache-hit path and runs on
	// every invocation, preserving the --fail-on-drift gate's semantics.
	runDriftPreflight(cmd)
	return nil
}

// preflightScope describes what the check about to run will actually verify, so
// the success cache can be keyed to it.
//
// It MUST be derived from the same inputs [composedPreflightCheck] uses —
// [operationsForCommand] for the tool scope and [isCIFn] for the strict/
// permissive policy — because the stamp it produces is a claim about that
// check. A scope wider than the check performed would let a run vouch for tools
// it never looked at, which is the defect this exists to close.
func preflightScope(cmd *cobra.Command) preflight.Scope {
	return preflight.Scope{
		Operations: operationsForCommand(cmd),
		Strict:     isCIFn(),
		CLIVersion: Version,
	}
}

// composedPreflightCheck builds the [preflight.CheckFunc] run on a cache miss
// for the command about to execute: the operation-scoped tool checks, then the
// plugin check.
//
// A tolerated outcome ([preflight.ErrTolerated]) does not stop the sequence:
// the later checks still run and warn, and the tolerated outcome is returned at
// the end so [preflight.Run] continues the command without stamping.
//
// The toolchain checks are scoped to the operations cmd performs: the
// required set is narrowed, and the mintaka check runs only when mintaka is in
// that scope, so `gol repo-version` does not demand task and `golem
// validate` does not demand syft.
// Because [preflight.Run] invokes it only on a cache miss, none of this work
// happens on the hot path.
func composedPreflightCheck(cmd *cobra.Command) preflight.CheckFunc {
	ci := isCIFn()
	major := cliMajor()
	ops := operationsForCommand(cmd)
	return preflight.RunAll(
		func() error { return scopedToolChecks(ci, ops) },
		func() error { return pluginCheckFn(ci, pluginDirFn(), major, os.Stderr) },
	)
}

// scopedToolChecks runs the two operation-scoped checks — required-tool ranges
// and mintaka version skew — in dependency order, returning on the first hard
// failure and otherwise on any tolerated outcome, as [preflight.RunAll] does.
//
// An empty ops means the command performs no toolchain work, so both are
// skipped: it demands no tools rather than all of them.
func scopedToolChecks(ci bool, ops []toolreq.Operation) error {
	if len(ops) == 0 {
		return nil
	}
	return preflight.RunAll(
		func() error { return toolCheckFn(ci, ops, os.Stderr) },
		func() error {
			return runWhenRequired(ops, "mintaka", func() error { return mintakaSkewFn(ci, os.Stderr) })
		},
	)()
}

// runWhenRequired invokes check only when the requirements scoped to ops
// include binary.
func runWhenRequired(ops []toolreq.Operation, binary string, check func() error) error {
	if !requiresBinaryFn(ops, binary) {
		return nil
	}
	return check()
}

// cliMajor returns this CLI build's major version as an int, or 0 when it cannot
// be parsed (e.g. a "dev" build). A 0 disables the report-only plugin
// golemMajor comparison, which needs a concrete CLI major to compare
// against.
func cliMajor() int {
	head, _, _ := strings.Cut(Version, ".")
	n, err := strconv.Atoi(head)
	if err != nil {
		return 0
	}
	return n
}
