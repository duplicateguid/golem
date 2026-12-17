package passthrough

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// golemGlobals builds a flag set matching golem's real global (root
// persistent) flags, including the NoOptDefVal that makes --no-sudo valueless.
func golemGlobals() *pflag.FlagSet {
	fs := pflag.NewFlagSet("gol", pflag.ContinueOnError)
	var verbose, noSudo, failOnDrift, skipPreflight bool
	var prerelease string
	fs.BoolVarP(&verbose, "verbose", "v", false, "verbose")
	fs.BoolVar(&failOnDrift, "fail-on-drift", false, "fail on drift")
	fs.BoolVar(&skipPreflight, "skip-preflight", false, "skip preflight")
	fs.Bool("no-sudo", false, "no sudo")
	fs.Lookup("no-sudo").NoOptDefVal = "true"
	fs.StringVar(&prerelease, "prerelease-name", "", "prerelease name")
	_ = noSudo
	return fs
}

func joined(s []string) string { return strings.Join(s, " ") }

// TestSplit covers the boundary between golem's flags and the wrapped tool's.
//
// Both columns are asserted on every case. Asserting only `forward` would let a
// fix pass that stripped a flag without applying it — the half-fix that makes
// --skip-preflight stop breaking the wrapped command while still failing to
// skip the preflight.
func TestSplit(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantOwn     []string
		wantForward []string
	}{
		{
			name:        "no flags at all",
			args:        []string{"list"},
			wantForward: []string{"list"},
		},
		{
			name:        "a golem bool flag is claimed, not forwarded",
			args:        []string{"--skip-preflight"},
			wantOwn:     []string{"--skip-preflight"},
			wantForward: nil,
		},
		{
			name:        "a golem flag before the wrapped tool's own args",
			args:        []string{"--skip-preflight", "list", "--all"},
			wantOwn:     []string{"--skip-preflight"},
			wantForward: []string{"list", "--all"},
		},
		{
			name:        "a golem flag after the wrapped tool's own args",
			args:        []string{"list", "--all", "--skip-preflight"},
			wantOwn:     []string{"--skip-preflight"},
			wantForward: []string{"list", "--all"},
		},
		{
			name:        "an unknown flag is forwarded, never swallowed",
			args:        []string{"--active", "--shared"},
			wantForward: []string{"--active", "--shared"},
		},
		{
			name:        "the shorthand -v is golem's",
			args:        []string{"-v", "list"},
			wantOwn:     []string{"-v"},
			wantForward: []string{"list"},
		},
		{
			name:        "a shorthand cluster is not claimed",
			args:        []string{"-abc"},
			wantForward: []string{"-abc"},
		},
		{
			// --prerelease-name is shared with the semver plugin and documented
			// as one of its flags, so golem must NOT claim it. Claiming it would
			// strip it before the plugin saw it and silently compute a version
			// without the prerelease identifier.
			name:        "a flag shared with the wrapped tool is forwarded, not claimed",
			args:        []string{"--prerelease-name", "alpha", "list"},
			wantForward: []string{"--prerelease-name", "alpha", "list"},
		},
		{
			name:        "a shared flag in equals form is also forwarded",
			args:        []string{"--prerelease-name=alpha", "list"},
			wantForward: []string{"--prerelease-name=alpha", "list"},
		},
		{
			name:        "a valueless flag does NOT consume the following token",
			args:        []string{"--no-sudo", "list"},
			wantOwn:     []string{"--no-sudo"},
			wantForward: []string{"list"},
		},
		{
			name:        "an explicit bool value stays attached",
			args:        []string{"--fail-on-drift=false", "list"},
			wantOwn:     []string{"--fail-on-drift=false"},
			wantForward: []string{"list"},
		},
		{
			name:        "a double dash hands the rest to the wrapped tool verbatim",
			args:        []string{"--verbose", "--", "--verbose", "--skip-preflight"},
			wantOwn:     []string{"--verbose"},
			wantForward: []string{"--verbose", "--skip-preflight"},
		},
		{
			name:        "a bare double dash with nothing after it",
			args:        []string{"--verbose", "--"},
			wantOwn:     []string{"--verbose"},
			wantForward: nil,
		},
		{
			name:        "several golem flags mixed through the line",
			args:        []string{"status", "--verbose", "my-dev", "--skip-preflight", "-o", "yaml"},
			wantOwn:     []string{"--verbose", "--skip-preflight"},
			wantForward: []string{"status", "my-dev", "-o", "yaml"},
		},
		{
			name:        "a lone dash is a positional, not a flag",
			args:        []string{"-"},
			wantForward: []string{"-"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			own, forward := Split(golemGlobals(), tt.args)

			if joined(own) != joined(tt.wantOwn) {
				t.Errorf("own = %q, want %q", own, tt.wantOwn)
			}
			if joined(forward) != joined(tt.wantForward) {
				t.Errorf("forward = %q, want %q", forward, tt.wantForward)
			}
		})
	}
}

