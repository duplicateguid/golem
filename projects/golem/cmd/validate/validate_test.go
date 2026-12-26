package validate

import (
	"errors"
	"testing"

	"udit.ca/golem/internal/scans"
	"udit.ca/golem/internal/version"

	"github.com/spf13/cobra"
)

// --- shared test helpers ---

func testDeps() Deps {
	return Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
		},
	}
}

func newTestCmd() *cobra.Command {
	return NewValidateCmd(testDeps())
}

func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
			return sub
		}
	}
	return nil
}

func mustFindSubcommand(t *testing.T, parent *cobra.Command, name string) *cobra.Command {
	t.Helper()
	cmd := findSubcommand(parent, name)
	if cmd == nil {
		t.Fatalf("%s sub-command not found", name)
	}
	return cmd
}

func mockValidateCharts(t *testing.T, fn func(string, string, string, string) error) {
	t.Helper()
	orig := validateChartsFn
	validateChartsFn = fn
	t.Cleanup(func() { validateChartsFn = orig })
}

func mockScanSecurity(t *testing.T, fn func(string, string) error) {
	t.Helper()
	orig := scanSecurityFn
	scanSecurityFn = func(root, sbomDir string, _ *scans.Recorder) error { return fn(root, sbomDir) }
	t.Cleanup(func() { scanSecurityFn = orig })
}

func mockGetwd(t *testing.T, dir string) {
	t.Helper()
	orig := getwdFn
	getwdFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { getwdFn = orig })
}

func mockHasSubdirs(t *testing.T, fn func(string) bool) {
	t.Helper()
	orig := hasSubdirsFn
	hasSubdirsFn = fn
	t.Cleanup(func() { hasSubdirsFn = orig })
}

func silenceCmd(cmd *cobra.Command) {
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
}

// --- validate command tests ---

func TestNewValidateCmd_Fields(t *testing.T) {
	cmd := newTestCmd()
	tests := []struct {
		name string
		ok   bool
		msg  string
	}{
		{"not nil", cmd != nil, "NewValidateCmd returned nil"},
		{"use", cmd.Use == "validate", "Use != validate"},
		{"short set", cmd.Short != "", "Short is empty"},
		{"long set", cmd.Long != "", "Long is empty"},
		{"runE set", cmd.RunE != nil, "RunE is nil"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.ok {
				t.Error(tt.msg)
			}
		})
	}
}

func TestNewValidateCmd_Subcommands(t *testing.T) {
	cmd := newTestCmd()
	tests := []struct {
		name string
	}{
		{"charts"},
		{"security"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if findSubcommand(cmd, tt.name) == nil {
				t.Errorf("sub-command %q not found", tt.name)
			}
		})
	}
}

