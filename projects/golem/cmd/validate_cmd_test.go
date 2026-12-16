package cmd

import (
	"errors"
	"testing"
)

func TestRunHelmValidation(t *testing.T) {
	tests := []struct {
		name    string
		workDir string
		semver  string
		mockErr error
		wantErr bool
	}{
		{
			name:    "success",
			workDir: "/some/dir",
			semver:  "1.0.0",
			mockErr: nil,
			wantErr: false,
		},
		{
			name:    "validation error",
			workDir: "/some/dir",
			semver:  "0.0.0",
			mockErr: errors.New("chart lint failed"),
			wantErr: true,
		},
		{
			name:    "empty semver succeeds",
			workDir: "/tmp",
			semver:  "",
			mockErr: nil,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotDir, gotVer string
			swapFunc(t, &cmdRunHelmValidationFn, func(workDir, semver, helmImage, pullPolicy string) error {
				gotDir = workDir
				gotVer = semver
				return tt.mockErr
			})

			err := runHelmValidation(tt.workDir, tt.semver, "", "")

			if (err != nil) != tt.wantErr {
				t.Errorf("runHelmValidation() error = %v, wantErr %v", err, tt.wantErr)
			}
			if gotDir != tt.workDir {
				t.Errorf("workDir = %q, want %q", gotDir, tt.workDir)
			}
			if gotVer != tt.semver {
				t.Errorf("semver = %q, want %q", gotVer, tt.semver)
			}
		})
	}
}

func TestValidateCmd_Exists(t *testing.T) {
	if validateCmd == nil {
		t.Error("validateCmd should be defined")
	}
}

func TestValidateCmd_RegisteredUnderRoot(t *testing.T) {
	found := false
	for _, cmd := range rootCmd.Commands() {
		if cmd.Name() == "validate" {
			found = true
			break
		}
	}
	if !found {
		t.Error("validateCmd should be registered under rootCmd")
	}
}
