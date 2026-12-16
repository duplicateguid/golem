package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/mintaka"
)

func TestRepoVersionCmd_Wiring(t *testing.T) {
	if repoVersionCmd == nil {
		t.Fatal("repoVersionCmd should be defined")
	}
	if repoVersionCmd.Use != "repo-version [mintaka-args...]" {
		t.Errorf("unexpected Use %q", repoVersionCmd.Use)
	}
	if !repoVersionCmd.DisableFlagParsing {
		t.Error("DisableFlagParsing must be true so flags forward to mintaka verbatim")
	}
	if !repoVersionCmd.SilenceUsage {
		t.Error("SilenceUsage should be true to keep passthrough output clean")
	}
	if repoVersionCmd.Short == "" {
		t.Error("repoVersionCmd should have a Short description")
	}
	if !strings.Contains(repoVersionCmd.Long, "mintaka repo-version") {
		t.Error("Long help should make the mintaka forwarding explicit")
	}

	var found bool
	for _, c := range rootCmd.Commands() {
		if c == repoVersionCmd {
			found = true
			break
		}
	}
	if !found {
		t.Error("repoVersionCmd should be registered on rootCmd")
	}
}

func TestRepoVersionCmd_RunE(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		forwardCode  int
		forwardErr   error
		wantExit     bool
		wantExitCode int
		wantErrSub   string
	}{
		{
			name:        "success forwards args and does not exit",
			args:        []string{"--json", "--prerelease-name", "alpha"},
			forwardCode: 0,
		},
		{
			name:         "non-zero exit is propagated verbatim",
			args:         []string{"--json"},
			forwardCode:  3,
			wantExit:     true,
			wantExitCode: 3,
		},
		{
			name:       "spawn failure surfaces actionable error",
			args:       nil,
			forwardErr: errors.New("mintaka not found on PATH: run `gol preflight`"),
			wantErrSub: "mintaka not found on PATH",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			swapFunc(t, &repoVersionForwardFn, func(args []string, s mintaka.Streams) (int, error) {
				gotArgs = args
				// --json is validated before emission, so a stub that emits
				// nothing is now itself a contract violation. Emit a valid
				// payload; this case is about argument forwarding and exit
				// propagation, not about payload shape.
				if s.Stdout != nil && tt.forwardErr == nil && tt.forwardCode == 0 {
					_, _ = s.Stdout.Write([]byte(
						`{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`))
				}
				return tt.forwardCode, tt.forwardErr
			})

			var exitCalled bool
			var gotExitCode int
			swapFunc(t, &repoVersionExitFn, func(code int) {
				exitCalled = true
				gotExitCode = code
			})

			err := repoVersionCmd.RunE(repoVersionCmd, tt.args)

			if tt.wantErrSub != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErrSub)
				}
				if !strings.Contains(err.Error(), tt.wantErrSub) {
					t.Errorf("error = %q, want substring %q", err.Error(), tt.wantErrSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("RunE returned unexpected error: %v", err)
			}
			if strings.Join(gotArgs, " ") != strings.Join(tt.args, " ") {
				t.Errorf("forwarded args = %v, want %v", gotArgs, tt.args)
			}
			if exitCalled != tt.wantExit {
				t.Errorf("exit called = %v, want %v", exitCalled, tt.wantExit)
			}
			if tt.wantExit && gotExitCode != tt.wantExitCode {
				t.Errorf("exit code = %d, want %d", gotExitCode, tt.wantExitCode)
			}
		})
	}
}

// TestRepoVersion_AttributesMintakaFailures pins this: mintaka renders its
// errors in the same fang box as Golem, so a failed `gol repo-version` must
// say which binary failed. The line goes to stderr only, after mintaka's own
// output, so --json stdout stays mintaka's bytes.
func TestRepoVersion_AttributesMintakaFailures(t *testing.T) {
	const attribution = "Any error above was reported by mintaka, not by golem."
	tests := []struct {
		name     string
		args     []string
		code     int
		wantLine string
	}{
		{name: "passthrough failure", code: 4, wantLine: "gol: mintaka repo-version exited with status 4. " + attribution},
		{name: "json failure", args: []string{"--json"}, code: 4, wantLine: "gol: mintaka repo-version exited with status 4. " + attribution},
		{name: "success is not annotated", code: 0},
		{name: "json success is not annotated", args: []string{"--json"}, code: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const mintakaErr = "ERROR\n  no version.yaml found\n"
			swapFunc(t, &repoVersionForwardFn, func(_ []string, s mintaka.Streams) (int, error) {
				_, _ = s.Stderr.Write([]byte(mintakaErr))
				if tt.code == 0 {
					_, _ = s.Stdout.Write([]byte(`{"version_tag":"1.2.3","base_version":"1.2.3","is_release":true}`))
				}
				return tt.code, nil
			})
			swapFunc(t, &repoVersionExitFn, func(int) {})

			var outBuf, errBuf bytes.Buffer
			repoVersionCmd.SetOut(&outBuf)
			repoVersionCmd.SetErr(&errBuf)
			t.Cleanup(func() {
				repoVersionCmd.SetOut(nil)
				repoVersionCmd.SetErr(nil)
			})

			if err := repoVersionCmd.RunE(repoVersionCmd, tt.args); err != nil {
				t.Fatalf("RunE returned unexpected error: %v", err)
			}
			stderr := errBuf.String()
			if tt.wantLine == "" {
				if strings.Contains(stderr, attribution) {
					t.Errorf("successful run was attributed: %q", stderr)
				}
				return
			}
			if want := mintakaErr + tt.wantLine + "\n"; stderr != want {
				t.Errorf("stderr = %q, want mintaka's output followed by the attribution %q", stderr, want)
			}
			if strings.Contains(outBuf.String(), attribution) {
				t.Errorf("attribution leaked onto stdout: %q", outBuf.String())
			}
		})
	}
}
