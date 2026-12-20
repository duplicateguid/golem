package cmd

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/spf13/cobra"
)

// stubPreflightSeams neutralizes every external side effect of runPreflight so
// tests exercise only the wiring: the legacy-setup hint, the deprecated-key
// warning, drift detection and the config lookups become deterministic no-ops.
// Individual tests then swap the specific seam under test.
func stubPreflightSeams(t *testing.T) {
	t.Helper()
	swapFunc(t, &configDirFn, func() string { return t.TempDir() })
	swapFunc(t, &preflightCacheTTLFn, func() time.Duration { return time.Hour })
	swapFunc(t, &pluginDirFn, func() string { return t.TempDir() })
	swapFunc(t, &isCIFn, func() bool { return false })
	// Keep drift detection out of the picture: point it at an empty dir so it is
	// not a golem workspace and short-circuits.
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return t.TempDir(), nil })
}

// rangeCmdNoopToolCheck is a toolCheckFn that verifies nothing and passes.
func rangeCmdNoopToolCheck(bool, []toolreq.Operation, io.Writer) error { return nil }

func TestSkipPreflightCommands_ExactSet(t *testing.T) {
	want := map[string]bool{"version": true, "help": true, "completion": true, "preflight": true, "ci detect": true}
	if len(skipPreflightCommands) != len(want) {
		t.Fatalf("skipPreflightCommands = %v, want exactly %v", skipPreflightCommands, want)
	}
	for name := range want {
		if !skipPreflightCommands[name] {
			t.Errorf("expected %q to be in skipPreflightCommands", name)
		}
	}
}

func TestSkipPreflightCommands_ExcludesRealCommands(t *testing.T) {
	// init was dropped from the skip list; the mandatory gate now covers
	// every real command.
	shouldNotSkip := []string{"build", "deploy", "publish", "test", "init", "generate", "eject"}
	for _, name := range shouldNotSkip {
		if skipPreflightCommands[name] {
			t.Errorf("expected %q NOT to be in skipPreflightCommands", name)
		}
	}
}

func TestRunPreflight_SkippedCommandsShortCircuit(t *testing.T) {
	for name := range skipPreflightCommands {
		t.Run(name, func(t *testing.T) {
			stubPreflightSeams(t)
			ran := false
			swapFunc(t, &preflightRunFn, func(preflight.Options) error {
				ran = true
				return nil
			})
			if err := runPreflight(cmdAtPath(name)); err != nil {
				t.Fatalf("runPreflight(%q) returned error: %v", name, err)
			}
			if ran {
				t.Errorf("skipped command %q must not run the preflight", name)
			}
		})
	}
}

// TestSkipsPreflight_UpdateIsExemptButNotItsSubtree pins the update exemption: the bare
// self-updater must never be blocked by the gate, while the repository-managing
// `update` subcommands keep it.
func TestSkipsPreflight_UpdateIsExemptButNotItsSubtree(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "update", want: true},
		{path: "update workspace", want: false},
		{path: "build", want: false},
		{path: "completion bash", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := skipsPreflight(cmdAtPath(tt.path)); got != tt.want {
				t.Errorf("skipsPreflight(%q) = %t, want %t", tt.path, got, tt.want)
			}
		})
	}
}

// TestRunPreflight_ExactSkipDoesNotRunTheGate pins the exact-skip rule through
// runPreflight: bare `gol update` does not run the gate, while `update
// workspace` keeps it.
func TestRunPreflight_ExactSkipDoesNotRunTheGate(t *testing.T) {
	stubPreflightSeams(t)
	ran := false
	swapFunc(t, &preflightRunFn, func(preflight.Options) error {
		ran = true
		return nil
	})
	if err := runPreflight(cmdAtPath("update")); err != nil {
		t.Fatalf("runPreflight(update) returned error: %v", err)
	}
	if ran {
		t.Error("`gol update` must not run the preflight")
	}
	if err := runPreflight(cmdAtPath("update workspace")); err != nil {
		t.Fatalf("runPreflight(update workspace) returned error: %v", err)
	}
	if !ran {
		t.Error("`gol update workspace` must keep the gate")
	}
}