// TestSplit_NilFlagSetForwardsEverything guards the degenerate case: with no
// global flag set to consult, nothing may be claimed. Claiming on a nil set
// would silently eat the wrapped tool's flags.
func TestSplit_NilFlagSetForwardsEverything(t *testing.T) {
	own, forward := Split(nil, []string{"--verbose", "list"})
	if len(own) != 0 {
		t.Errorf("own = %q, want none", own)
	}
	if joined(forward) != "--verbose list" {
		t.Errorf("forward = %q, want everything forwarded", forward)
	}
}

// TestApply asserts the claimed tokens actually take effect — the half a
// stripping-only fix would miss.
func TestApply(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
		verify  func(t *testing.T, fs *pflag.FlagSet)
	}{
		{
			name: "skip-preflight is set",
			args: []string{"--skip-preflight"},
			verify: func(t *testing.T, fs *pflag.FlagSet) {
				assertFlagValue(t, fs, "skip-preflight", "true")
			},
		},
		{
			name: "verbose shorthand is set",
			args: []string{"-v"},
			verify: func(t *testing.T, fs *pflag.FlagSet) {
				assertFlagValue(t, fs, "verbose", "true")
			},
		},
		{
			name: "a value flag carries its value",
			args: []string{"--prerelease-name", "pr42"},
			verify: func(t *testing.T, fs *pflag.FlagSet) {
				assertFlagValue(t, fs, "prerelease-name", "pr42")
			},
		},
		{
			name:    "an unparseable value is an error, not a silent default",
			args:    []string{"--fail-on-drift=banana"},
			wantErr: true,
		},
		{
			name:   "an empty claim is a no-op",
			args:   nil,
			verify: func(t *testing.T, fs *pflag.FlagSet) { assertFlagValue(t, fs, "verbose", "false") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := golemGlobals()
			err := Apply(fs, tt.args)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("Apply(%q) = nil, want an error", tt.args)
				}
				return
			}
			if err != nil {
				t.Fatalf("Apply(%q) = %v, want nil", tt.args, err)
			}
			tt.verify(t, fs)
		})
	}
}

func assertFlagValue(t *testing.T, fs *pflag.FlagSet, name, want string) {
	t.Helper()
	flag := fs.Lookup(name)
	if flag == nil {
		t.Fatalf("flag %q is not registered", name)
	}
	if got := flag.Value.String(); got != want {
		t.Errorf("%s = %q, want %q — the flag was claimed but never applied", name, got, want)
	}
}