func TestRunHelmValidation(t *testing.T) {
	tests := []struct {
		name    string
		fn      func(string, string, string, string) error
		wantErr bool
	}{
		{
			name:    "success",
			fn:      func(string, string, string, string) error { return nil },
			wantErr: false,
		},
		{
			name:    "validation error",
			fn:      func(string, string, string, string) error { return errors.New("chart lint failed") },
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockValidateCharts(t, tt.fn)
			err := RunHelmValidation("/tmp", "1.0.0", "", "")
			if (err != nil) != tt.wantErr {
				t.Fatalf("RunHelmValidation() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestRunHelmValidation_Arguments(t *testing.T) {
	tests := []struct {
		name      string
		workDir   string
		semver    string
		helmImage string
	}{
		{"default image", "/repo", "1.2.3", ""},
		{"custom image", "/other", "0.1.0", "my-image:latest"},
		{"empty workdir", "", "2.0.0", "img:v2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origImg := validateHelmImage
			validateHelmImage = tt.helmImage
			t.Cleanup(func() { validateHelmImage = origImg })

			var gotWorkDir, gotSemver, gotImage string
			mockValidateCharts(t, func(w, s, i, _ string) error {
				gotWorkDir = w
				gotSemver = s
				gotImage = i
				return nil
			})
			if err := RunHelmValidation(tt.workDir, tt.semver, "", ""); err != nil {
				t.Fatal(err)
			}
			if gotWorkDir != tt.workDir {
				t.Errorf("workDir = %q, want %q", gotWorkDir, tt.workDir)
			}
			if gotSemver != tt.semver {
				t.Errorf("semver = %q, want %q", gotSemver, tt.semver)
			}
			if gotImage != tt.helmImage {
				t.Errorf("helmImage = %q, want %q", gotImage, tt.helmImage)
			}
		})
	}
}

func TestRunHelmValidation_OverrideImageTakesPrecedence(t *testing.T) {
	origImg := validateHelmImage
	validateHelmImage = "flag-image:v1"
	t.Cleanup(func() { validateHelmImage = origImg })

	var gotImage, gotPolicy string
	mockValidateCharts(t, func(_, _, img, pol string) error {
		gotImage = img
		gotPolicy = pol
		return nil
	})

	if err := RunHelmValidation("/tmp", "1.0.0", "override-image:v2", "never"); err != nil {
		t.Fatal(err)
	}
	if gotImage != "override-image:v2" {
		t.Errorf("helmImage = %q, want %q", gotImage, "override-image:v2")
	}
	if gotPolicy != "never" {
		t.Errorf("pullPolicy = %q, want %q", gotPolicy, "never")
	}
}

func TestRunHelmValidation_FallsBackToFlags(t *testing.T) {
	origImg := validateHelmImage
	origPol := validatePullPolicy
	validateHelmImage = "flag-image:v1"
	validatePullPolicy = "missing"
	t.Cleanup(func() {
		validateHelmImage = origImg
		validatePullPolicy = origPol
	})

	var gotImage, gotPolicy string
	mockValidateCharts(t, func(_, _, img, pol string) error {
		gotImage = img
		gotPolicy = pol
		return nil
	})

	if err := RunHelmValidation("/tmp", "1.0.0", "", ""); err != nil {
		t.Fatal(err)
	}
	if gotImage != "flag-image:v1" {
		t.Errorf("helmImage = %q, want %q", gotImage, "flag-image:v1")
	}
	if gotPolicy != "missing" {
		t.Errorf("pullPolicy = %q, want %q", gotPolicy, "missing")
	}
}

func TestNewValidateCmd_RunE(t *testing.T) {
	tests := []struct {
		name        string
		resolveFn   func(string) (*version.VersionResult, error)
		hasCharts   bool
		chartsErr   error
		securityErr error
		wantErr     bool
		wantCall    bool
		wantSecCall bool
	}{
		{
			name: "success with charts",
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			hasCharts:   true,
			wantErr:     false,
			wantCall:    true,
			wantSecCall: true,
		},
		{
			name: "no charts still runs security",
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			hasCharts:   false,
			wantErr:     false,
			wantCall:    false,
			wantSecCall: true,
		},
		{
			name: "resolver error",
			resolveFn: func(string) (*version.VersionResult, error) {
				return nil, errors.New("version failed")
			},
			wantErr:     true,
			wantCall:    false,
			wantSecCall: false,
		},
		{
			name: "chart validation error stops before security",
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			hasCharts:   true,
			chartsErr:   errors.New("chart failed"),
			wantErr:     true,
			wantCall:    true,
			wantSecCall: false,
		},
		{
			name: "security scan error",
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			hasCharts:   true,
			securityErr: errors.New("scan failed"),
			wantErr:     true,
			wantCall:    true,
			wantSecCall: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockGetwd(t, t.TempDir())
			mockHasSubdirs(t, func(string) bool { return tt.hasCharts })
			var called bool
			mockValidateCharts(t, func(string, string, string, string) error {
				called = true
				return tt.chartsErr
			})
			var secCalled bool
			mockScanSecurity(t, func(string, string) error {
				secCalled = true
				return tt.securityErr
			})
			cmd := NewValidateCmd(Deps{ResolveVersion: tt.resolveFn})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetArgs([]string{})
			err := cmd.Execute()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Execute() error = %v, wantErr %v", err, tt.wantErr)
			}
			if called != tt.wantCall {
				t.Errorf("validateChartsFn called = %v, want %v", called, tt.wantCall)
			}
			if secCalled != tt.wantSecCall {
				t.Errorf("scanSecurityFn called = %v, want %v", secCalled, tt.wantSecCall)
			}
		})
	}
}
