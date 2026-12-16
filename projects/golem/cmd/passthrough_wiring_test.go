package cmd

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/spf13/cobra"
)

// passthroughCommands lists the commands that set DisableFlagParsing so they can
// forward their command line verbatim. Derived from the live command tree rather
// than hardcoded, so a passthrough command added later is covered automatically
// — which is the point of binding the global flags centrally instead of per
// command.
func passthroughCommands(t *testing.T) []*cobra.Command {
	t.Helper()
	var found []*cobra.Command
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.DisableFlagParsing {
			found = append(found, c)
		}
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)
	return found
}

// TestPassthroughCommands_InstrumentSeesThem is a guard on the instrument, not
// on the product.
//
// A tree walk that silently matches nothing produces a clean sweep
// indistinguishable from a real one. The known passthrough is repo-version, so
// finding none means the walk is broken and every result derived from it is
// worthless.
func TestPassthroughCommands_InstrumentSeesThem(t *testing.T) {
	found := passthroughCommands(t)

	if len(found) < 1 {
		t.Fatalf("the command-tree walk found only %d passthrough commands, want at least 1; "+
			"the walk is broken and any sweep built on it proves nothing", len(found))
	}

	paths := make([]string, 0, len(found))
	for _, c := range found {
		paths = append(paths, c.CommandPath())
	}
	joinedPaths := strings.Join(paths, ", ")
	for _, want := range []string{"repo-version"} {
		if !strings.Contains(joinedPaths, want) {
			t.Errorf("expected passthrough command %q is missing from the walk; found: %s", want, joinedPaths)
		}
	}
}

// resetGlobalFlags restores the global flag values a case mutates, so the shared
// rootCmd is not left dirty for other tests in this package.
func resetGlobalFlags(t *testing.T) {
	t.Helper()
	flags := rootCmd.PersistentFlags()
	names := []string{"skip-preflight", "verbose", "fail-on-drift", "prerelease-name"}
	saved := make(map[string]string, len(names))
	for _, name := range names {
		if flag := flags.Lookup(name); flag != nil {
			saved[name] = flag.Value.String()
		}
	}
	t.Cleanup(func() {
		for name, value := range saved {
			if flag := flags.Lookup(name); flag != nil {
				_ = flag.Value.Set(value)
			}
		}
	})
}

// rootHookResult records what the real root PersistentPreRunE did.
type rootHookResult struct {
	composedRan bool
	stderr      string
}

// runRootHook drives rootCmd.PersistentPreRunE — the actual production wiring —
// for cmd with the given raw args, with every outbound seam stubbed.
//
// Going through the real hook is the whole point: calling passthrough.Bind
// directly would test the splitter (already covered in its own package) while
// proving nothing about whether the CLI ever calls it. An earlier draft of this
// file did exactly that, and passed unchanged with the wiring deleted.
func runRootHook(t *testing.T, cmd *cobra.Command, args []string) rootHookResult {
	t.Helper()
	resetGlobalFlags(t)

	result := rootHookResult{}
	swapFunc(t, &preflightRunFn, func(preflight.Options) error {
		result.composedRan = true
		return nil
	})
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return t.TempDir(), nil })
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) { return "", nil })

	var hookErr error
	result.stderr = captureStderr(t, func() {
		hookErr = rootCmd.PersistentPreRunE(cmd, args)
	})
	if hookErr != nil {
		t.Fatalf("root PersistentPreRunE(%q, %q) = %v, want nil", cmd.CommandPath(), args, hookErr)
	}
	return result
}

// globalFlagValue reads a global flag's current value off the real root command.
func globalFlagValue(t *testing.T, name string) string {
	t.Helper()
	flag := rootCmd.PersistentFlags().Lookup(name)
	if flag == nil {
		t.Fatalf("global flag %q is not registered on the root command", name)
	}
	return flag.Value.String()
}

// TestPassthrough_GlobalFlagsBindOnEveryForwardingCommand asserts the first half
// of that rule: a global flag written on a passthrough command line is applied
// by golem rather than forwarded into the wrapped tool that rejects it.
//
// Every real passthrough command is exercised, with every global flag, in both
// positions — the 32-case matrix from the issue, driven through production
// wiring.
func TestPassthrough_GlobalFlagsBindOnEveryForwardingCommand(t *testing.T) {
	tests := []struct {
		name      string
		flag      string
		before    []string
		after     []string
		wantValue string
	}{
		{
			name:      "skip-preflight",
			flag:      "skip-preflight",
			before:    []string{"--skip-preflight", "list"},
			after:     []string{"list", "--skip-preflight"},
			wantValue: "true",
		},
		{
			name:      "fail-on-drift",
			flag:      "fail-on-drift",
			before:    []string{"--fail-on-drift", "list"},
			after:     []string{"list", "--fail-on-drift"},
			wantValue: "true",
		},
		{
			name:      "verbose shorthand",
			flag:      "verbose",
			before:    []string{"-v", "list"},
			after:     []string{"list", "-v"},
			wantValue: "true",
		},
	}

	for _, cmd := range passthroughCommands(t) {
		for _, tt := range tests {
			for _, position := range []string{"before", "after"} {
				t.Run(cmd.CommandPath()+"/"+tt.name+"/"+position, func(t *testing.T) {
					args := tt.before
					if position == "after" {
						args = tt.after
					}

					runRootHook(t, cmd, args)

					if got := globalFlagValue(t, tt.flag); got != tt.wantValue {
						t.Errorf("--%s = %q after running %q on %q, want %q; "+
							"unbound, it is forwarded to the wrapped tool and rejected there",
							tt.flag, got, args, cmd.CommandPath(), tt.wantValue)
					}
				})
			}
		}
	}
}