// TestWantsHelp covers help detection, including the case that must NOT be
// intercepted: help requested for the wrapped tool after an explicit boundary.
func TestWantsHelp(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "no args", args: nil, want: false},
		{name: "long form", args: []string{"--help"}, want: true},
		{name: "short form", args: []string{"-h"}, want: true},
		{name: "help after a verb", args: []string{"obtain", "--help"}, want: true},
		{name: "help after other flags", args: []string{"--class", "aws-tenant", "--help"}, want: true},
		{name: "help after a double dash belongs to the wrapped tool", args: []string{"--", "--help"}, want: false},
		{name: "no help requested", args: []string{"list", "--all"}, want: false},
		{name: "a flag merely containing help is not help", args: []string{"--helpful"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := WantsHelp(tt.args); got != tt.want {
				t.Errorf("WantsHelp(%q) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

// TestBind_OnlyAppliesToPassthroughCommands guards the blast radius. Bind runs
// from the root command's hook for EVERY command, so it must be inert for the
// commands cobra already parses normally.
func TestBind_OnlyAppliesToPassthroughCommands(t *testing.T) {
	tests := []struct {
		name               string
		disableFlagParsing bool
		wantSkipPreflight  string
	}{
		{name: "passthrough command binds the flag", disableFlagParsing: true, wantSkipPreflight: "true"},
		{name: "ordinary command is untouched", disableFlagParsing: false, wantSkipPreflight: "false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := &cobra.Command{Use: "gol"}
			root.PersistentFlags().AddFlagSet(golemGlobals())
			child := &cobra.Command{Use: "child", DisableFlagParsing: tt.disableFlagParsing}
			root.AddCommand(child)

			if err := Bind(child, []string{"--skip-preflight", "list"}); err != nil {
				t.Fatalf("Bind() = %v, want nil", err)
			}
			assertFlagValue(t, root.PersistentFlags(), "skip-preflight", tt.wantSkipPreflight)
		})
	}
}

// TestBind_NilCommand guards the degenerate call.
func TestBind_NilCommand(t *testing.T) {
	if err := Bind(nil, []string{"--verbose"}); err != nil {
		t.Errorf("Bind(nil, ...) = %v, want nil", err)
	}
}

// TestForward strips golem's flags from what reaches the wrapped tool.
func TestForward(t *testing.T) {
	root := &cobra.Command{Use: "gol"}
	root.PersistentFlags().AddFlagSet(golemGlobals())
	child := &cobra.Command{Use: "child", DisableFlagParsing: true}
	root.AddCommand(child)

	got := Forward(child, []string{"list", "--skip-preflight", "--all"})
	if joined(got) != "list --all" {
		t.Errorf("Forward() = %q, want the wrapped tool's own args only", got)
	}
}

// TestShowHelp_RendersGolemHelpBeforeTheWrappedTool asserts the ordering and,
// critically, that a missing wrapped binary does not fail the help path.
func TestShowHelp_RendersGolemHelpBeforeTheWrappedTool(t *testing.T) {
	tests := []struct {
		name        string
		forwardErr  error
		wantInOrder []string
	}{
		{
			name:        "wrapped tool available",
			wantInOrder: []string{"golem-long-description", "Flags of the wrapped", "wrapped-tool-help"},
		},
		{
			name:        "wrapped tool absent is reported inline, not returned",
			forwardErr:  errNotInstalled,
			wantInOrder: []string{"golem-long-description", "Flags of the wrapped", "is unavailable"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			cmd := &cobra.Command{Use: "child", Long: "golem-long-description"}
			cmd.SetOut(&out)
			cmd.SetErr(&out)

			err := ShowHelp(cmd, "faketool", func() error {
				if tt.forwardErr != nil {
					return tt.forwardErr
				}
				_, _ = out.WriteString("wrapped-tool-help\n")
				return nil
			})
			if err != nil {
				t.Fatalf("ShowHelp() = %v, want nil — the help path must survive a missing wrapped binary", err)
			}

			assertOrder(t, out.String(), tt.wantInOrder)
		})
	}
}

// assertOrder checks each want appears in got, in the given order.
func assertOrder(t *testing.T, got string, wants []string) {
	t.Helper()
	at := 0
	for _, want := range wants {
		idx := strings.Index(got[at:], want)
		if idx < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", want, got)
		}
		at += idx + len(want)
	}
}

var errNotInstalled = &notInstalledError{}

type notInstalledError struct{}

func (e *notInstalledError) Error() string { return "faketool not found on PATH" }

// TestSplit_ClaimedValueFlagConsumesItsToken covers the value-consuming path
// with a flag that is claimed.
//
// Golem's only real value-carrying global (--prerelease-name) is deliberately
// shared with the wrapped tool and therefore never claimed, so the harness adds
// a claimed value flag rather than leave this branch untested.
func TestSplit_ClaimedValueFlagConsumesItsToken(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantOwn     []string
		wantForward []string
	}{
		{
			name:        "space-separated value",
			args:        []string{"--golem-only", "value", "list"},
			wantOwn:     []string{"--golem-only", "value"},
			wantForward: []string{"list"},
		},
		{
			name:        "equals-separated value",
			args:        []string{"--golem-only=value", "list"},
			wantOwn:     []string{"--golem-only=value"},
			wantForward: []string{"list"},
		},
		{
			name:        "missing value at end of line is left for Parse to reject",
			args:        []string{"--golem-only"},
			wantOwn:     []string{"--golem-only"},
			wantForward: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := golemGlobals()
			fs.String("golem-only", "", "a claimed value flag")

			own, forward := Split(fs, tt.args)

			if joined(own) != joined(tt.wantOwn) {
				t.Errorf("own = %q, want %q", own, tt.wantOwn)
			}
			if joined(forward) != joined(tt.wantForward) {
				t.Errorf("forward = %q, want %q", forward, tt.wantForward)
			}
		})
	}
}

