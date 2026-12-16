package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// setUpdateFlag sets one flag on the real updateCmd and restores both its value
// and its Changed state afterwards, so flag-group validation sees exactly the
// combination under test and later tests are unaffected.
func setUpdateFlag(t *testing.T, name, value string) {
	t.Helper()
	f := updateCmd.Flags().Lookup(name)
	if f == nil {
		t.Fatalf("gol update has no --%s flag", name)
	}
	origValue := f.Value.String()
	origChanged := f.Changed
	if err := updateCmd.Flags().Set(name, value); err != nil {
		t.Fatalf("set --%s=%s: %v", name, value, err)
	}
	t.Cleanup(func() {
		if err := f.Value.Set(origValue); err != nil {
			t.Fatalf("restore --%s: %v", name, err)
		}
		f.Changed = origChanged
	})
}

// TestUpdateCmd_AllowMajorFlag documents the opt-in that crosses a major
// version boundary, including the combinations the command refuses.
func TestUpdateCmd_AllowMajorFlag(t *testing.T) {
	f := updateCmd.Flags().Lookup("allow-major")
	if f == nil {
		t.Fatal("gol update must expose --allow-major as the deliberate major-upgrade opt-in")
	}
	if f.DefValue != "false" {
		t.Errorf("--allow-major default = %q, want %q so a major upgrade is never the default", f.DefValue, "false")
	}

	tests := []struct {
		name    string
		flags   map[string]string
		wantErr bool
	}{
		{name: "allow-major alone", flags: map[string]string{"allow-major": "true"}},
		{name: "allow-major with latest-prerelease", flags: map[string]string{"allow-major": "true", "latest-prerelease": "true"}},
		{
			// --version already names one exact release, so combining the two
			// is a contradiction rather than a refinement.
			name:    "allow-major with version",
			flags:   map[string]string{"allow-major": "true", "version": "5.0.0"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for name, value := range tt.flags {
				setUpdateFlag(t, name, value)
			}

			err := updateCmd.ValidateFlagGroups()

			if tt.wantErr {
				if err == nil {
					t.Fatalf("flags %v accepted, want a mutual-exclusion error", tt.flags)
				}
				if !strings.Contains(err.Error(), "allow-major") {
					t.Errorf("error %q does not name the offending flag", err)
				}
				return
			}
			if err != nil {
				t.Errorf("flags %v rejected: %v", tt.flags, err)
			}
		})
	}
}

// TestUpdateCmdRun_PassesAllowMajor makes sure the flag actually reaches the
// updater; a guard that the command never forwards would be silently absolute.
func TestUpdateCmdRun_PassesAllowMajor(t *testing.T) {
	tests := []struct {
		name       string
		prerelease bool
		allowMajor bool
	}{
		{name: "stable path, capped", prerelease: false, allowMajor: false},
		{name: "stable path, allowed", prerelease: false, allowMajor: true},
		{name: "prerelease path, capped", prerelease: true, allowMajor: false},
		{name: "prerelease path, allowed", prerelease: true, allowMajor: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := struct {
				called     bool
				allowMajor bool
			}{}

			record := func(_ string, allowMajor bool) (string, error) {
				got.called = true
				got.allowMajor = allowMajor
				return "", nil
			}
			swapFunc(t, &forceUpdateFn, record)
			swapFunc(t, &forceUpdatePrereleaseFn, record)
			swapFunc(t, &updateLatestPrerelease, tt.prerelease)
			swapFunc(t, &updateAllowMajor, tt.allowMajor)
			swapFunc(t, &updateVersion, "")

			_ = captureStdout(t, func() { _ = updateCmd.RunE(updateCmd, nil) })

			if !got.called {
				t.Fatal("expected the updater to be invoked")
			}
			if got.allowMajor != tt.allowMajor {
				t.Errorf("updater received allowMajor = %v, want %v", got.allowMajor, tt.allowMajor)
			}
		})
	}
}

// TestUpdateCmd_HelpDocumentsMajorBoundary keeps the user-facing promise and
// the code from drifting apart.
func TestUpdateCmd_HelpDocumentsMajorBoundary(t *testing.T) {
	long := updateCmd.Long
	for _, want := range []string{"major version boundary is never crossed", "--allow-major"} {
		if !strings.Contains(long, want) {
			t.Errorf("gol update help does not mention %q", want)
		}
	}

	var allowMajor *pflag.Flag
	updateCmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Name == "allow-major" {
			allowMajor = f
		}
	})
	if allowMajor == nil {
		t.Fatal("--allow-major is missing from the flag set")
	}
	if !strings.Contains(allowMajor.Usage, "major") {
		t.Errorf("--allow-major usage %q does not explain what it allows", allowMajor.Usage)
	}
}
