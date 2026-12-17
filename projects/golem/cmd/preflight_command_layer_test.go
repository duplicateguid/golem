package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/spf13/cobra"
)

// preflight_command_layer_test.go pins the preflight's command-layer wiring
// against the REAL command tree and the REAL success cache: the skip-list keys,
// the `preflight` flag dispatch (--list-mandatory, --json and --check), the
// bypass, and the tolerated outcomes of every composed check. Tests elsewhere cover the same code against a synthetic tree
// (cmdAtPath) or a stubbed cache, which cannot notice a renamed command or a
// stamp written where none should be.

// realCommand resolves path against the real root command, including cobra's
// lazily added help command, and fails unless it names exactly that command.
func realCommand(t *testing.T, path string) *cobra.Command {
	t.Helper()
	// Execute adds `help` on first use; a unit test that never executes the
	// root must add it itself or it resolves to nothing. Idempotent.
	rootCmd.InitDefaultHelpCmd()

	found, rest, err := rootCmd.Find(strings.Fields(path))
	if err != nil {
		t.Fatalf("%q does not resolve in the real command tree: %v", path, err)
	}
	if len(rest) != 0 || found == rootCmd {
		t.Fatalf("%q does not name a real command: resolved %q with %q left over", path, found.CommandPath(), rest)
	}
	if got := commandPath(found); got != path {
		t.Fatalf("%q resolved to %q, whose preflight key is %q", path, found.CommandPath(), got)
	}
	return found
}

// TestSkipPreflightKeysResolveToRealCommands fails when a skip-list key stops
// naming a real command. The lists are keyed by command path, so renaming or
// re-parenting `update`, `ci detect` or `preflight` would otherwise drop its
// exemption without any test noticing: `update` would then run under the
// legacy aqua PATH and its gh proxy, and `ci detect` would need a
// toolchain before CI has one.
func TestSkipPreflightKeysResolveToRealCommands(t *testing.T) {
	for name, keys := range map[string]map[string]bool{
		"skipPreflightCommands":      skipPreflightCommands,
		"skipPreflightExactCommands": skipPreflightExactCommands,
	} {
		for key := range keys {
			t.Run(name+"/"+key, func(t *testing.T) {
				if !skipsPreflight(realCommand(t, key)) {
					t.Errorf("the real %q command is listed in %s but does not skip the preflight", key, name)
				}
			})
		}
	}
}

// TestSkipPreflightExactCommands_ExactSet pins the exact-match list, the
// counterpart of TestSkipPreflightCommands_ExactSet: an entry added here drops
// a command out of the gate, so it must be a deliberate, reviewed change.
func TestSkipPreflightExactCommands_ExactSet(t *testing.T) {
	want := map[string]bool{"update": true}
	if len(skipPreflightExactCommands) != len(want) {
		t.Fatalf("skipPreflightExactCommands = %v, want exactly %v", skipPreflightExactCommands, want)
	}
	for key := range want {
		if !skipPreflightExactCommands[key] {
			t.Errorf("expected %q in skipPreflightExactCommands", key)
		}
	}
}

// TestSkipsPreflight_RealCommandTree resolves the skip decision on real
// commands, so the subtree and exact-match rules are checked against the tree
// the binary ships rather than against one the test built.
func TestSkipsPreflight_RealCommandTree(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "update", want: true},
		{path: "update workspace", want: false},
		{path: "ci detect", want: true},
		{path: "completion", want: true},
		{path: "help", want: true},
		{path: "preflight", want: true},
		{path: "version", want: true},
		{path: "build charts", want: false},
		{path: "plugin list", want: false},
		{path: "repo-version", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := skipsPreflight(realCommand(t, tt.path)); got != tt.want {
				t.Errorf("skipsPreflight(real %q) = %t, want %t", tt.path, got, tt.want)
			}
		})
	}
}

