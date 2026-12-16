package build

import (
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestBuildDotnetCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "dotnet")
	if cmd == nil {
		t.Error("dotnet sub-command should exist")
	}
}

func TestBuildDotnetCmd_RegisteredUnderBuild(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "dotnet")
	if cmd == nil {
		t.Error("dotnet should be registered under buildCmd")
	}
}

func TestBuildDotnetCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	if cmd.Use != "dotnet [name]" {
		t.Errorf("expected Use to be 'dotnet [name]', got %q", cmd.Use)
	}
}

func TestBuildDotnetCmd_AcceptsPositionalArg(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	if err := cmd.Args(cmd, nil); err != nil {
		t.Errorf("expected 0 args to be valid: %v", err)
	}
	if err := cmd.Args(cmd, []string{"myapp"}); err != nil {
		t.Errorf("expected 1 arg to be valid: %v", err)
	}
	if err := cmd.Args(cmd, []string{"a", "b"}); err == nil {
		t.Error("expected 2 args to be rejected")
	}
}

func TestBuildDotnetCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	if cmd.Short == "" {
		t.Error("buildDotnetCmd.Short should not be empty")
	}
}

func TestBuildDotnetCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	if cmd.Long == "" {
		t.Error("buildDotnetCmd.Long should not be empty")
	}
}

func TestBuildDotnetCmd_HasProjectDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --project-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --project-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildDotnetCmd_HasProjectNameFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("project-name")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --project-name flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --project-name to be string, got %q", flag.Value.Type())
	}
}

func TestBuildDotnetCmd_HasArtifactDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("artifact-dir")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have an --artifact-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --artifact-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildDotnetCmd_HasBuildImageFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("build-image")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --build-image flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --build-image to be string, got %q", flag.Value.Type())
	}
}

func TestBuildDotnetCmd_HasPullPolicyFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("pull-policy")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --pull-policy flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --pull-policy to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != builder.DefaultPullPolicy {
		t.Errorf("expected --pull-policy default to be %q, got %q", builder.DefaultPullPolicy, flag.DefValue)
	}
}

func TestBuildDotnetCmd_HasPullAlias(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("pull")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --pull alias flag")
	}
}

func TestBuildDotnetCmd_HasEnvFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("env")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --env flag")
	}
	if flag.Value.Type() != "stringArray" {
		t.Errorf("expected --env to be stringArray, got %q", flag.Value.Type())
	}
}

