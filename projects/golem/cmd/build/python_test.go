package build

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestBuildPythonCmd_Exists(t *testing.T) {
	if findSubCmd(newTestCmd(), "python") == nil {
		t.Error("python sub-command should exist")
	}
}

func TestBuildPythonCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "python")
	if cmd.Use != "python [name]" {
		t.Errorf("expected Use 'python [name]', got %q", cmd.Use)
	}
}

func TestBuildPythonCmd_AcceptsPositionalArg(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "python")
	if err := cmd.Args(cmd, []string{"myapp"}); err != nil {
		t.Errorf("expected 1 arg valid: %v", err)
	}
	if err := cmd.Args(cmd, []string{"a", "b"}); err == nil {
		t.Error("expected 2 args rejected")
	}
}

func TestBuildPythonCmd_Flags(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "python")
	for _, name := range []string{"project-dir", "project-name", "artifact-dir", "build-image", "build-system", "output", "pull-policy", "pull", "env"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("python command should have --%s flag", name)
		}
	}
	if cmd.Flags().Lookup("skip-lint") == nil {
		t.Error("python command should have --skip-lint flag")
	}
	if cmd.Flags().Lookup("pytest-marker") == nil {
		t.Error("python command should have --pytest-marker flag")
	}
}

// TestBuildPythonCmd_AcceptsPassthroughAfterDash asserts that args after a
// trailing "--" don't count against the single positional-arg limit, unlike
// the pre-passthrough cobra.MaximumNArgs(1) behaviour.
func TestBuildPythonCmd_AcceptsPassthroughAfterDash(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "python")
	rawArgs := []string{"myapp", "--", "--pytest-arg", "-x"}
	if err := cmd.ParseFlags(rawArgs); err != nil {
		t.Fatalf("ParseFlags(%v) failed: %v", rawArgs, err)
	}
	if err := cmd.Args(cmd, cmd.Flags().Args()); err != nil {
		t.Errorf("expected passthrough args after -- accepted: %v", err)
	}

	cmd2 := mustFindSubCmd(t, newTestCmd(), "python")
	rawArgs2 := []string{"a", "b", "--", "-x"}
	if err := cmd2.ParseFlags(rawArgs2); err != nil {
		t.Fatalf("ParseFlags(%v) failed: %v", rawArgs2, err)
	}
	if err := cmd2.Args(cmd2, cmd2.Flags().Args()); err == nil {
		t.Error("expected 2 pre-dash positional args rejected")
	}
}

// TestBuildPythonCmd_ForwardsEnvAndPassthroughArgs exercises the full cobra
// Execute() path (so ArgsLenAtDash is populated) and asserts --env values and
// trailing "--" pass-through args reach BuildPythonProject via
// PythonBuildOptions.
func TestBuildPythonCmd_ForwardsEnvAndPassthroughArgs(t *testing.T) {
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
	}
	stubTestRunnerFactory(t)

	var captured builder.PythonBuildOptions
	buildPythonProjectFn = func(opts builder.PythonBuildOptions) error {
		captured = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{
		"python", "myapp",
		"--env", "KEY=value1",
		"--env", "GOFLAGS=-mod=mod,-x",
		"--", "--pytest-arg", "-x",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantEnv := []string{"KEY=value1", "GOFLAGS=-mod=mod,-x"}
	assertStringSliceEqual(t, "ExtraEnv", captured.ExtraEnv, wantEnv)

	wantArgs := []string{"--pytest-arg", "-x"}
	assertStringSliceEqual(t, "ExtraArgs", captured.ExtraArgs, wantArgs)

	if captured.ProjectName != "myapp" {
		t.Errorf("expected ProjectName 'myapp', got %q", captured.ProjectName)
	}
}

// TestBuildPythonCmd_InvalidEnvRejected asserts a malformed --env value fails
// before BuildPythonProject is invoked.
func TestBuildPythonCmd_InvalidEnvRejected(t *testing.T) {
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
	}
	stubTestRunnerFactory(t)

	called := false
	buildPythonProjectFn = func(builder.PythonBuildOptions) error {
		called = true
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{"python", "myapp", "--env", "1BAD=value"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected error for invalid --env value")
	}
	if called {
		t.Error("expected BuildPythonProject not to be called for invalid --env")
	}
}

func TestBuildPythonCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "python")
	if cmd.InheritedFlags().Lookup("skip-validation") == nil {
		t.Error("python command should inherit --skip-validation")
	}
}