// TestPassthrough_SkipPreflightActuallySkipsPreflight asserts the SECOND half of
// that rule — the half a stripping-only fix cannot deliver.
//
// Removing the flag before forwarding stops the wrapped tool rejecting it, which
// is visible, satisfying, and fixes nothing about the preflight: by the time a
// command's RunE runs, runPreflight has already decided. So this asserts the
// composed environment check was actually bypassed, not merely that nothing
// errored.
func TestPassthrough_SkipPreflightActuallySkipsPreflight(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		wantComposed   bool
		wantSkipBanner bool
	}{
		{
			name:           "--skip-preflight on a passthrough bypasses the environment gate",
			args:           []string{"--skip-preflight", "--json"},
			wantComposed:   false,
			wantSkipBanner: true,
		},
		{
			name:           "positive control — without it the gate still runs",
			args:           []string{"--json"},
			wantComposed:   true,
			wantSkipBanner: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runRootHook(t, findCommand(t, "repo-version"), tt.args)

			if got.composedRan != tt.wantComposed {
				t.Errorf("composed environment check ran = %v, want %v — "+
					"stripping the flag before forwarding is not the same as honouring it",
					got.composedRan, tt.wantComposed)
			}
			if has := strings.Contains(got.stderr, "preflight DISABLED"); has != tt.wantSkipBanner {
				t.Errorf("skip banner present = %v, want %v; stderr = %q", has, tt.wantSkipBanner, got.stderr)
			}
		})
	}
}

// TestPassthrough_OrdinaryCommandsAreUnaffected bounds the blast radius. The
// binding runs from the root hook for EVERY command, so it must be inert for
// the commands cobra already parses — which is nearly the whole CLI.
func TestPassthrough_OrdinaryCommandsAreUnaffected(t *testing.T) {
	ordinary := &cobra.Command{Use: "ordinary"}
	rootCmd.AddCommand(ordinary)
	t.Cleanup(func() { rootCmd.RemoveCommand(ordinary) })

	// These tokens would be claimed if the binding ignored DisableFlagParsing.
	runRootHook(t, ordinary, []string{"--skip-preflight", "--fail-on-drift"})

	if got := globalFlagValue(t, "skip-preflight"); got != "false" {
		t.Errorf("--skip-preflight = %q on an ordinary command, want %q; "+
			"the passthrough binding must not reinterpret args cobra already parses", got, "false")
	}
}

// findCommand locates a command by name in the live tree.
func findCommand(t *testing.T, name string) *cobra.Command {
	t.Helper()
	for _, c := range rootCmd.Commands() {
		if c.Name() == name {
			return c
		}
	}
	t.Fatalf("command %q not found on the root command", name)
	return nil
}

// TestRootPersistentPreRun_BindsBeforePreflight is the structural guard on the
// insertion point.
//
// Cobra hands a DisableFlagParsing command's hook the RAW args (argWoFlags = a),
// and EnableTraverseRunHooks makes the root hook run at all for commands with
// their own. Binding at the top of the root hook is therefore the only position
// from which a preflight-gating flag can still influence the decision. Move the
// binding below runPreflight, or into a leaf hook, and this fails.
func TestRootPersistentPreRun_BindsBeforePreflight(t *testing.T) {
	if !cobra.EnableTraverseRunHooks {
		t.Fatal("EnableTraverseRunHooks is false; the root hook would not run for commands with their own")
	}

	resetGlobalFlags(t)

	seenByPreflight := ""
	swapFunc(t, &preflightRunFn, func(preflight.Options) error {
		seenByPreflight = rootCmd.PersistentFlags().Lookup("fail-on-drift").Value.String()
		return nil
	})
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return t.TempDir(), nil })
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) { return "", nil })

	cmd := findCommand(t, "repo-version")
	_ = captureStderr(t, func() {
		if err := rootCmd.PersistentPreRunE(cmd, []string{"--fail-on-drift", "--json"}); err != nil {
			t.Fatalf("root PersistentPreRunE = %v, want nil", err)
		}
	})

	if seenByPreflight == "" {
		t.Fatal("the composed preflight never ran, so this test proves nothing about ordering")
	}
	if seenByPreflight != "true" {
		t.Errorf("the preflight observed --fail-on-drift = %q, want %q; "+
			"the global flags are bound too late to influence the gate", seenByPreflight, "true")
	}
}
