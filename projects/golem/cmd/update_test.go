package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/updater"
	"github.com/spf13/cobra"
)

func TestUpdateCmd_Exists(t *testing.T) {
	if updateCmd == nil {
		t.Error("updateCmd should be defined")
	}
}

func TestUpdateCmd_Use(t *testing.T) {
	if updateCmd.Use != "update" {
		t.Errorf("expected Use to be 'update', got %q", updateCmd.Use)
	}
}

func TestUpdateCmd_HasShortDescription(t *testing.T) {
	if updateCmd.Short == "" {
		t.Error("updateCmd should have a Short description")
	}
}

func TestUpdateCmd_HasLatestPrereleaseFlag(t *testing.T) {
	flag := updateCmd.Flags().Lookup("latest-prerelease")
	if flag == nil {
		t.Fatal("expected --latest-prerelease flag to be defined")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected default value 'false', got %q", flag.DefValue)
	}
}

func TestUpdateCmd_HasVersionFlag(t *testing.T) {
	flag := updateCmd.Flags().Lookup("version")
	if flag == nil {
		t.Fatal("expected --version flag to be defined")
	}
	if flag.DefValue != "" {
		t.Errorf("expected empty default value, got %q", flag.DefValue)
	}
}

func TestUpdateCmd_HasLongDescription(t *testing.T) {
	if updateCmd.Long == "" {
		t.Error("updateCmd should have a Long description")
	}
}

func TestUpdateCmd_FlagsMutuallyExclusive(t *testing.T) {
	preFlag := updateCmd.Flags().Lookup("latest-prerelease")
	verFlag := updateCmd.Flags().Lookup("version")
	if preFlag == nil || verFlag == nil {
		t.Fatal("both --latest-prerelease and --version must be defined")
	}
	if preFlag.Value.Type() != "bool" {
		t.Errorf("expected --latest-prerelease to be bool, got %q", preFlag.Value.Type())
	}
	if verFlag.Value.Type() != "string" {
		t.Errorf("expected --version to be string, got %q", verFlag.Value.Type())
	}
}

func TestUpdateCmd_DefaultFlagValues(t *testing.T) {
	if updateLatestPrerelease {
		t.Error("updateLatestPrerelease should default to false")
	}
}

// ---------- printReleaseNotes tests ----------

func TestPrintReleaseNotes(t *testing.T) {
	tests := []struct {
		name       string
		tag        string
		body       string
		fetchErr   error
		wantStderr string
	}{
		{
			name:       "success with body",
			tag:        "v1.0.0",
			body:       "Bug fixes and improvements",
			fetchErr:   nil,
			wantStderr: "Release notes for v1.0.0",
		},
		{
			name:       "success with body contains content",
			tag:        "v1.0.0",
			body:       "Bug fixes and improvements",
			fetchErr:   nil,
			wantStderr: "Bug fixes and improvements",
		},
		{
			name:       "empty body prints nothing",
			tag:        "v2.0.0",
			body:       "",
			fetchErr:   nil,
			wantStderr: "",
		},
		{
			name:       "fetch error prints warning",
			tag:        "v3.0.0",
			body:       "",
			fetchErr:   errors.New("gh not found"),
			wantStderr: "could not fetch release notes",
		},
		{
			name:       "fetch error includes details",
			tag:        "v3.0.0",
			body:       "",
			fetchErr:   errors.New("gh not found"),
			wantStderr: "gh not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &fetchReleaseBodyFn, func(tag string) (string, error) {
				return tt.body, tt.fetchErr
			})

			out := captureStderr(t, func() { printReleaseNotes(tt.tag) })

			if tt.wantStderr != "" && !strings.Contains(out, tt.wantStderr) {
				t.Errorf("stderr = %q, want substring %q", out, tt.wantStderr)
			}
			if tt.wantStderr == "" && out != "" {
				t.Errorf("expected no stderr output, got %q", out)
			}
		})
	}
}

// ---------- updateCmd.RunE tests ----------

func TestUpdateCmdRun_AlreadyUpToDate(t *testing.T) {
	swapFunc(t, &forceUpdateFn, func(string, bool) (string, error) { return "", nil })
	swapFunc(t, &updateLatestPrerelease, false)
	swapFunc(t, &updateVersion, "")

	out := captureStdout(t, func() { _ = updateCmd.RunE(updateCmd, nil) })
	if !strings.Contains(out, "Already up to date") {
		t.Errorf("expected 'Already up to date', got %q", out)
	}
}

