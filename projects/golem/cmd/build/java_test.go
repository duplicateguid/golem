package build

import (
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestBuildJavaCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "java")
	if cmd == nil {
		t.Error("java sub-command should exist")
	}
}

func TestBuildJavaCmd_RegisteredUnderBuild(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "java")
	if cmd == nil {
		t.Error("java should be registered under buildCmd")
	}
}

func TestBuildJavaCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	if cmd.Use != "java [name]" {
		t.Errorf("expected Use to be 'java [name]', got %q", cmd.Use)
	}
}

func TestBuildJavaCmd_AcceptsPositionalArg(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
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

func TestBuildJavaCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	if cmd.Short == "" {
		t.Error("buildJavaCmd.Short should not be empty")
	}
}

func TestBuildJavaCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	if cmd.Long == "" {
		t.Error("buildJavaCmd.Long should not be empty")
	}
}

func TestBuildJavaCmd_HasProjectDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --project-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --project-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_HasProjectNameFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("project-name")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --project-name flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --project-name to be string, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_HasArtifactDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("artifact-dir")
	if flag == nil {
		t.Fatal("buildJavaCmd should have an --artifact-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --artifact-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_HasBuildImageFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("build-image")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --build-image flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --build-image to be string, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_HasPullPolicyFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("pull-policy")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --pull-policy flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --pull-policy to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != builder.DefaultPullPolicy {
		t.Errorf("expected --pull-policy default to be %q, got %q", builder.DefaultPullPolicy, flag.DefValue)
	}
}

func TestBuildJavaCmd_HasPullAlias(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("pull")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --pull alias flag")
	}
}

func TestBuildJavaCmd_HasBuildArgsFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("build-args")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --build-args flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --build-args to be string, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_HasContainerMountDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("container-mount-dir")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --container-mount-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --container-mount-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_HasTypeFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("type")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --type flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --type to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != "" {
		t.Errorf("expected --type default to be empty, got %q", flag.DefValue)
	}
}

func TestBuildJavaCmd_ProjectDirNotRequired(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --project-dir flag")
	}
	annotations := flag.Annotations
	if _, ok := annotations["cobra_annotation_bash_completion_one_required_flag"]; ok {
		t.Error("--project-dir should not be marked as required")
	}
}

func TestBuildJavaCmd_ProjectNameNotRequired(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("project-name")
	if flag == nil {
		t.Fatal("buildJavaCmd should have a --project-name flag")
	}
	annotations := flag.Annotations
	if _, ok := annotations["cobra_annotation_bash_completion_one_required_flag"]; ok {
		t.Error("--project-name should not be marked as required")
	}
}

func TestBuildJavaCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.InheritedFlags().Lookup("skip-validation")
	if flag == nil {
		t.Error("buildJavaCmd should inherit --skip-validation from buildCmd")
	}
}

func TestBuildJavaCmd_AllFlagsPresent(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	expectedFlags := []string{
		"project-dir",
		"project-name",
		"artifact-dir",
		"build-image",
		"build-args",
		"container-mount-dir",
		"type",
		"pull-policy",
		"pull",
		"env",
	}
	for _, name := range expectedFlags {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("buildJavaCmd should have --%s flag", name)
		}
	}
}

func TestBuildJavaCmd_HasEnvFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("env")
	if flag == nil {
		t.Fatal("buildJavaCmd should have an --env flag")
	}
	if flag.Value.Type() != "stringArray" {
		t.Errorf("expected --env to be a stringArray flag, got %q", flag.Value.Type())
	}
}

func TestBuildJavaCmd_AcceptsDashDashArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	if err := cmd.ParseFlags([]string{"myapp", "--", "-DskipITs", "-q"}); err != nil {
		t.Fatalf("ParseFlags failed: %v", err)
	}
	if err := cmd.Args(cmd, cmd.Flags().Args()); err != nil {
		t.Errorf("expected positional + passthrough args to be valid: %v", err)
	}

	cmd2 := mustFindSubCmd(t, newTestCmd(), "java")
	if err := cmd2.ParseFlags([]string{"a", "b", "--", "-x"}); err != nil {
		t.Fatalf("ParseFlags failed: %v", err)
	}
	if err := cmd2.Args(cmd2, cmd2.Flags().Args()); err == nil {
		t.Error("expected 2 pre-dash positional args to still be rejected")
	}
}