// resetPreflightReportFlags restores the `preflight` command's own flags after
// a test that parsed them, so no value or "changed" mark (which the
// mutual-exclusion check reads) leaks into the next test. Setting a flag back
// to its default also resets the package global it is bound to
// (preflightListMandatory, preflightCheckOnly, preflightJSON).
func resetPreflightReportFlags(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		for _, name := range []string{flagListMandatory, flagPreflightCheck, flagPreflightJSON} {
			flag := preflightReportCmd.Flags().Lookup(name)
			if flag == nil {
				t.Errorf("preflight flag --%s is not registered", name)
				continue
			}
			_ = flag.Value.Set(flag.DefValue)
			flag.Changed = false
		}
	})
}

// preflightCmdRun records what one `gol preflight` invocation did.
type preflightCmdRun struct {
	listed   bool
	reported bool
	stdout   string
	// output is everything the command wrote to stdout and stderr. cobra
	// prints a flag's deprecation notice to its "out or stderr" stream, so
	// tests about it read this.
	output string
	err    error
}

// rangeCmdListingText is the exact --list-mandatory output for the controlled
// requirement list executePreflight installs (see rangeCmdListing).
const rangeCmdListingText = "task\t>=3.40.0\tpublic\ngrype\t>=0.115.0\tpublic\n"

// rangeCmdListing resolves the two real requirements the listing is built from.
func rangeCmdListing(t *testing.T) []toolreq.Requirement {
	t.Helper()
	out := make([]toolreq.Requirement, 0, 2)
	for _, bin := range []string{"task", "grype"} {
		req, ok := toolreq.Lookup(bin)
		if !ok {
			t.Fatalf("toolreq has no %q requirement", bin)
		}
		out = append(out, req)
	}
	return out
}

// executePreflight runs `gol <args>` through the real root command with
// every outbound seam stubbed, so the flag parsing, the mutual-exclusion groups
// and the RunE dispatch are the production ones. report is what the report
// builder returns.
func executePreflight(t *testing.T, args []string, report preflight.Report) preflightCmdRun {
	t.Helper()
	stubPreflightReportSeams(t)
	resetGlobalFlags(t)
	resetPreflightReportFlags(t)
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) { return "", nil })
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return t.TempDir(), nil })

	var run preflightCmdRun
	listing := rangeCmdListing(t)
	swapFunc(t, &requirementsListFn, func() []toolreq.Requirement {
		run.listed = true
		return listing
	})
	swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
		run.reported = true
		return report
	})

	// The real process streams, not cobra's SetOut/SetErr: with SetOut, cobra
	// would also route its "out or stderr" text (usage, deprecation notices)
	// to stdout, which production never does and --json must not see. The
	// writers are cleared first because a test elsewhere may have pinned them
	// to the os.Stdout of its own time, which these pipes would not see.
	rangeCmdUseProcessStreams(t, rootCmd, preflightReportCmd)
	rootCmd.SetArgs(args)
	t.Cleanup(func() { rootCmd.SetArgs(nil) })

	stderr := captureStderr(t, func() {
		run.stdout = captureStdout(t, func() { run.err = rootCmd.Execute() })
	})
	run.output = run.stdout + stderr
	return run
}

// rangeCmdUseProcessStreams makes cmds write to the process's current
// os.Stdout/os.Stderr (cobra's default, the production state) for the test,
// and leaves them in that default afterwards.
func rangeCmdUseProcessStreams(t *testing.T, cmds ...*cobra.Command) {
	t.Helper()
	reset := func() {
		for _, c := range cmds {
			c.SetOut(nil)
			c.SetErr(nil)
		}
	}
	reset()
	t.Cleanup(reset)
}