func TestBuildPythonCmd_RunError(t *testing.T) {
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
	}
	stubTestRunnerFactory(t)
	buildPythonProjectFn = func(builder.PythonBuildOptions) error {
		return fmt.Errorf("boom")
	}

	cmd := newTestCmd()
	sub := mustFindSubCmd(t, cmd, "python")
	err := sub.RunE(sub, []string{"myapp"})
	if err == nil || !strings.Contains(err.Error(), "failed to build Python project") {
		t.Fatalf("expected build failure propagated through RunE, got %v", err)
	}
}

func TestParsePythonOutput(t *testing.T) {
	tests := []struct {
		in      string
		want    builder.PythonOutput
		wantErr bool
	}{
		{in: "", want: builder.PythonOutputNone},
		{in: "wheel", want: builder.PythonOutputWheel},
		{in: "onefile", want: builder.PythonOutputOnefile},
		{in: "bogus", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parsePythonOutput(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tt.in)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("parsePythonOutput(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestResolvePythonLinter(t *testing.T) {
	tests := []struct {
		in      string
		want    builder.PythonLinter
		wantErr bool
	}{
		{in: "", want: builder.PythonLinterDefault},
		{in: "ruff", want: builder.PythonLinterRuff},
		{in: "pylint", want: builder.PythonLinterPylint},
		{in: "flake8", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := resolvePythonLinter(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tt.in)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("resolvePythonLinter(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestExecutePythonBuild_InvalidLinter(t *testing.T) {
	initTestDeps(t)
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{linter: "flake8"})
	if err == nil || !strings.Contains(err.Error(), "invalid --linter") {
		t.Fatalf("expected invalid --linter error, got %v", err)
	}
}

func TestResolvePythonBuildSystem_ExplicitAndInvalid(t *testing.T) {
	initTestDeps(t)

	for _, v := range []string{"auto", "uv", "poetry", "requirements"} {
		got, err := resolvePythonBuildSystem(v, "")
		if err != nil {
			t.Errorf("unexpected error for %q: %v", v, err)
		}
		if string(got) != v {
			t.Errorf("expected %q, got %q", v, got)
		}
	}

	if _, err := resolvePythonBuildSystem("bogus", ""); err == nil {
		t.Error("expected error for invalid build system")
	}
}

func TestResolvePythonBuildSystem_AutoDetects(t *testing.T) {
	initTestDeps(t)
	detectPythonBuildSystemFn = func(string) (builder.PythonBuildSystem, string) {
		return builder.PythonBuildPoetry, "detected"
	}
	got, err := resolvePythonBuildSystem("", "/some/dir")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != builder.PythonBuildPoetry {
		t.Errorf("expected detected poetry, got %q", got)
	}
}

func TestExecutePythonBuild_PassesOptions(t *testing.T) {
	initTestDeps(t)
	detectPythonBuildSystemFn = func(string) (builder.PythonBuildSystem, string) {
		return builder.PythonBuildUv, "detected"
	}

	var captured builder.PythonBuildOptions
	buildPythonProjectFn = func(opts builder.PythonBuildOptions) error {
		captured = opts
		return nil
	}

	err := executePythonBuild([]string{"web-app"}, pythonBuildParams{
		output:       "onefile",
		linter:       "pylint",
		skipLint:     true,
		pytestMarker: "smoke",
		pullPolicy:   "always",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.ProjectName != "web-app" {
		t.Errorf("expected ProjectName 'web-app', got %q", captured.ProjectName)
	}
	if captured.PytestMarker != "smoke" {
		t.Errorf("expected PytestMarker 'smoke', got %q", captured.PytestMarker)
	}
	if captured.Output != builder.PythonOutputOnefile {
		t.Errorf("expected Output onefile, got %q", captured.Output)
	}
	if captured.Linter != builder.PythonLinterPylint {
		t.Errorf("expected Linter pylint, got %q", captured.Linter)
	}
	if captured.BuildSystem != builder.PythonBuildUv {
		t.Errorf("expected BuildSystem uv, got %q", captured.BuildSystem)
	}
	if !captured.SkipLint {
		t.Error("expected SkipLint true")
	}
	if captured.Semver != "0.0.0-test" {
		t.Errorf("expected Semver '0.0.0-test', got %q", captured.Semver)
	}
}

func TestExecutePythonBuild_DerivesNameFromProjectDir(t *testing.T) {
	initTestDeps(t)
	detectPythonBuildSystemFn = func(string) (builder.PythonBuildSystem, string) {
		return builder.PythonBuildUv, "detected"
	}
	var captured builder.PythonBuildOptions
	buildPythonProjectFn = func(opts builder.PythonBuildOptions) error {
		captured = opts
		return nil
	}

	err := executePythonBuild(nil, pythonBuildParams{projectDir: filepath.Join("some", "web-app")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.ProjectName != "web-app" {
		t.Errorf("expected ProjectName derived as 'web-app', got %q", captured.ProjectName)
	}
	if captured.ProjectDir != filepath.Join("some", "web-app") {
		t.Errorf("expected ProjectDir preserved, got %q", captured.ProjectDir)
	}
}

func TestExecutePythonBuild_DerivesNameFromDotProjectDir(t *testing.T) {
	initTestDeps(t)
	detectPythonBuildSystemFn = func(string) (builder.PythonBuildSystem, string) {
		return builder.PythonBuildUv, "detected"
	}
	var captured builder.PythonBuildOptions
	buildPythonProjectFn = func(opts builder.PythonBuildOptions) error {
		captured = opts
		return nil
	}

	err := executePythonBuild(nil, pythonBuildParams{projectDir: "."})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if captured.ProjectName == "" || captured.ProjectName == "." {
		t.Errorf("expected ProjectName derived from absolute cwd, got %q", captured.ProjectName)
	}
	if captured.ProjectDir != "." {
		t.Errorf("expected ProjectDir preserved, got %q", captured.ProjectDir)
	}
}

func TestExecutePythonBuild_InvalidBuildSystem(t *testing.T) {
	initTestDeps(t)
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{
		projectDir:  "somedir",
		buildSystem: "bogus",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid --build-system") {
		t.Fatalf("expected invalid --build-system error, got %v", err)
	}
}

func TestExecutePythonBuild_InvalidOutput(t *testing.T) {
	initTestDeps(t)
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{output: "tarball"})
	if err == nil || !strings.Contains(err.Error(), "invalid --output") {
		t.Fatalf("expected invalid --output error, got %v", err)
	}
}

func TestExecutePythonBuild_InvalidPullPolicy(t *testing.T) {
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{pullPolicy: "bogus"})
	if err == nil || !strings.Contains(err.Error(), "invalid pull policy") {
		t.Fatalf("expected invalid pull policy error, got %v", err)
	}
}

// TestExecutePythonBuild_InvalidEnv asserts a malformed env entry fails fast
// before any build system detection or version resolution.
func TestExecutePythonBuild_InvalidEnv(t *testing.T) {
	initTestDeps(t)
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{env: []string{"1BAD=value"}})
	if err == nil || !strings.Contains(err.Error(), "invalid environment variable") {
		t.Fatalf("expected invalid environment variable error, got %v", err)
	}
}

// TestExecutePythonBuild_PassesEnvAndExtraArgs asserts env and extraArgs
// params are forwarded verbatim into PythonBuildOptions.
func TestExecutePythonBuild_PassesEnvAndExtraArgs(t *testing.T) {
	initTestDeps(t)
	detectPythonBuildSystemFn = func(string) (builder.PythonBuildSystem, string) {
		return builder.PythonBuildUv, "detected"
	}
	var captured builder.PythonBuildOptions
	buildPythonProjectFn = func(opts builder.PythonBuildOptions) error {
		captured = opts
		return nil
	}

	err := executePythonBuild([]string{"web-app"}, pythonBuildParams{
		env:       []string{"KEY=value1", "BARE"},
		extraArgs: []string{"--pytest-arg", "-x"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertStringSliceEqual(t, "ExtraEnv", captured.ExtraEnv, []string{"KEY=value1", "BARE"})
	assertStringSliceEqual(t, "ExtraArgs", captured.ExtraArgs, []string{"--pytest-arg", "-x"})
}

func TestExecutePythonBuild_RequiresProjectDir(t *testing.T) {
	initTestDeps(t)
	err := executePythonBuild(nil, pythonBuildParams{})
	if err == nil || !strings.Contains(err.Error(), "project directory is required") {
		t.Fatalf("expected project directory required error, got %v", err)
	}
}

func TestExecutePythonBuild_BuildError(t *testing.T) {
	initTestDeps(t)
	buildPythonProjectFn = func(builder.PythonBuildOptions) error {
		return fmt.Errorf("boom")
	}
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{})
	if err == nil || !strings.Contains(err.Error(), "failed to build Python project") {
		t.Fatalf("expected build failure wrap, got %v", err)
	}
}

func TestExecutePythonBuild_VersionError(t *testing.T) {
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return nil, fmt.Errorf("bad version")
	}
	err := executePythonBuild([]string{"myapp"}, pythonBuildParams{})
	if err == nil || !strings.Contains(err.Error(), "failed to compute version") {
		t.Fatalf("expected version error, got %v", err)
	}
}
