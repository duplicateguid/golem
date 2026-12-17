package cmd

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

// `gol repo-version --json` is a machine-read contract. Its stdout is piped
// into jq by CI and by the vendored pr-checks actions, so a contaminated
// payload is indistinguishable from a valid one to any consumer that does not
// hand-roll a check.
//
// This is not hypothetical and the contamination has come from Golem itself:
// a report-only drift check narrated "Task 'build' already exists, skipping"
// onto the stdout of whatever command triggered it, corrupting this payload
// (see internal/generators/render_plan.go). Downstream, a `jq -r` in a command
// substitution prints nothing and cannot fail the step, so a broken payload
// once yielded a version.env of three empty values, and nothing noticed until
// publish_release tried to cut a release with an empty tag.
//
// The producer is the only place a guard fixes every consumer at once —
// including the ones outside this repository, which no amount of in-repo
// grepping can enumerate.

// repoVersionOut runs the command with a stubbed plugin that writes payload to
// stdout and exits with code, returning what reached stdout and stderr.
func repoVersionOut(t *testing.T, args []string, payload string, code int) (stdout, stderr string, err error) {
	t.Helper()

	swapFunc(t, &repoVersionForwardFn, func(_ []string, s semverplugin.Streams) (int, error) {
		if s.Stdout != nil {
			_, _ = s.Stdout.Write([]byte(payload))
		}
		return code, nil
	})
	swapFunc(t, &repoVersionExitFn, func(int) {})

	var outBuf, errBuf bytes.Buffer
	repoVersionCmd.SetOut(&outBuf)
	repoVersionCmd.SetErr(&errBuf)
	t.Cleanup(func() {
		repoVersionCmd.SetOut(nil)
		repoVersionCmd.SetErr(nil)
	})

	err = repoVersionCmd.RunE(repoVersionCmd, args)
	return outBuf.String(), errBuf.String(), err
}

// TestRepoVersionJSONIsValidatedBeforeEmission pins the narrowed contract: with
// --json, a payload Golem would refuse to consume is not handed to anyone else
// either.
//
// The valid case is the control. A guard that rejected everything would satisfy
// every rejection case below while breaking the command entirely, so the good
// payload must still be forwarded byte-for-byte.
func TestRepoVersionJSONIsValidatedBeforeEmission(t *testing.T) {
	const valid = `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`

	tests := []struct {
		name       string
		payload    string
		wantErrSub string
	}{
		{
			name:    "valid payload is forwarded unchanged",
			payload: valid,
		},
		{
			name:    "seven-character plugin prerelease is not rewritten",
			payload: `{"version_tag":"5.0.0-rc1.42.habcdef0","base_version":"5.0.0","is_release":false}`,
		},
		{
			name:    "eight-character plugin prerelease is forwarded unchanged",
			payload: `{"version_tag":"5.0.0-rc1.42.habcdef01","base_version":"5.0.0","is_release":false}`,
		},
		{
			name:    "longer plugin prerelease is not truncated",
			payload: `{"version_tag":"5.0.0-rc1.42.habcdef012345","base_version":"5.0.0","is_release":false}`,
		},
		{
			// The exact shape that cut a release with an empty tag.
			name:       "empty version_tag is rejected",
			payload:    `{"version_tag":"","base_version":"","is_release":false}`,
			wantErrSub: "no version_tag",
		},
		{
			name:       "missing base_version is rejected",
			payload:    `{"version_tag":"1.2.3","is_release":true}`,
			wantErrSub: "no base_version",
		},
		{
			// is_release selects the publish stream, so an absent field must not
			// decode to the same false a genuine prerelease produces.
			name:       "missing is_release is rejected",
			payload:    `{"version_tag":"1.2.3","base_version":"1.2.3"}`,
			wantErrSub: "no is_release",
		},
		{
			name:       "wrong type for is_release is rejected",
			payload:    `{"version_tag":"1.2.3","base_version":"1.2.3","is_release":"yes"}`,
			wantErrSub: "parsing golem-semver repo-version output",
		},
		{
			// The real contamination mode: narration or HTML prepended to stdout.
			name:       "non-JSON stdout is rejected",
			payload:    "Task 'build' already exists, skipping\n" + valid,
			wantErrSub: "parsing golem-semver repo-version output",
		},
		{
			name:       "empty stdout is rejected",
			payload:    "",
			wantErrSub: "parsing golem-semver repo-version output",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, err := repoVersionOut(t, []string{"--json"}, tt.payload, 0)

			if tt.wantErrSub == "" {
				if err != nil {
					t.Fatalf("RunE returned unexpected error: %v", err)
				}
				if stdout != tt.payload {
					t.Errorf("stdout = %q, want the payload forwarded verbatim (%q)", stdout, tt.payload)
				}
				return
			}

			if err == nil {
				t.Fatalf("a payload Golem would refuse to consume was emitted as valid; "+
					"stdout = %q", stdout)
			}
			if !strings.Contains(err.Error(), tt.wantErrSub) {
				t.Errorf("error = %q, want it to name the specific defect %q", err, tt.wantErrSub)
			}
			// The bad payload must not reach a consumer reading stdout, or the
			// guard has changed nothing for the thing it exists to protect.
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing emitted for an invalid payload", stdout)
			}
			// ...but it must still be visible for diagnosis, or the failure is
			// unactionable: the operator cannot see what the plugin actually said.
			if tt.payload != "" && !strings.Contains(stderr, tt.payload) {
				t.Errorf("stderr = %q, want it to carry the raw stdout %q for diagnosis",
					stderr, tt.payload)
			}
		})
	}
}