func TestBuildJavaCmd_FlagDefaults(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	emptyFlags := []string{"project-dir", "project-name", "artifact-dir", "build-image", "build-args", "container-mount-dir", "type"}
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

func TestBuildJavaCmd_TypeFlagAcceptsExecutable(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("type")
	if flag == nil {
		t.Fatal("--type flag not found")
	}
	if err := flag.Value.Set("executable"); err != nil {
		t.Errorf("--type should accept 'executable': %v", err)
	}
}

func TestBuildJavaCmd_TypeFlagAcceptsLibrary(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.Flags().Lookup("type")
	if flag == nil {
		t.Fatal("--type flag not found")
	}
	if err := flag.Value.Set("library"); err != nil {
		t.Errorf("--type should accept 'library': %v", err)
	}
}

func TestBuildJavaCmd_InheritsGenerateSBOM(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	flag := cmd.InheritedFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Error("buildJavaCmd should inherit --generate-sbom from buildCmd")
	}
}

func TestBuildJavaCmd_RunIsSet(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "java")
	if cmd.RunE == nil {
		t.Error("buildJavaCmd.RunE should be set")
	}
}

func TestExecuteJavaBuild(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		projectDir  string
		projName    string
		projectType string
		versionErr  error
		buildErr    error
		getwdErr    error
		wantErr     string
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
			name:        "success-with-explicit-type-executable",
			args:        []string{"myapp"},
			projectType: "executable",
		},
		{
			name:        "success-with-explicit-type-library",
			args:        []string{"myapp"},
			projectType: "library",
		},
		{
			name:    "missing-project-dir",
			wantErr: "project directory is required",
		},
		{
			name:        "invalid-type",
			args:        []string{"myapp"},
			projectType: "badtype",
			wantErr:     "invalid --type value",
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
			buildErr: fmt.Errorf("maven build failed"),
			wantErr:  "failed to build Java project",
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
		{
			name:       "auto-detects-project-type",
			projectDir: "/some/dir",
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

			var capturedOpts builder.JavaBuildOptions
			if tt.buildErr != nil {
				buildJavaProjectFn = func(builder.JavaBuildOptions) error { return tt.buildErr }
			} else {
				buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
					capturedOpts = opts
					return nil
				}
			}

			err := executeJavaBuild(tt.args, javaBuildParams{
				projectDir:  tt.projectDir,
				projectName: tt.projName,
				projectType: tt.projectType,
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

			if capturedOpts.Semver != "0.0.0-test" {
				t.Errorf("expected Semver '0.0.0-test', got %q", capturedOpts.Semver)
			}
			if tt.projectType == "executable" && capturedOpts.ProjectType != builder.ProjectTypeExecutable {
				t.Errorf("expected ProjectType executable, got %q", capturedOpts.ProjectType)
			}
			if tt.projectType == "library" && capturedOpts.ProjectType != builder.ProjectTypeLibrary {
				t.Errorf("expected ProjectType library, got %q", capturedOpts.ProjectType)
			}
		})
	}
}

