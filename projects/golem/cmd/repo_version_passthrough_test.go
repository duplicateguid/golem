package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

// forwardCall records one forwarded invocation.
type forwardCall struct {
	args []string
}

// stubPluginStdout returns what the stub plugin should print for the given
// forwarded argument vector.
//
// A forwarded --json puts the command into its validating mode, so the
// stub must emit a payload that satisfies the contract or every case would fail
// on payload shape rather than on the property under test.
func stubPluginStdout(args []string) string {
	if wantsJSONPayload(args) {
		return `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`
	}
	return "plugin-output\n"
}

// runRepoVersion drives repoVersionCmd's RunE directly with the raw args cobra
// would hand it (DisableFlagParsing means args arrive unparsed), returning the
// recorded plugin invocations and the command's combined output.
func runRepoVersion(t *testing.T, args []string, forwardErr error) ([]forwardCall, string, error) {
	t.Helper()

	var calls []forwardCall
	var out bytes.Buffer
	swapFunc(t, &repoVersionForwardFn, func(a []string, s semverplugin.Streams) (int, error) {
		calls = append(calls, forwardCall{args: append([]string(nil), a...)})
		if forwardErr != nil {
			return 0, forwardErr
		}
		// These cases are about which arguments reach the plugin, not about
		// the payload. But a forwarded --json makes stdout a validated
		// contract, so a placeholder would be rejected before the forwarding
		// assertion is ever reached. Emit something the contract accepts when
		// --json is requested, and the plain placeholder otherwise.
		_, _ = s.Stdout.Write([]byte(stubPluginStdout(a)))
		return 0, nil
	})
	swapFunc(t, &repoVersionExitFn, func(int) {})

	repoVersionCmd.SetOut(&out)
	repoVersionCmd.SetErr(&out)
	t.Cleanup(func() {
		repoVersionCmd.SetOut(nil)
		repoVersionCmd.SetErr(nil)
	})

	err := repoVersionCmd.RunE(repoVersionCmd, args)
	return calls, out.String(), err
}

// TestRepoVersion_GlobalFlagsAreNotForwarded checks global-flag handling on the repo-version
// path — the command CI invokes first, and the one where --skip-preflight is
// the documented recovery hatch for a broken toolchain.
func TestRepoVersion_GlobalFlagsAreNotForwarded(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "the plugin's own flags pass through untouched",
			args: []string{"--json"},
			want: []string{"--json"},
		},
		{
			name: "skip-preflight is claimed by golem",
			args: []string{"--skip-preflight", "--json"},
			want: []string{"--json"},
		},
		{
			name: "skip-preflight after the plugin's flags",
			args: []string{"--json", "--skip-preflight"},
			want: []string{"--json"},
		},
		{
			name: "the verbose shorthand is claimed by golem",
			args: []string{"-v", "--json"},
			want: []string{"--json"},
		},
		{
			name: "fail-on-drift is claimed by golem",
			args: []string{"--fail-on-drift", "--json"},
			want: []string{"--json"},
		},
		{
			name: "no-sudo does not swallow the following plugin flag",
			args: []string{"--no-sudo", "--json"},
			want: []string{"--json"},
		},
		{
			// --prerelease-name is documented in this command's own Long as one
			// of the plugin's flags, and the plugin is its only consumer here.
			// Golem deliberately does NOT claim it: doing so would silently
			// compute a version without the prerelease identifier.
			name: "prerelease-name is shared with the plugin and reaches it",
			args: []string{"--prerelease-name", "pr42", "--json"},
			want: []string{"--prerelease-name", "pr42", "--json"},
		},
		{
			name: "golem flags are stripped around a shared one",
			args: []string{"--skip-preflight", "--prerelease-name", "pr42", "--json"},
			want: []string{"--prerelease-name", "pr42", "--json"},
		},
		{
			name: "a double dash hands an ambiguous flag to the plugin",
			args: []string{"--", "--verbose"},
			want: []string{"--verbose"},
		},
		{
			name: "no args at all",
			args: nil,
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGlobalFlags(t)

			calls, _, err := runRepoVersion(t, tt.args, nil)
			if err != nil {
				t.Fatalf("RunE(%q) = %v, want nil", tt.args, err)
			}
			if len(calls) != 1 {
				t.Fatalf("plugin invoked %d times, want exactly 1", len(calls))
			}
			if !equalStrings(calls[0].args, tt.want) {
				t.Errorf("forwarded to the plugin = %v, want %v", calls[0].args, tt.want)
			}
		})
	}
}

// TestRepoVersion_HelpShowsGolemHelpFirst is the help requirement: the
// USAGE line must name the command the user typed, and the golem Long — which
// was unreachable by ANY invocation — must be shown.
func TestRepoVersion_HelpShowsGolemHelpFirst(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "long form", args: []string{"--help"}},
		{name: "short form", args: []string{"-h"}},
		{name: "help alongside another flag", args: []string{"--json", "--help"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGlobalFlags(t)

			calls, out, err := runRepoVersion(t, tt.args, nil)
			if err != nil {
				t.Fatalf("RunE(%q) = %v, want nil", tt.args, err)
			}

			if !strings.Contains(out, "Golem does not compute versions in-core") {
				t.Errorf("gol's own Long description is missing from --help:\n%s", out)
			}
			if !strings.Contains(out, "8-character commit hash") {
				t.Errorf("--help does not document the platform SHA convention:\n%s", out)
			}
			if !strings.Contains(out, "does not\nguarantee") {
				t.Errorf("--help must disclose the plugin's width limitation:\n%s", out)
			}
			if !strings.Contains(out, "Flags of the wrapped golem-semver repo-version binary") {
				t.Errorf("the plugin's flags are not labelled as the wrapped tool's:\n%s", out)
			}
			if len(calls) != 1 || !equalStrings(calls[0].args, []string{"--help"}) {
				t.Errorf("plugin help invocation = %v, want exactly one [--help]", calls)
			}
		})
	}
}

// TestRepoVersion_HelpSurvivesAMissingPlugin keeps the help path usable in the
// recovery scenario it exists for: the plugin not installed.
func TestRepoVersion_HelpSurvivesAMissingPlugin(t *testing.T) {
	resetGlobalFlags(t)

	_, out, err := runRepoVersion(t, []string{"--help"}, errors.New("the semver plugin is not installed"))
	if err != nil {
		t.Fatalf("`repo-version --help` = %v, want nil — help must not require the plugin", err)
	}
	if !strings.Contains(out, "Golem does not compute versions in-core") {
		t.Errorf("gol's own help is missing when the plugin is absent:\n%s", out)
	}
	if !strings.Contains(out, "is unavailable") {
		t.Errorf("the missing wrapped binary was not reported:\n%s", out)
	}
}