// TestPreflightCommand_ListMandatoryDispatch drives `gol preflight
// --list-mandatory` through the real command: the flag must reach the listing
// and nothing else, and it must refuse to combine with the flags that ask for a
// check or a JSON report. The runner image's smoke test is otherwise the only
// thing that would notice the flag being dropped or the branch inverted.
func TestPreflightCommand_ListMandatoryDispatch(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantErr      string
		wantListed   bool
		wantReported bool
		wantStdout   string
	}{
		{name: "--list-mandatory lists and checks nothing", args: []string{"preflight", "--list-mandatory"},
			wantListed: true, wantStdout: rangeCmdListingText},
		{name: "without the flag the report runs", args: []string{"preflight"}, wantReported: true},
		{name: "--list-mandatory refuses --check", args: []string{"preflight", "--list-mandatory", "--check"},
			wantErr: "none of the others can be"},
		{name: "--list-mandatory refuses --json", args: []string{"preflight", "--list-mandatory", "--json"},
			wantErr: "none of the others can be"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := executePreflight(t, tc.args, preflight.Report{})

			assertErrContains(t, run.err, tc.wantErr)
			if run.listed != tc.wantListed {
				t.Errorf("required tools listed = %t, want %t", run.listed, tc.wantListed)
			}
			if run.reported != tc.wantReported {
				t.Errorf("report built = %t, want %t", run.reported, tc.wantReported)
			}
			if tc.wantStdout != "" && run.stdout != tc.wantStdout {
				t.Errorf("stdout = %q, want exactly %q", run.stdout, tc.wantStdout)
			}
		})
	}
}

// assertErrContains fails unless err is nil when want is empty, or contains
// want otherwise.
func assertErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

// TestRunPreflight_BypassAndSkipListWriteNoStamp runs every way the gate can
// be skipped through the REAL preflight.Run and the real cache, and checks no
// stamp results. A stamp written by a skipped run would let the next ordinary
// command take a cache hit that no check ever earned.
func TestRunPreflight_BypassAndSkipListWriteNoStamp(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		setup func(t *testing.T)
	}{
		{name: preflight.SkipEnvVar + "=1", path: "build charts",
			setup: func(t *testing.T) { t.Setenv(preflight.SkipEnvVar, "1") }},
		{name: "--skip-preflight", path: "build charts", setup: setSkipPreflightFlag},
		{name: "skip-list command", path: "version"},
		{name: "exact skip-list command", path: "update"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateGateEnv(t)
			resetGlobalFlags(t)
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t)
			}

			var skipped gateObservation
			_ = captureStderr(t, func() { skipped = runGate(t, dir, gateRun{path: tc.path}) })
			if skipped.err != nil || skipped.checkRan {
				t.Fatalf("skipped run: err = %v, check ran = %t; want nil and false", skipped.err, skipped.checkRan)
			}
			if _, err := os.Stat(preflight.StampPath(dir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("stat stamp = %v, want not-exist: a skipped run wrote a stamp", err)
			}
		})
	}
}

// setSkipPreflightFlag sets the real --skip-preflight persistent flag. The
// caller restores it with resetGlobalFlags.
func setSkipPreflightFlag(t *testing.T) {
	t.Helper()
	if err := rootCmd.PersistentFlags().Set("skip-preflight", "true"); err != nil {
		t.Fatalf("set --skip-preflight: %v", err)
	}
}

// TestRunPreflight_ToleratedCheckOutcomesAreNotStamped extends the
// no-stamp-on-warning rule to every composed check, not only the tool check: a
// tolerated semver or plugin outcome must let the later checks run and the
// command continue, and must leave no stamp, so the next run checks and
// warns again. A hard failure must still stop the sequence.
func TestRunPreflight_ToleratedCheckOutcomesAreNotStamped(t *testing.T) {
	tolerated := fmt.Errorf("%w: finding", preflight.ErrTolerated)
	hard := errors.New("semver skew")
	tests := []struct {
		name       string
		run        gateRun
		wantErr    error
		wantPlugin bool
		wantStamp  bool
	}{
		{name: "all verified stamps", run: gateRun{path: "build charts"},
			wantPlugin: true, wantStamp: true},
		{name: "tolerated semver skew", run: gateRun{path: "build charts", semverErr: tolerated},
			wantPlugin: true},
		{name: "tolerated plugin finding", run: gateRun{path: "build charts", pluginErr: tolerated},
			wantPlugin: true},
		{name: "hard semver failure stops before plugins", run: gateRun{path: "build charts", ci: true, semverErr: hard},
			wantErr: hard},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateGateEnv(t)
			dir := t.TempDir()

			obs := runGate(t, dir, tc.run)

			if !errors.Is(obs.err, tc.wantErr) || (tc.wantErr == nil && obs.err != nil) {
				t.Fatalf("runPreflight = %v, want %v", obs.err, tc.wantErr)
			}
			if !obs.semverRan || obs.pluginRan != tc.wantPlugin {
				t.Errorf("ran semver=%t plugin=%t, want true/%t", obs.semverRan, obs.pluginRan, tc.wantPlugin)
			}
			assertStampedThenHit(t, dir, tc.run, tc.wantStamp)
		})
	}
}