// TestSplit_SharedFlagsAreNeverClaimed pins the exclusion rule and the reason
// for it.
//
// --prerelease-name is registered on golem's global set AND advertised by
// `gol repo-version --help` as one of the semver plugin's flags. Versions are
// computed by the plugin, not in-core, so on a passthrough command the plugin is
// its only consumer. Claiming it would produce a version silently missing its prerelease
// identifier — the failure mode this whole package is meant to avoid, inverted.
func TestSplit_SharedFlagsAreNeverClaimed(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "space-separated", args: []string{"--prerelease-name", "alpha"}},
		{name: "equals-separated", args: []string{"--prerelease-name=alpha"}},
		{name: "alongside a claimed flag", args: []string{"--skip-preflight", "--prerelease-name", "alpha"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			own, forward := Split(golemGlobals(), tt.args)

			if strings.Contains(joined(own), "prerelease-name") {
				t.Errorf("golem claimed --prerelease-name (own = %q); the plugin would never see it "+
					"and would compute a version without the prerelease identifier", own)
			}
			if !strings.Contains(joined(forward), "prerelease-name") {
				t.Errorf("--prerelease-name did not reach the wrapped tool (forward = %q)", forward)
			}
			if len(tt.args) > 2 && !strings.Contains(joined(own), "skip-preflight") {
				t.Errorf("the exclusion leaked: --skip-preflight should still be claimed, own = %q", own)
			}
		})
	}
}

func TestAttributeFailure(t *testing.T) {
	tests := []struct {
		name string
		tool string
		code int
		want string
	}{
		{
			name: "subcommand names the binary to blame",
			tool: "golem-semver repo-version",
			code: 4,
			want: "gol: golem-semver repo-version exited with status 4. Any error above was reported by golem-semver, not by golem.\n",
		},
		{
			name: "bare binary",
			tool: "helm",
			code: 2,
			want: "gol: helm exited with status 2. Any error above was reported by helm, not by golem.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf strings.Builder
			AttributeFailure(&buf, tt.tool, tt.code)
			if buf.String() != tt.want {
				t.Errorf("got %q, want %q", buf.String(), tt.want)
			}
		})
	}
}
