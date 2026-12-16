package plugin

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// This file covers the plugin dispatch contract: what `gol <plugin> ...`
// does with the arguments it is given, and whether --help documents or
// executes. It is the regression surface for stray arguments and for the help half of
// flag delegation.

// testEnvFn is the ExecutionEnv supplier used throughout this file.
func testEnvFn() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

// dispatchProbe is the observation point for these tests. Rather than assert
// "an error occurred", every case below asserts *which* of the three possible
// outcomes happened — executed (and with exactly which argv), documented, or
// rejected. An `err != nil` assertion would pass for any unrelated reason the
// code can break, which is precisely what must not be allowed here: the bug
// being fixed is one action silently substituting for another.
type dispatchProbe struct {
	executed     bool
	capturedArgs []string
	helpOutput   string
	err          error
}

// runDispatch registers a plugin with the given subcommands, invokes the named
// command path with args, and reports what happened.
func runDispatch(t *testing.T, subs []Subcommand, path []string, args []string) dispatchProbe {
	t.Helper()

	dir := t.TempDir()
	createTestPluginWithSubs(t, dir, "sideeffect", "bin-sideeffect", subs)

	plugins, err := Discover(dir)
	if err != nil {
		t.Fatalf("discover failed: %v", err)
	}

	root := &cobra.Command{Use: "gol"}
	Register(root, plugins, testEnvFn)

	var probe dispatchProbe
	stubExecCommand(t, func(_ string, execArgs, _ []string) error {
		probe.executed = true
		probe.capturedArgs = execArgs
		return nil
	})

	cmd, _, findErr := root.Find(path)
	if findErr != nil {
		t.Fatalf("Find(%v) failed: %v", path, findErr)
	}

	var help bytes.Buffer
	cmd.SetOut(&help)
	cmd.SetErr(&help)

	probe.err = cmd.RunE(cmd, args)
	probe.helpOutput = help.String()
	return probe
}

// defaultSubs is the manifest shape: a mutating default and a
// read-only alternative, which is what makes a silent substitution consequential.
func defaultSubs() []Subcommand {
	return []Subcommand{
		{Name: "apply", Description: "Mutate production (default)", Default: true},
		{Name: "status", Description: "Read-only status"},
	}
}

// TestDefaultSubcommandDispatch is the neighbourhood table for a plugin that
// declares a default subcommand.
func TestDefaultSubcommandDispatch(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// exactly one of these three is expected
		wantExecArgs   []string // executed, with this argv
		wantHelp       bool     // documented, executed nothing
		wantRejectName string   // rejected, naming this argument
	}{
		{
			// The positive control. A plugin that legitimately has a default
			// subcommand must still fall through to it, or the fix has broken
			// the feature it was meant to leave alone.
			name:         "no args runs the default subcommand",
			args:         nil,
			wantExecArgs: []string{"apply"},
		},
		{
			name:           "misspelled subcommand is rejected, not silently defaulted",
			args:           []string{"staus"},
			wantRejectName: "staus",
		},
		{
			// Differing only in case. Cobra matches child names exactly, so
			// this reaches the parent the same way a typo does and must be
			// rejected rather than run the mutating default.
			name:           "subcommand differing only in case is rejected",
			args:           []string{"STATUS"},
			wantRejectName: "STATUS",
		},
		{
			name:     "--help on the plugin root documents and executes nothing",
			args:     []string{"--help"},
			wantHelp: true,
		},
		{
			name:     "-h on the plugin root documents and executes nothing",
			args:     []string{"-h"},
			wantHelp: true,
		},
		{
			name:     "--help after another flag still documents",
			args:     []string{"--verbose", "--help"},
			wantHelp: true,
		},
		{
			// Flag passthrough to the default subcommand is what `default:
			// true` promises. Withdrawing it to fix the dispatch bug would
			// trade a wrong action for a broken invocation, so it is pinned.
			name:         "an unknown flag still passes through to the default subcommand",
			args:         []string{"--definitely-not-a-real-flag"},
			wantExecArgs: []string{"apply", "--definitely-not-a-real-flag"},
		},
		{
			name:         "a flag with a value passes through to the default subcommand",
			args:         []string{"--format", "json"},
			wantExecArgs: []string{"apply", "--format", "json"},
		},
		{
			// After `--`, --help is a literal argument for the plugin, not a
			// request for documentation from golem.
			name:         "--help after -- is passed through as a literal argument",
			args:         []string{"--", "--help"},
			wantExecArgs: []string{"apply", "--", "--help"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			probe := runDispatch(t, defaultSubs(), []string{"sideeffect"}, tc.args)
			assertDispatch(t, probe, tc.wantExecArgs, tc.wantHelp, tc.wantRejectName)
		})
	}
}