func TestUpdateCmdRun_UpdateApplied(t *testing.T) {
	swapFunc(t, &forceUpdateFn, func(string, bool) (string, error) {
		return "v9.0.0", updater.ErrUpdateApplied
	})
	swapFunc(t, &fetchReleaseBodyFn, func(string) (string, error) { return "new stuff", nil })
	swapFunc(t, &updateLatestPrerelease, false)
	swapFunc(t, &updateVersion, "")

	out := captureStderr(t, func() { _ = updateCmd.RunE(updateCmd, nil) })
	if !strings.Contains(out, "new stuff") {
		t.Errorf("expected release notes in stderr, got %q", out)
	}
}

func TestUpdateCmdRun_UpdateError(t *testing.T) {
	swapFunc(t, &forceUpdateFn, func(string, bool) (string, error) {
		return "", errors.New("download failed")
	})
	swapFunc(t, &updateLatestPrerelease, false)
	swapFunc(t, &updateVersion, "")

	var err error
	out := captureStderr(t, func() { err = updateCmd.RunE(updateCmd, nil) })

	if err == nil {
		t.Fatal("expected an error to be returned so the process exits non-zero")
	}
	if !strings.Contains(err.Error(), "update failed") {
		t.Errorf("error = %q, want it to mention 'update failed'", err)
	}
	if !strings.Contains(err.Error(), "download failed") {
		t.Errorf("error = %q, want the underlying cause preserved", err)
	}
	if strings.Contains(out, "update failed") {
		t.Errorf("the failure was printed to stderr (%q) instead of returned, which exits 0", out)
	}
}

func TestUpdateCmdRun_Prerelease(t *testing.T) {
	called := false
	swapFunc(t, &forceUpdatePrereleaseFn, func(string, bool) (string, error) {
		called = true
		return "", nil
	})
	swapFunc(t, &updateLatestPrerelease, true)
	swapFunc(t, &updateVersion, "")

	_ = captureStdout(t, func() { _ = updateCmd.RunE(updateCmd, nil) })
	if !called {
		t.Error("expected forceUpdatePrereleaseFn to be called")
	}
}

func TestUpdateCmdRun_SpecificVersion(t *testing.T) {
	var gotVersion string
	swapFunc(t, &forceUpdateToVersionFn, func(_ string, ver string) (string, error) {
		gotVersion = ver
		return "", nil
	})
	swapFunc(t, &updateLatestPrerelease, false)
	swapFunc(t, &updateVersion, "3.2.0")

	_ = captureStdout(t, func() { _ = updateCmd.RunE(updateCmd, nil) })
	if gotVersion != "3.2.0" {
		t.Errorf("expected version '3.2.0', got %q", gotVersion)
	}
}

func TestUpdateCmdRun_Dispatch(t *testing.T) {
	tests := []struct {
		name       string
		prerelease bool
		version    string
		expectFn   string
	}{
		{"default dispatch", false, "", "forceUpdate"},
		{"prerelease dispatch", true, "", "forceUpdatePrerelease"},
		{"specific version dispatch", false, "1.0.0", "forceUpdateToVersion"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var called string
			swapFunc(t, &forceUpdateFn, func(string, bool) (string, error) {
				called = "forceUpdate"
				return "", nil
			})
			swapFunc(t, &forceUpdatePrereleaseFn, func(string, bool) (string, error) {
				called = "forceUpdatePrerelease"
				return "", nil
			})
			swapFunc(t, &forceUpdateToVersionFn, func(string, string) (string, error) {
				called = "forceUpdateToVersion"
				return "", nil
			})
			swapFunc(t, &updateLatestPrerelease, tt.prerelease)
			swapFunc(t, &updateVersion, tt.version)

			cmd := &cobra.Command{Use: "update"}
			_ = captureStdout(t, func() { _ = updateCmd.RunE(cmd, nil) })

			if called != tt.expectFn {
				t.Errorf("expected %q to be called, got %q", tt.expectFn, called)
			}
		})
	}
}
