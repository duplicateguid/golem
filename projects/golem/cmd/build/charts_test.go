package build

import (
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestBuildChartsCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "charts")
	if cmd == nil {
		t.Error("charts sub-command should exist")
	}
}

func TestBuildChartsCmd_RegisteredUnderBuild(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "charts")
	if cmd == nil {
		t.Error("charts should be registered under buildCmd")
	}
}

func TestBuildChartsCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	if cmd.Use != "charts" {
		t.Errorf("expected Use to be 'charts', got %q", cmd.Use)
	}
}

func TestBuildChartsCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	if cmd.Short == "" {
		t.Error("buildChartsCmd.Short should not be empty")
	}
}

func TestBuildChartsCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	if cmd.Long == "" {
		t.Error("buildChartsCmd.Long should not be empty")
	}
}

func TestBuildChartsCmd_HasHelmImageFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	flag := cmd.Flags().Lookup("helm-image")
	if flag == nil {
		t.Fatal("buildHelmChartsCmd should have a --helm-image flag")
	}
	if flag.DefValue != builder.DefaultHelmBuildImage {
		t.Errorf("expected --helm-image default to be %q, got %q", builder.DefaultHelmBuildImage, flag.DefValue)
	}
}

func TestBuildChartsCmd_HasPullPolicyFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	flag := cmd.Flags().Lookup("pull-policy")
	if flag == nil {
		t.Fatal("buildHelmChartsCmd should have a --pull-policy flag")
	}
	if flag.DefValue != builder.DefaultPullPolicy {
		t.Errorf("expected --pull-policy default to be %q, got %q", builder.DefaultPullPolicy, flag.DefValue)
	}
}

func TestBuildChartsCmd_HelmImageFlagType(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	flag := cmd.Flags().Lookup("helm-image")
	if flag == nil {
		t.Fatal("--helm-image flag not found")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --helm-image to be string, got %q", flag.Value.Type())
	}
}

func TestBuildChartsCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	flag := cmd.InheritedFlags().Lookup("skip-validation")
	if flag == nil {
		t.Error("buildChartsCmd should inherit --skip-validation from parent buildCmd")
	}
}

func TestBuildChartsCmd_InheritsGenerateSBOM(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	flag := cmd.InheritedFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Error("buildChartsCmd should inherit --generate-sbom from parent buildCmd")
	}
}

func TestBuildChartsCmd_RunIsSet(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	if cmd.RunE == nil {
		t.Error("buildChartsCmd.RunE should be set")
	}
}

func TestBuildChartsCmd_AcceptsNoArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{}); err != nil {
			t.Errorf("buildChartsCmd should accept zero args, got error: %v", err)
		}
	}
}

func TestBuildChartsCmd_HelmImageCanBeOverridden(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	flag := cmd.Flags().Lookup("helm-image")
	if flag == nil {
		t.Fatal("--helm-image flag not found")
	}
	custom := "custom-helm:v1"
	if err := flag.Value.Set(custom); err != nil {
		t.Fatalf("failed to set --helm-image: %v", err)
	}
	if flag.Value.String() != custom {
		t.Errorf("expected helm-image to be %q, got %q", custom, flag.Value.String())
	}
}

func TestBuildChartsCmd_NoSubcommands(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "charts")
	if len(cmd.Commands()) != 0 {
		t.Errorf("charts should have no sub-commands, got %d", len(cmd.Commands()))
	}
}

func TestExecuteHelmChartsBuild(t *testing.T) {
	tests := []struct {
		name          string
		skipVal       bool
		versionErr    error
		validationErr error
		buildErr      error
		getwdErr      error
		wantErr       string
	}{
		{
			name: "success",
		},
		{
			name:    "success-skip-validation",
			skipVal: true,
		},
		{
			name:     "getwd-error",
			getwdErr: fmt.Errorf("no cwd"),
			wantErr:  "failed to get working directory",
		},
		{
			name:       "version-error",
			versionErr: fmt.Errorf("bad version"),
			wantErr:    "failed to compute version",
		},
		{
			name:          "validation-error",
			validationErr: fmt.Errorf("lint failed"),
			wantErr:       "Helm chart validation failed",
		},
		{
			name:     "build-error",
			buildErr: fmt.Errorf("chart build failed"),
			wantErr:  "failed to build Helm charts",
		},
		{
			name:          "validation-skipped-on-flag",
			skipVal:       true,
			validationErr: fmt.Errorf("should not be called"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			skipBuildValidation = tt.skipVal

			if tt.getwdErr != nil {
				getwdFn = func() (string, error) { return "", tt.getwdErr }
			}
			if tt.versionErr != nil {
				deps.ResolveVersion = func(string) (*version.VersionResult, error) {
					return nil, tt.versionErr
				}
			}
			if tt.validationErr != nil {
				deps.RunHelmValidation = func(string, string, string, string) error {
					return tt.validationErr
				}
			}
			if tt.buildErr != nil {
				buildChartsFn = func(string, string, string, string) error { return tt.buildErr }
			}

			err := executeHelmChartsBuild()

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestExecuteHelmChartsBuild_ValidationCalled(t *testing.T) {
	initTestDeps(t)
	skipBuildValidation = false

	validationCalled := false
	deps.RunHelmValidation = func(string, string, string, string) error {
		validationCalled = true
		return nil
	}

	err := executeHelmChartsBuild()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !validationCalled {
		t.Error("RunHelmValidation should be called when skipBuildValidation is false")
	}
}

func TestExecuteHelmChartsBuild_ValidationReceivesImageAndPolicy(t *testing.T) {
	initTestDeps(t)
	skipBuildValidation = false

	customImage := "my-custom:v1"
	customPolicy := "never"
	helmBuildImage = customImage
	helmPullPolicy = customPolicy

	var gotImage, gotPolicy string
	deps.RunHelmValidation = func(_, _, img, pol string) error {
		gotImage = img
		gotPolicy = pol
		return nil
	}

	if err := executeHelmChartsBuild(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotImage != customImage {
		t.Errorf("validation image = %q, want %q", gotImage, customImage)
	}
	if gotPolicy != customPolicy {
		t.Errorf("validation pullPolicy = %q, want %q", gotPolicy, customPolicy)
	}
}

func TestExecuteHelmChartsBuild_ValidationNotCalledWhenSkipped(t *testing.T) {
	initTestDeps(t)
	skipBuildValidation = true

	validationCalled := false
	deps.RunHelmValidation = func(string, string, string, string) error {
		validationCalled = true
		return nil
	}

	err := executeHelmChartsBuild()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if validationCalled {
		t.Error("RunHelmValidation should not be called when skipBuildValidation is true")
	}
}
