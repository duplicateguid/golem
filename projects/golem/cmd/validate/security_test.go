package validate

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"

	"udit.ca/golem/internal/config"
	"udit.ca/golem/internal/scans"
)

func TestSecurityCmd_Fields(t *testing.T) {
	cmd := newTestCmd()
	sub := mustFindSubcommand(t, cmd, "security")

	tests := []struct {
		name string
		ok   bool
		msg  string
	}{
		{"use", sub.Use == "security", "Use != security"},
		{"short set", sub.Short != "", "Short is empty"},
		{"long set", sub.Long != "", "Long is empty"},
		{"runE set", sub.RunE != nil, "RunE is nil"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.ok {
				t.Error(tt.msg)
			}
		})
	}
}

func TestSecurityCmd_RunE(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		scanErr error
		wantErr bool
	}{
		{
			name:    "success",
			args:    []string{"security"},
			wantErr: false,
		},
		{
			name:    "scan error",
			args:    []string{"security"},
			scanErr: errors.New("grype scan failed"),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotSBOMDir string
			mockScanSecurity(t, func(_, sbomDir string) error {
				gotSBOMDir = sbomDir
				return tt.scanErr
			})
			cmd := newTestCmd()
			silenceCmd(cmd)
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Execute() error = %v, wantErr %v", err, tt.wantErr)
			}
			if gotSBOMDir != "artifacts/sboms" {
				t.Errorf("sbomDir = %q, want %q", gotSBOMDir, "artifacts/sboms")
			}
		})
	}
}

// TestSecurityScanRecorder covers where the record of a scan goes, for `gol
// validate security` and for the scan that is part of `gol validate`.
func TestSecurityScanRecorder(t *testing.T) {
	const named = "records"
	flag := []string{"security", "--" + recordDirFlag, named}
	tests := []struct {
		name      string
		args      []string
		ci        string
		saveStats bool
		wantDir   string // empty means not saved
		wantCI    bool
	}{
		{name: "local", args: []string{"security"}, saveStats: true, wantDir: "scans"},
		{name: "part of validate", saveStats: true, wantDir: "scans"},
		{name: "saving turned off", args: []string{"security"}},
		{name: "in CI", args: []string{"security"}, ci: "true", saveStats: true},
		{name: "part of validate in CI", ci: "true", saveStats: true},
		{name: "named directory", args: flag, saveStats: true, wantDir: named},
		{name: "named directory, saving turned off", args: flag, wantDir: named},
		{name: "named directory in CI", args: flag, ci: "true", wantDir: named, wantCI: true},
		{name: "empty name", args: []string{"security", "--" + recordDirFlag, ""}, saveStats: true, wantDir: "scans"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configDir := t.TempDir()
			t.Setenv(config.EnvConfigDir, configDir)
			t.Setenv("CI", tt.ci)
			const saveStats = "save-stats"
			orig := viper.Get(saveStats)
			viper.Set(saveStats, tt.saveStats)
			t.Cleanup(func() { viper.Set(saveStats, orig) })
			mockGetwd(t, t.TempDir())
			var rec *scans.Recorder
			mockScanSecurity(t, nil)
			scanSecurityFn = func(_, _ string, r *scans.Recorder) error { rec = r; return nil }

			cmd := newTestCmd()
			silenceCmd(cmd)
			cmd.SetArgs(append([]string{}, tt.args...))
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}

			if tt.wantDir == "" {
				if rec != nil {
					t.Fatalf("saves in %s, want nothing saved", rec.Dir)
				}
				return
			}
			want := tt.wantDir
			if want != named {
				want = filepath.Join(configDir, want)
			}
			if rec == nil || rec.Dir != want || rec.CI != tt.wantCI {
				t.Errorf("recorder = %+v, want one for %s with CI = %v", rec, want, tt.wantCI)
			}
		})
	}
}