// TestCorrectlySpelledSubcommandRoutesToItsOwnChild is the routing control:
// naming a subcommand correctly must reach *that* subcommand, never the
// default. Without it, "rejects the typo" could be satisfied by a fix that
// broke routing altogether.
func TestCorrectlySpelledSubcommandRoutesToItsOwnChild(t *testing.T) {
	probe := runDispatch(t, defaultSubs(), []string{"sideeffect", "status"}, nil)

	if !probe.executed {
		t.Fatalf("correctly spelled subcommand did not execute (err=%v)", probe.err)
	}
	if got := strings.Join(probe.capturedArgs, " "); got != "status" {
		t.Errorf("argv = %q, want %q — the default subcommand must not be substituted", got, "status")
	}
}

// TestSubcommandHelpDocumentsRatherThanExecutes covers the leaf path. The original report
// demonstrates --help executing at plugin roots; leaves reach the plugin
// through a different closure and had the same defect.
func TestSubcommandHelpDocumentsRatherThanExecutes(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantHelp     bool
		wantExecArgs []string
	}{
		{name: "--help on a plugin subcommand", args: []string{"--help"}, wantHelp: true},
		{name: "-h on a plugin subcommand", args: []string{"-h"}, wantHelp: true},
		{
			name:         "an ordinary argument still reaches the plugin",
			args:         []string{"--format", "json"},
			wantExecArgs: []string{"status", "--format", "json"},
		},
		{
			name:         "--help after -- reaches the plugin as a literal",
			args:         []string{"--", "--help"},
			wantExecArgs: []string{"status", "--", "--help"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			probe := runDispatch(t, defaultSubs(), []string{"sideeffect", "status"}, tc.args)
			assertDispatch(t, probe, tc.wantExecArgs, tc.wantHelp, "")
		})
	}
}

// TestPluginWithoutDefaultSubcommandDispatch runs real Cobra dispatch for a
// plugin that declares subcommands but no default. Cobra treats a parent with
// no RunE as not runnable and answers a mistyped subcommand with help and exit
// 0, so the host has to reject it.
func TestPluginWithoutDefaultSubcommandDispatch(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		wantExecArgs   []string
		wantHelp       bool
		wantRejectName string
	}{
		{name: "bare invocation documents", args: []string{"sideeffect"}, wantHelp: true},
		{name: "--help documents", args: []string{"sideeffect", "--help"}, wantHelp: true},
		{name: "misspelled subcommand is rejected", args: []string{"sideeffect", "staus"}, wantRejectName: "staus"},
		{
			name:           "misspelled subcommand with an argument is rejected",
			args:           []string{"sideeffect", "staus", "prod"},
			wantRejectName: "staus",
		},
		{
			name:         "declared subcommand runs",
			args:         []string{"sideeffect", "status", "prod"},
			wantExecArgs: []string{"status", "prod"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probe := executeDispatch(t, []Subcommand{{Name: "status", Description: "Read-only status"}}, tt.args)

			assertDispatch(t, probe, tt.wantExecArgs, tt.wantHelp, tt.wantRejectName)
		})
	}
}

// executeDispatch is runDispatch through Cobra's own Execute, for plugins whose
// outcome depends on how Cobra treats the parent command.
func executeDispatch(t *testing.T, subs []Subcommand, args []string) dispatchProbe {
	t.Helper()

	dir := t.TempDir()
	createTestPluginWithSubs(t, dir, "sideeffect", "bin-sideeffect", subs)

	plugins, err := Discover(dir)
	if err != nil {
		t.Fatalf("discover failed: %v", err)
	}

	root := &cobra.Command{Use: "gol", SilenceErrors: true, SilenceUsage: true}
	Register(root, plugins, testEnvFn)

	var probe dispatchProbe
	stubExecCommand(t, func(_ string, execArgs, _ []string) error {
		probe.executed = true
		probe.capturedArgs = execArgs
		return nil
	})

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)

	probe.err = root.Execute()
	probe.helpOutput = out.String()
	return probe
}

// assertDispatch checks that exactly the intended one of the three outcomes
// occurred, and that the other two did not.
func assertDispatch(t *testing.T, probe dispatchProbe, wantExecArgs []string, wantHelp bool, wantRejectName string) {
	t.Helper()

	switch {
	case wantHelp:
		assertDocumented(t, probe)
	case wantRejectName != "":
		assertRejected(t, probe, wantRejectName)
	default:
		assertExecuted(t, probe, wantExecArgs)
	}
}