func TestBuildDotnetCmd_EnvAndPassthroughReachOptions(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.DotnetBuildOptions
	buildDotnetProjectFn = func(opts builder.DotnetBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	cmd := newTestCmd()
	cmd.SetArgs([]string{
		"dotnet", "myapp",
		"--project-dir", "/some/dir",
		"--env", "FOO=bar",
		"--env", "BAZ=qux,quux",
		"--", "--no-restore", "-v",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantEnv := []string{"FOO=bar", "BAZ=qux,quux"}
	if len(capturedOpts.ExtraEnv) != len(wantEnv) {
		t.Fatalf("expected ExtraEnv %v, got %v", wantEnv, capturedOpts.ExtraEnv)
	}
	for i := range wantEnv {
		if capturedOpts.ExtraEnv[i] != wantEnv[i] {
			t.Errorf("ExtraEnv[%d]: expected %q, got %q", i, wantEnv[i], capturedOpts.ExtraEnv[i])
		}
	}

	wantArgs := []string{"--no-restore", "-v"}
	if len(capturedOpts.ExtraArgs) != len(wantArgs) {
		t.Fatalf("expected ExtraArgs %v, got %v", wantArgs, capturedOpts.ExtraArgs)
	}
	for i := range wantArgs {
		if capturedOpts.ExtraArgs[i] != wantArgs[i] {
			t.Errorf("ExtraArgs[%d]: expected %q, got %q", i, wantArgs[i], capturedOpts.ExtraArgs[i])
		}
	}
}

func TestBuildDotnetCmd_TrailingDashWithNothingAfterIsNil(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.DotnetBuildOptions
	buildDotnetProjectFn = func(opts builder.DotnetBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	cmd := newTestCmd()
	cmd.SetArgs([]string{"dotnet", "myapp", "--project-dir", "/some/dir", "--"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedOpts.ExtraArgs != nil {
		t.Errorf("expected ExtraArgs to be nil when \"--\" has nothing after it, got %v", capturedOpts.ExtraArgs)
	}
}

func TestBuildDotnetCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.InheritedFlags().Lookup("skip-validation")
	if flag == nil {
		t.Error("buildDotnetCmd should inherit --skip-validation from buildCmd")
	}
}

func TestBuildDotnetCmd_TypeFlagRemoved(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("type")
	if flag != nil {
		t.Error("--type flag should have been removed; project type is now determined from project-build-config.yaml")
	}
}

func TestBuildDotnetCmd_ProjectDirNotRequired(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --project-dir flag")
	}
	annotations := flag.Annotations
	if _, ok := annotations["cobra_annotation_bash_completion_one_required_flag"]; ok {
		t.Error("--project-dir should not be marked as required")
	}
}

func TestBuildDotnetCmd_ProjectNameNotRequired(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.Flags().Lookup("project-name")
	if flag == nil {
		t.Fatal("buildDotnetCmd should have a --project-name flag")
	}
	annotations := flag.Annotations
	if _, ok := annotations["cobra_annotation_bash_completion_one_required_flag"]; ok {
		t.Error("--project-name should not be marked as required")
	}
}

func TestBuildDotnetCmd_AllFlagsPresent(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	expectedFlags := []string{
		"project-dir",
		"project-name",
		"artifact-dir",
		"build-image",
		"pull-policy",
		"pull",
	}
	for _, name := range expectedFlags {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("buildDotnetCmd should have --%s flag", name)
		}
	}
}

func TestBuildDotnetCmd_FlagDefaults(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	emptyFlags := []string{"project-dir", "project-name", "artifact-dir", "build-image"}
	for _, name := range emptyFlags {
		flag := cmd.Flags().Lookup(name)
		if flag == nil {
			t.Errorf("--%s flag not found", name)
			continue
		}
		if flag.DefValue != "" {
			t.Errorf("expected --%s default to be empty, got %q", name, flag.DefValue)
		}
	}
}

func TestBuildDotnetCmd_InheritsGenerateSBOM(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	flag := cmd.InheritedFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Error("buildDotnetCmd should inherit --generate-sbom from buildCmd")
	}
}

func TestBuildDotnetCmd_RunIsSet(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "dotnet")
	if cmd.RunE == nil {
		t.Error("buildDotnetCmd.RunE should be set")
	}
}

func TestExecuteDotnetBuild(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		projectDir string
		projName   string
		versionErr error
		buildErr   error
		getwdErr   error
		wantErr    string
	}{
		{
			name: "success-with-positional-arg",
			args: []string{"myapp"},
		},
		{
			name:       "success-with-project-dir",
			projectDir: "/some/dir",
		},
		{
			name:       "success-with-project-dir-and-name",
			projectDir: "/some/dir",
			projName:   "myapp",
		},
		{
			name:    "missing-project-dir",
			wantErr: "project directory is required",
		},
		{
			name:       "version-error",
			args:       []string{"myapp"},
			versionErr: fmt.Errorf("bad version"),
			wantErr:    "failed to compute version",
		},
		{
			name:     "build-error",
			args:     []string{"myapp"},
			buildErr: fmt.Errorf("dotnet build failed"),
			wantErr:  "failed to build .NET project",
		},
		{
			name:     "getwd-error",
			args:     []string{"myapp"},
			getwdErr: fmt.Errorf("no cwd"),
			wantErr:  "failed to get working directory",
		},
		{
			name:       "derives-name-from-dir-basename",
			projectDir: "/some/path/myapp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)

			if tt.getwdErr != nil {
				getwdFn = func() (string, error) { return "", tt.getwdErr }
			}
			if tt.versionErr != nil {
				deps.ResolveVersion = func(string) (*version.VersionResult, error) {
					return nil, tt.versionErr
				}
			}

			var capturedOpts builder.DotnetBuildOptions
			if tt.buildErr != nil {
				buildDotnetProjectFn = func(builder.DotnetBuildOptions) error { return tt.buildErr }
			} else {
				buildDotnetProjectFn = func(opts builder.DotnetBuildOptions) error {
					capturedOpts = opts
					return nil
				}
			}

			err := executeDotnetBuild(tt.args, dotnetBuildParams{
				projectDir:  tt.projectDir,
				projectName: tt.projName,
			})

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

			// Verify options were passed correctly
			if tt.args != nil && len(tt.args) > 0 {
				if capturedOpts.ProjectName != tt.args[0] {
					t.Errorf("expected ProjectName %q, got %q", tt.args[0], capturedOpts.ProjectName)
				}
			}
			if capturedOpts.Semver != "0.0.0-test" {
				t.Errorf("expected Semver '0.0.0-test', got %q", capturedOpts.Semver)
			}
		})
	}
}

func TestExecuteDotnetBuild_PassesPullPolicy(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.DotnetBuildOptions
	buildDotnetProjectFn = func(opts builder.DotnetBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeDotnetBuild([]string{"myapp"}, dotnetBuildParams{pullPolicy: "never"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy %q, got %q", "never", capturedOpts.PullPolicy)
	}
}

func TestExecuteDotnetBuild_RejectsInvalidPullPolicy(t *testing.T) {
	err := executeDotnetBuild([]string{"myapp"}, dotnetBuildParams{pullPolicy: "bogus"})
	if err == nil {
		t.Fatal("expected error for invalid pull policy, got nil")
	}
	if !strings.Contains(err.Error(), "invalid pull policy") {
		t.Errorf("expected 'invalid pull policy' error, got %q", err.Error())
	}
}