// assertStampedThenHit checks whether the run just made left a stamp, and that
// the next identical, clean run takes the cache hit exactly when it did.
func assertStampedThenHit(t *testing.T, dir string, run gateRun, wantStamp bool) {
	t.Helper()
	_, statErr := os.Stat(preflight.StampPath(dir))
	if gotStamp := statErr == nil; gotStamp != wantStamp {
		t.Errorf("stamp written = %t, want %t", gotStamp, wantStamp)
	}
	again := runGate(t, dir, gateRun{path: run.path, ci: run.ci})
	if again.checkRan == wantStamp {
		t.Errorf("next run re-checked = %t, want %t", again.checkRan, !wantStamp)
	}
}

// TestPreflightCommand_JSONDispatch drives --json through the real command:
// stdout is the JSON document alone, and --json keeps the exit status of the
// mode it is combined with.
func TestPreflightCommand_JSONDispatch(t *testing.T) {
	missing := preflight.Report{Tools: []preflight.ToolStatus{rangeCmdTool(t, "grype", "", preflight.VerdictMissing)}}
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "--json reports and exits 0 locally", args: []string{"preflight", "--json"}},
		{name: "--json --check gates", args: []string{"preflight", "--json", "--check"}, wantErr: "grype"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := executePreflight(t, tc.args, missing)
			assertErrContains(t, run.err, tc.wantErr)
			doc := rangeCmdDecodeJSONReport(t, run.stdout)
			if len(doc.Tools) != 1 || doc.Tools[0].Binary != "grype" || doc.Tools[0].Verdict != "missing" {
				t.Errorf("tools = %+v, want the one missing grype", doc.Tools)
			}
		})
	}
}

// TestRunPreflightReport_LeavesTheImplicitGateAlone pins that `golem
// preflight` never installs and never changes what the implicit gate will do
// next, in any mode: it runs none of the implicit gate's checks (the tool
// check is where installing used to happen) and writes nothing into the config
// dir — no success stamp and no back-off record — so a `--check` loop cannot
// make the next command skip its gate.
func TestRunPreflightReport_LeavesTheImplicitGateAlone(t *testing.T) {
	report := preflight.Report{Tools: []preflight.ToolStatus{
		rangeCmdTool(t, "grype", "", preflight.VerdictMissing),
		rangeCmdTool(t, "task", "3.40.0", preflight.VerdictInRange),
	}}
	for _, mode := range gateModes() {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%t", mode.name, asJSON), func(t *testing.T) {
				stubPreflightReportSeams(t)
				dir := t.TempDir()
				swapFunc(t, &configDirFn, func() string { return dir })
				swapFunc(t, &isCIFn, func() bool { return mode.ci })
				swapFunc(t, &preflightJSON, asJSON)
				swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report { return report })
				var ran []string
				swapFunc(t, &toolCheckFn, func(bool, []toolreq.Operation, io.Writer) error {
					ran = append(ran, "tool")
					return nil
				})
				swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { ran = append(ran, "semver"); return nil })

				cmd, _, _ := newPreflightTestCmd()
				_ = runPreflightReport(cmd, mode.checkOnly)

				if len(ran) != 0 {
					t.Errorf("gol preflight ran the implicit gate's %v", ran)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatalf("read config dir: %v", err)
				}
				if len(entries) != 0 {
					t.Errorf("gol preflight wrote %d entries into the config dir, want none", len(entries))
				}
			})
		}
	}
}