func TestRunPreflight_SkipRequestedShortCircuitsEverything(t *testing.T) {
	stubPreflightSeams(t)
	t.Setenv("GOLEM_SKIP_PREFLIGHT", "1")

	runCalled := false
	swapFunc(t, &preflightRunFn, func(preflight.Options) error {
		runCalled = true
		return nil
	})
	driftDetected := false
	swapFunc(t, &getwdForDriftFn, func() (string, error) {
		driftDetected = true
		return t.TempDir(), nil
	})

	out := captureStderr(t, func() {
		if err := runPreflight(&cobra.Command{Use: "build"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	if runCalled {
		t.Error("bypass must not run the composed preflight")
	}
	if driftDetected {
		t.Error("bypass must not run the drift check")
	}
	if !strings.Contains(out, "preflight DISABLED") {
		t.Errorf("bypass must emit the unmissable warning, got %q", out)
	}
}

func TestRunPreflight_PassesConfiguredOptions(t *testing.T) {
	stubPreflightSeams(t)
	swapFunc(t, &configDirFn, func() string { return "/tmp/golem-cfg" })
	swapFunc(t, &preflightCacheTTLFn, func() time.Duration { return 7 * time.Hour })
	swapFunc(t, &isCIFn, func() bool { return true })

	var got preflight.Options
	swapFunc(t, &preflightRunFn, func(opts preflight.Options) error {
		got = opts
		return nil
	})

	if err := runPreflight(cmdAtPath("build")); err != nil {
		t.Fatalf("runPreflight returned error: %v", err)
	}
	if got.ConfigDir != "/tmp/golem-cfg" {
		t.Errorf("ConfigDir = %q, want %q", got.ConfigDir, "/tmp/golem-cfg")
	}
	if got.TTL != 7*time.Hour {
		t.Errorf("TTL = %v, want %v", got.TTL, 7*time.Hour)
	}
	wantScope := preflight.Scope{
		Operations: []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion},
		Strict:     true,
		CLIVersion: Version,
	}
	if !sameOperations(got.Scope.Operations, wantScope.Operations) ||
		got.Scope.Strict != wantScope.Strict || got.Scope.CLIVersion != wantScope.CLIVersion {
		t.Errorf("Scope = %+v, want %+v", got.Scope, wantScope)
	}
	if got.Check == nil {
		t.Error("Check must be wired for a real command")
	}
}

func TestRunPreflight_HardGateErrorPropagates(t *testing.T) {
	stubPreflightSeams(t)
	sentinel := errors.New("required tools missing in CI")
	swapFunc(t, &preflightRunFn, func(opts preflight.Options) error {
		return opts.Check() // simulate a cache miss so the composed check runs
	})
	swapFunc(t, &toolCheckFn, func(bool, []toolreq.Operation, io.Writer) error { return sentinel })

	err := runPreflight(&cobra.Command{Use: "build"})
	if err == nil {
		t.Fatal("expected hard-gate error to propagate, got nil")
	}
	if !errors.Is(err, sentinel) {
		t.Errorf("error = %v, want %v", err, sentinel)
	}
}

// `init` is deliberately unmapped in commandOperations, so it resolves to every
// requirement and every composed check is in scope — which is what makes
// it the right command for asserting the full order.
func TestComposedPreflightCheck_OrderAndShortCircuit(t *testing.T) {
	tests := []struct {
		name          string
		failAt        string // which step returns a hard error ("" = none)
		tolerateAt    string // which step returns a tolerated outcome ("" = none)
		wantOrder     []string
		wantErr       bool
		wantTolerated bool
	}{
		{name: "all pass", failAt: "", wantOrder: []string{"tool", "semver", "plugin"}},
		{name: "tool fails first", failAt: "tool", wantOrder: []string{"tool"}, wantErr: true},
		{name: "semver check fails", failAt: "semver", wantOrder: []string{"tool", "semver"}, wantErr: true},
		{name: "plugin fails", failAt: "plugin", wantOrder: []string{"tool", "semver", "plugin"}, wantErr: true},
		// A tolerated outcome must not short-circuit: every later check
		// still runs and warns, and the outcome surfaces at the end.
		{name: "tool tolerated keeps going", tolerateAt: "tool",
			wantOrder: []string{"tool", "semver", "plugin"}, wantTolerated: true},
		{name: "semver tolerated keeps going", tolerateAt: "semver",
			wantOrder: []string{"tool", "semver", "plugin"}, wantTolerated: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubPreflightSeams(t)
			var order []string
			mk := func(step string) error {
				order = append(order, step)
				if tt.failAt == step {
					return errors.New(step + " boom")
				}
				if tt.tolerateAt == step {
					return fmt.Errorf("%w: %s warned", preflight.ErrTolerated, step)
				}
				return nil
			}
			swapFunc(t, &toolCheckFn, func(bool, []toolreq.Operation, io.Writer) error { return mk("tool") })
			swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { return mk("semver") })
			swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { return mk("plugin") })

			err := composedPreflightCheck(cmdAtPath("init"))()
			assertComposedOutcome(t, err, tt.wantErr, tt.wantTolerated)
			if strings.Join(order, ",") != strings.Join(tt.wantOrder, ",") {
				t.Errorf("order = %v, want %v", order, tt.wantOrder)
			}
		})
	}
}