// TestRepoVersionPassthroughUnaffectedWithoutJSON guards the blast radius. Only
// --json is a machine-read contract; every other invocation stays the
// byte-for-byte transparent delegation the command documents, including output
// that is deliberately not JSON.
//
// `--help` is deliberately absent from this table. It is intercepted
// before any forwarding (showRepoVersionHelp renders Golem's help above
// the plugin's), so it is no longer a passthrough case at all and is covered there.
func TestRepoVersionPassthroughUnaffectedWithoutJSON(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		payload string
	}{
		{name: "plain output", args: nil, payload: "1.2.3\n"},
		{name: "seven-character prerelease", args: nil, payload: "5.0.0-rc1.42.habcdef0\n"},
		{name: "eight-character prerelease", args: nil, payload: "5.0.0-rc1.42.habcdef01\n"},
		{name: "longer prerelease", args: nil, payload: "5.0.0-rc1.42.habcdef012345\n"},
		{name: "tag without json", args: []string{"--tag"}, payload: "created tag v1.2.3\n"},
		{
			// --prerelease-name is shared with the plugin, so it must survive
			// Forward and still not be mistaken for a JSON request.
			name:    "prerelease-name is forwarded and is not json",
			args:    []string{"--prerelease-name", "alpha"},
			payload: "1.2.3-alpha.1\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, err := repoVersionOut(t, tt.args, tt.payload, 0)
			if err != nil {
				t.Fatalf("RunE returned unexpected error: %v", err)
			}
			if stdout != tt.payload {
				t.Errorf("stdout = %q, want %q forwarded verbatim", stdout, tt.payload)
			}
		})
	}
}