func TestExecuteJavaBuild_PassesPullPolicy(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeJavaBuild([]string{"myapp"}, javaBuildParams{projectType: "executable", pullPolicy: "never"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy %q, got %q", "never", capturedOpts.PullPolicy)
	}
}

func TestExecuteJavaBuild_RejectsInvalidPullPolicy(t *testing.T) {
	err := executeJavaBuild([]string{"myapp"}, javaBuildParams{projectType: "executable", pullPolicy: "bogus"})
	if err == nil {
		t.Fatal("expected error for invalid pull policy, got nil")
	}
	if !strings.Contains(err.Error(), "invalid pull policy") {
		t.Errorf("expected 'invalid pull policy' error, got %q", err.Error())
	}
}

func TestExecuteJavaBuild_PassesBuildArgs(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeJavaBuild([]string{"myapp"}, javaBuildParams{buildArgs: "-Pproduction", projectType: "executable"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.BuildArgs != "-Pproduction" {
		t.Errorf("expected BuildArgs '-Pproduction', got %q", capturedOpts.BuildArgs)
	}
}

func TestExecuteJavaBuild_AutoDetectsType(t *testing.T) {
	initTestDeps(t)

	detected := false
	detectJavaProjectTypeFn = func(string) (builder.ProjectType, string) {
		detected = true
		return builder.ProjectTypeLibrary, "pom.xml says jar"
	}

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeJavaBuild(nil, javaBuildParams{projectDir: "/some/dir"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !detected {
		t.Error("expected detectJavaProjectTypeFn to be called")
	}
	if capturedOpts.ProjectType != builder.ProjectTypeLibrary {
		t.Errorf("expected auto-detected library type, got %q", capturedOpts.ProjectType)
	}
}

func TestExecuteJavaBuild_PassesExtraArgsAndEnv(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	extraArgs := []string{"-DskipITs", "-q"}
	extraEnv := []string{"MAVEN_OPTS=-Xmx2g", "OTHER=1,2"}
	err := executeJavaBuild([]string{"myapp"}, javaBuildParams{
		projectType: "executable",
		extraArgs:   extraArgs,
		extraEnv:    extraEnv,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertStringSliceEqual(t, "ExtraArgs", capturedOpts.ExtraArgs, extraArgs)
	assertStringSliceEqual(t, "ExtraEnv", capturedOpts.ExtraEnv, extraEnv)
}

func TestExecuteJavaBuild_NilExtraArgsAndEnvByDefault(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeJavaBuild([]string{"myapp"}, javaBuildParams{projectType: "executable"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(capturedOpts.ExtraArgs) != 0 {
		t.Errorf("expected no ExtraArgs, got %#v", capturedOpts.ExtraArgs)
	}
	if len(capturedOpts.ExtraEnv) != 0 {
		t.Errorf("expected no ExtraEnv, got %#v", capturedOpts.ExtraEnv)
	}
}

// TestBuildJavaCmd_ExecuteWiresPassthrough is an end-to-end test of the
// java sub-command's RunE: it verifies that "--env" flags and a trailing
// "--" on the real CLI args flow through splitDashArgs into
// JavaBuildOptions.ExtraEnv/ExtraArgs.
func TestBuildJavaCmd_ExecuteWiresPassthrough(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{
		"java", "myapp",
		"--env", "MAVEN_OPTS=-Xmx2g",
		"--env", "FLAGS=-mod=mod,-x",
		"--", "-DskipITs", "-q",
	})
	root.SetOut(new(strings.Builder))
	root.SetErr(new(strings.Builder))

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	assertStringSliceEqual(t, "ExtraEnv", capturedOpts.ExtraEnv, []string{"MAVEN_OPTS=-Xmx2g", "FLAGS=-mod=mod,-x"})
	assertStringSliceEqual(t, "ExtraArgs", capturedOpts.ExtraArgs, []string{"-DskipITs", "-q"})
	if capturedOpts.ProjectName != "myapp" {
		t.Errorf("expected ProjectName %q, got %q", "myapp", capturedOpts.ProjectName)
	}
}

// TestBuildJavaCmd_ExecuteWithDashDashOnly verifies "--" with nothing after
// it results in nil ExtraArgs (not a one-element slice with an empty string).
func TestBuildJavaCmd_ExecuteWithDashDashOnly(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.JavaBuildOptions
	buildJavaProjectFn = func(opts builder.JavaBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{"java", "myapp", "--"})
	root.SetOut(new(strings.Builder))
	root.SetErr(new(strings.Builder))

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(capturedOpts.ExtraArgs) != 0 {
		t.Errorf("expected no ExtraArgs, got %#v", capturedOpts.ExtraArgs)
	}
}