// assertComposedOutcome distinguishes the composed check's three outcomes:
// success, a hard failure, and a tolerated warn-and-continue.
func assertComposedOutcome(t *testing.T, err error, wantErr, wantTolerated bool) {
	t.Helper()
	tolerated := errors.Is(err, preflight.ErrTolerated)
	switch {
	case wantErr && (err == nil || tolerated):
		t.Fatalf("err = %v, want a hard failure", err)
	case tolerated != wantTolerated:
		t.Fatalf("tolerated = %v (err %v), want %v", tolerated, err, wantTolerated)
	case !wantErr && !wantTolerated && err != nil:
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestComposedPreflightCheck_PropagatesCIFlag(t *testing.T) {
	tests := []struct {
		name string
		ci   bool
	}{
		{"local", false},
		{"ci", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubPreflightSeams(t)
			swapFunc(t, &isCIFn, func() bool { return tt.ci })

			var toolCI, semverCI, pluginCI bool
			swapFunc(t, &toolCheckFn, func(ci bool, _ []toolreq.Operation, _ io.Writer) error { toolCI = ci; return nil })
			swapFunc(t, &semverCheckFn, func(ci, _ bool, _ string, _ io.Writer) error { semverCI = ci; return nil })
			swapFunc(t, &pluginCheckFn, func(ci bool, _, _ string, _ io.Writer) error { pluginCI = ci; return nil })

			if err := composedPreflightCheck(cmdAtPath("init"))(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if toolCI != tt.ci || semverCI != tt.ci || pluginCI != tt.ci {
				t.Errorf("CI flag not threaded: tool=%v semver=%v plugin=%v want %v",
					toolCI, semverCI, pluginCI, tt.ci)
			}
		})
	}
}

// A cache hit is modeled by a preflightRunFn that returns without invoking the
// composed Check; the individual checks must therefore never run.
func TestRunPreflight_CacheHitDoesNotRunChecks(t *testing.T) {
	stubPreflightSeams(t)
	checksRan := false
	record := func() { checksRan = true }
	swapFunc(t, &toolCheckFn, func(bool, []toolreq.Operation, io.Writer) error { record(); return nil })
	swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { record(); return nil })
	swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { record(); return nil })

	// Cache hit: Run returns nil without calling opts.Check.
	swapFunc(t, &preflightRunFn, func(preflight.Options) error { return nil })

	if err := runPreflight(&cobra.Command{Use: "build"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if checksRan {
		t.Error("on a cache hit no composed check should run (no subprocess/network)")
	}
}

func TestRunPreflight_CacheMissRunsChecks(t *testing.T) {
	stubPreflightSeams(t)
	checksRan := false
	swapFunc(t, &toolCheckFn, func(bool, []toolreq.Operation, io.Writer) error { checksRan = true; return nil })
	swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { return nil })
	swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { return nil })

	// Cache miss: Run invokes opts.Check.
	swapFunc(t, &preflightRunFn, func(opts preflight.Options) error { return opts.Check() })

	if err := runPreflight(&cobra.Command{Use: "build"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !checksRan {
		t.Error("on a cache miss the composed check should run")
	}
}