// TestRepoVersionJSONFailureIsNotRevalidated covers the case where the plugin
// itself failed. Its exit code and whatever it printed are the answer, and
// re-judging that output as a malformed payload would replace the plugin's own
// diagnosis with a less useful one.
func TestRepoVersionJSONFailureIsNotRevalidated(t *testing.T) {
	const notJSON = "golem-semver: no version.yaml in this directory\n"

	var gotExit int
	swapFunc(t, &repoVersionExitFn, func(code int) { gotExit = code })
	swapFunc(t, &repoVersionForwardFn, func(_ []string, s semverplugin.Streams) (int, error) {
		if s.Stdout != nil {
			_, _ = s.Stdout.Write([]byte(notJSON))
		}
		return 3, nil
	})

	var outBuf, errBuf bytes.Buffer
	repoVersionCmd.SetOut(&outBuf)
	repoVersionCmd.SetErr(&errBuf)
	t.Cleanup(func() {
		repoVersionCmd.SetOut(nil)
		repoVersionCmd.SetErr(nil)
	})

	if err := repoVersionCmd.RunE(repoVersionCmd, []string{"--json"}); err != nil {
		t.Fatalf("RunE returned unexpected error: %v", err)
	}
	if gotExit != 3 {
		t.Errorf("exit code = %d, want the plugin's 3 propagated verbatim", gotExit)
	}
	if outBuf.String() != notJSON {
		t.Errorf("stdout = %q, want the plugin's own output %q", outBuf.String(), notJSON)
	}
}

// TestRepoVersionJSONSurvivesGlobalFlagStripping pins the composition with
// the rule that Golem's own global flags are removed before the plugin is invoked,
// and the --json decision is made on what remains.
//
// Reading --json from the raw args instead would still work here, but would
// diverge the moment the two lists differ. This asserts the vector that decides
// validation is the same one the plugin receives.
func TestRepoVersionJSONSurvivesGlobalFlagStripping(t *testing.T) {
	const bad = `{"version_tag":"","base_version":"","is_release":false}`

	tests := []struct {
		name string
		args []string
	}{
		{name: "verbose before json", args: []string{"--verbose", "--json"}},
		{name: "json before verbose", args: []string{"--json", "--verbose"}},
		{name: "prerelease-name is shared and forwarded", args: []string{"--prerelease-name", "alpha", "--json"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			swapFunc(t, &repoVersionForwardFn, func(args []string, s semverplugin.Streams) (int, error) {
				gotArgs = args
				if s.Stdout != nil {
					_, _ = s.Stdout.Write([]byte(bad))
				}
				return 0, nil
			})
			swapFunc(t, &repoVersionExitFn, func(int) {})

			var outBuf, errBuf bytes.Buffer
			repoVersionCmd.SetOut(&outBuf)
			repoVersionCmd.SetErr(&errBuf)
			t.Cleanup(func() {
				repoVersionCmd.SetOut(nil)
				repoVersionCmd.SetErr(nil)
			})

			err := repoVersionCmd.RunE(repoVersionCmd, tt.args)
			if err == nil {
				t.Fatalf("an empty payload was emitted as valid; stdout = %q", outBuf.String())
			}
			// --json must have reached the plugin, or the guard fired for the
			// wrong reason and the case proves nothing.
			if !slices.Contains(gotArgs, "--json") {
				t.Errorf("forwarded args = %v, want --json among them", gotArgs)
			}
			if slices.Contains(gotArgs, "--verbose") {
				t.Errorf("forwarded args = %v, want Golem's own --verbose stripped", gotArgs)
			}
		})
	}
}

// TestRepoVersionJSONFlagDetection covers how --json is recognised in an
// argument vector that cobra never parses (DisableFlagParsing is on, so the
// command sees raw args).
//
// The negative rows matter as much as the positive ones: treating a
// non---json invocation as JSON would buffer and then reject ordinary output,
// breaking a command that is documented as a transparent passthrough.
func TestRepoVersionJSONFlagDetection(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "bare flag", args: []string{"--json"}, want: true},
		{name: "with other flags", args: []string{"--prerelease-name", "alpha", "--json"}, want: true},
		{name: "explicit true", args: []string{"--json=true"}, want: true},
		{name: "explicit false", args: []string{"--json=false"}, want: false},
		{name: "no args", args: nil, want: false},
		{name: "unrelated flags only", args: []string{"--tag", "--prerelease-name", "rc"}, want: false},
		{
			// A value that merely contains the word must not trigger it.
			name: "json as a flag value",
			args: []string{"--prerelease-name", "json"},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := wantsJSONPayload(tt.args); got != tt.want {
				t.Errorf("wantsJSONPayload(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}