// assertDocumented requires that help was rendered and the plugin never ran.
func assertDocumented(t *testing.T, probe dispatchProbe) {
	t.Helper()

	if probe.executed {
		t.Errorf("--help executed the plugin with argv %v; help must be side-effect-free", probe.capturedArgs)
	}
	if probe.err != nil {
		t.Errorf("help returned an error: %v", probe.err)
	}
	if !strings.Contains(probe.helpOutput, "Usage:") {
		t.Errorf("help output does not look like help:\n%s", probe.helpOutput)
	}
}

// assertRejected requires the specific unknown-subcommand diagnostic, naming
// the offending argument. Asserting merely that an error occurred would pass
// for any unrelated failure.
func assertRejected(t *testing.T, probe dispatchProbe, name string) {
	t.Helper()

	if probe.executed {
		t.Fatalf("unknown subcommand %q executed the plugin with argv %v, instead of being rejected",
			name, probe.capturedArgs)
	}
	if probe.err == nil {
		t.Fatalf("unknown subcommand %q was accepted with no error", name)
	}

	msg := probe.err.Error()
	if !strings.Contains(msg, "unknown command") {
		t.Errorf("error %q does not report an unknown command", msg)
	}
	if !strings.Contains(msg, name) {
		t.Errorf("error %q does not name the offending argument %q", msg, name)
	}
}

// assertExecuted requires the plugin to have run with exactly wantArgs.
func assertExecuted(t *testing.T, probe dispatchProbe, wantArgs []string) {
	t.Helper()

	if !probe.executed {
		t.Fatalf("plugin did not execute (err=%v, help=%q)", probe.err, probe.helpOutput)
	}
	if probe.err != nil {
		t.Errorf("execution returned an error: %v", probe.err)
	}
	got := strings.Join(probe.capturedArgs, " ")
	want := strings.Join(wantArgs, " ")
	if got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
}

// TestUnknownSubcommandErrorSuggestsTheIntendedName checks that a plugin's
// dispatch failure carries the same "Did you mean this?" affordance every core
// command gives, rather than merely failing.
func TestUnknownSubcommandErrorSuggestsTheIntendedName(t *testing.T) {
	probe := runDispatch(t, defaultSubs(), []string{"sideeffect"}, []string{"staus"})

	if probe.err == nil {
		t.Fatal("expected an unknown-subcommand error")
	}
	msg := probe.err.Error()
	if !strings.Contains(msg, "Did you mean this?") {
		t.Errorf("error does not offer a suggestion:\n%s", msg)
	}
	if !strings.Contains(msg, "status") {
		t.Errorf("error does not suggest the intended subcommand %q:\n%s", "status", msg)
	}
}

// TestHasHelpFlag covers the scanner directly, including the boundary that
// keeps `--` passthrough intact.
func TestHasHelpFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "no args", args: nil, want: false},
		{name: "long form", args: []string{"--help"}, want: true},
		{name: "short form", args: []string{"-h"}, want: true},
		{name: "after another flag", args: []string{"--verbose", "--help"}, want: true},
		{name: "after a positional", args: []string{"apply", "-h"}, want: true},
		{name: "after a terminator is a literal", args: []string{"--", "--help"}, want: false},
		{name: "terminator later still stops the scan", args: []string{"-v", "--", "-h"}, want: false},
		{name: "unrelated flag", args: []string{"--helpful"}, want: false},
		{name: "unrelated shorthand", args: []string{"-hx"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasHelpFlag(tc.args); got != tc.want {
				t.Errorf("hasHelpFlag(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

// TestUnknownSubcommandName covers the positional/flag boundary that decides
// whether an argument is a candidate subcommand name at all.
func TestUnknownSubcommandName(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantName string
		wantOK   bool
	}{
		{name: "no args", args: nil, wantOK: false},
		{name: "leading positional", args: []string{"staus"}, wantName: "staus", wantOK: true},
		{name: "leading long flag", args: []string{"--format", "json"}, wantOK: false},
		{name: "leading short flag", args: []string{"-v"}, wantOK: false},
		{name: "leading terminator", args: []string{"--", "x"}, wantOK: false},
		{name: "positional after a flag is not a subcommand", args: []string{"-v", "staus"}, wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotOK := unknownSubcommandName(tc.args)
			if gotOK != tc.wantOK || gotName != tc.wantName {
				t.Errorf("unknownSubcommandName(%v) = (%q, %v), want (%q, %v)",
					tc.args, gotName, gotOK, tc.wantName, tc.wantOK)
			}
		})
	}
}
