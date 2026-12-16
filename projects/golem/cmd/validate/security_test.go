package validate

import (
	"errors"
	"testing"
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
