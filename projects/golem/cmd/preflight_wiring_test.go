package cmd

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// preflight_wiring_test.go covers the composition-root half of the check-only
// preflight: core never configures PATH or exports AQUA_CONFIG, and its
// remediation hints name the tools plugin.

// TestRunPreflight_BypassRunsNoGate covers both spellings of the explicit
// bypass: the environment variable and --skip-preflight.
func TestRunPreflight_BypassRunsNoGate(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{name: preflight.SkipEnvVar, setup: func(t *testing.T) { t.Setenv(preflight.SkipEnvVar, "1") }},
		{name: "--skip-preflight", setup: func(t *testing.T) {
			resetGlobalFlags(t)
			setSkipPreflightFlag(t)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubPreflightSeams(t)
			t.Setenv(preflight.SkipEnvVar, "")
			tc.setup(t)
			ran := false
			swapFunc(t, &preflightRunFn, func(preflight.Options) error {
				ran = true
				return nil
			})

			captureStderr(t, func() {
				if err := runPreflight(cmdAtPath("build go")); err != nil {
					t.Fatalf("runPreflight = %v, want nil", err)
				}
			})
			if ran {
				t.Error("a bypassed run must not run the composed preflight")
			}
		})
	}
}

// TestRunPreflight_LeavesTheEnvironmentAlone pins rule 12: runPreflight changes
// neither PATH nor any aqua variable, so golem checks and runs the tools the
// user's shell resolves. Assertions are on the effective values.
func TestRunPreflight_LeavesTheEnvironmentAlone(t *testing.T) {
	stubPreflightSeams(t)
	const (
		path   = "/usr/local/bin:/usr/bin"
		config = "/ambient/aqua.yaml"
		policy = "/ambient/aqua-policy.yaml"
	)
	t.Setenv("PATH", path)
	t.Setenv("AQUA_CONFIG", config)
	t.Setenv("AQUA_POLICY_CONFIG", policy)
	swapFunc(t, &preflightRunFn, func(preflight.Options) error { return nil })

	if err := runPreflight(cmdAtPath("build go")); err != nil {
		t.Fatalf("runPreflight = %v, want nil", err)
	}
	for key, want := range map[string]string{"PATH": path, "AQUA_CONFIG": config, "AQUA_POLICY_CONFIG": policy} {
		if got := os.Getenv(key); got != want {
			t.Errorf("effective %s = %q, want the ambient %q", key, got, want)
		}
	}
}

// rangeCmdCIModes is the local/CI axis of the remediation hint wiring.
var rangeCmdCIModes = []struct {
	name string
	ci   bool
}{
	{name: "local"},
	{name: "CI", ci: true},
}

// rangeCmdEmptyPath makes every tool missing for the duration of the test.
// Lookups go through the process PATH, so it is set with t.Setenv; no
// subprocess is ever started because nothing resolves.
func rangeCmdEmptyPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	return dir
}

// TestRunPreflight_GateToolHintNamesThePlugin asserts the implicit gate's tool
// check renders the plugin line, never --required, locally and in CI.
func TestRunPreflight_GateToolHintNamesThePlugin(t *testing.T) {
	if !toolreq.PluginAvailable(toolreq.CurrentPlatform()) {
		t.Skip("the tools plugin line is only offered on linux/amd64")
	}
	for _, tc := range rangeCmdCIModes {
		t.Run(tc.name, func(t *testing.T) {
			stubPreflightSeams(t)
			rangeCmdEmptyPath(t)
			swapFunc(t, &isCIFn, func() bool { return tc.ci })
			swapFunc(t, &mintakaSkewFn, func(bool, io.Writer) error { return nil })
			swapFunc(t, &pluginCheckFn, func(bool, string, int, io.Writer) error { return nil })
			var gateErr error
			swapFunc(t, &preflightRunFn, func(opts preflight.Options) error {
				gateErr = opts.Check()
				return nil
			})

			surface := captureStderr(t, func() {
				if err := runPreflight(cmdAtPath("build go")); err != nil {
					t.Errorf("runPreflight = %v, want nil", err)
				}
			})
			if gateErr != nil {
				surface += "\n" + gateErr.Error()
			}
			rangeCmdAssertNoRequired(t, surface, "gol plugin install tools && gol tools install ")
		})
	}
}

// TestMintakaSkewFn_RemediationNeverInstallsMintaka asserts the mintaka skew
// check names the major this Golem needs and never recommends
// `gol tools install mintaka`, which would not downgrade a newer copy.
func TestMintakaSkewFn_RemediationNeverInstallsMintaka(t *testing.T) {
	for _, tc := range rangeCmdCIModes {
		t.Run(tc.name, func(t *testing.T) {
			bin := rangeCmdEmptyPath(t)
			script := "#!/bin/sh\necho 'mintaka version: 99.0.0'\n"
			if err := os.WriteFile(filepath.Join(bin, "mintaka"), []byte(script), 0o700); err != nil {
				t.Fatalf("write fake mintaka: %v", err)
			}

			var stderr bytes.Buffer
			err := mintakaSkewFn(tc.ci, &stderr)
			surface := stderr.String()
			if err != nil {
				surface += "\n" + err.Error()
			}
			if !strings.Contains(surface, "requires mintaka major") {
				t.Fatalf("output does not name the required major:\n%s", surface)
			}
			for _, banned := range []string{"gol tools install", "--required"} {
				if strings.Contains(surface, banned) {
					t.Errorf("skew remediation must not mention %q; output:\n%s", banned, surface)
				}
			}
		})
	}
}

// rangeCmdAssertNoRequired asserts surface carries a line naming the plugin
// command prefix and that the line never offers --required.
func rangeCmdAssertNoRequired(t *testing.T, surface, prefix string) {
	t.Helper()
	line := ""
	for _, l := range strings.Split(surface, "\n") {
		if strings.Contains(l, prefix) {
			line = l
			break
		}
	}
	if line == "" {
		t.Fatalf("no line names %q; output:\n%s", prefix, surface)
	}
	if strings.Contains(line, "--required") {
		t.Errorf("plugin line %q offers the retired --required flag", line)
	}
}
