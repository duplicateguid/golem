package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/updater"
)

// TestUpdateCmd_FailureReachesTheExitStatus pins the contract a script depends
// on: `gol update` must not report success when the update did not happen.
//
// The command used to print "update failed: …" and return nothing, so cobra saw
// a clean run and the process exited 0. A caller had no way to tell a refused
// cross-major upgrade or a failed GitHub query from a successful no-op. Every
// dispatch path is covered because each one reaches a different updater entry
// point, and only the returned error carries into the exit status.
func TestUpdateCmd_FailureReachesTheExitStatus(t *testing.T) {
	lookupFailure := errors.New("update check failed: gh api: exit status 1")
	refusal := errors.New("latest prerelease 6.0.0-alpha.1 is on a different major version than 5.0.0")
	missing := errors.New("no release found for tag 99.99.99 on GitHub: Not Found")

	tests := []struct {
		name       string
		prerelease bool
		version    string
		result     error
		wantErr    bool
		wantCause  string
	}{
		{
			name:      "stable path reports a failed lookup",
			result:    lookupFailure,
			wantErr:   true,
			wantCause: "update check failed",
		},
		{
			name:       "prerelease path reports a cross-major refusal",
			prerelease: true,
			result:     refusal,
			wantErr:    true,
			wantCause:  "different major version",
		},
		{
			name:      "explicit version path reports a missing release",
			version:   "99.99.99",
			result:    missing,
			wantErr:   true,
			wantCause: "no release found",
		},
		{
			name:    "a successful no-op still succeeds",
			result:  nil,
			wantErr: false,
		},
		{
			// An applied update is a success even though the updater signals it
			// with a sentinel error, so it must not reach the exit status.
			name:    "an applied update is not a failure",
			result:  updater.ErrUpdateApplied,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			respond := func(_ string, _ bool) (string, error) { return "5.0.1", tt.result }
			swapFunc(t, &forceUpdateFn, respond)
			swapFunc(t, &forceUpdatePrereleaseFn, respond)
			swapFunc(t, &forceUpdateToVersionFn, func(_, _ string) (string, error) {
				return "5.0.1", tt.result
			})
			swapFunc(t, &fetchReleaseBodyFn, func(string) (string, error) { return "notes", nil })
			swapFunc(t, &updateLatestPrerelease, tt.prerelease)
			swapFunc(t, &updateVersion, tt.version)
			swapFunc(t, &updateAllowMajor, false)

			var err error
			_ = captureStderr(t, func() {
				_ = captureStdout(t, func() { err = updateCmd.RunE(updateCmd, nil) })
			})

			if !tt.wantErr {
				if err != nil {
					t.Fatalf("RunE = %v, want nil so the process exits 0", err)
				}
				return
			}
			if err == nil {
				t.Fatal("RunE = nil, so the process exits 0 and the caller cannot detect the failure")
			}
			if !strings.Contains(err.Error(), tt.wantCause) {
				t.Errorf("error = %q, want it to preserve %q", err, tt.wantCause)
			}
		})
	}
}
