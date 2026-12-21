package build

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// mkGoFlags builds a goBuildFlags value from the same positional argument
// order the old executeGoBuild signature used, keeping test call sites
// terse after the collapse into a flags struct.
func mkGoFlags(projectDir, binaryName, artifactDir, buildImage, coveragePrefix, projectType string, local bool, pullPolicy, goCacheDir, goModCacheDir, buildPackage string) goBuildFlags {
	return goBuildFlags{
		projectDir:     projectDir,
		binaryName:     binaryName,
		artifactDir:    artifactDir,
		buildImage:     buildImage,
		coveragePrefix: coveragePrefix,
		projectType:    projectType,
		local:          local,
		pullPolicy:     pullPolicy,
		goCacheDir:     goCacheDir,
		goModCacheDir:  goModCacheDir,
		buildPackage:   buildPackage,
	}
}

func TestBuildGoCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "go")
	if cmd == nil {
		t.Error("go sub-command should exist")
	}
}

func TestBuildGoCmd_RegisteredUnderBuild(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "go")
	if cmd == nil {
		t.Error("go should be registered under buildCmd")
	}
}

func TestBuildGoCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	if cmd.Use != "go [name]" {
		t.Errorf("expected Use to be 'go [name]', got %q", cmd.Use)
	}
}

func TestBuildGoCmd_AcceptsPositionalArg(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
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

func TestBuildGoCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	if cmd.Short == "" {
		t.Error("buildGoCmd.Short should not be empty")
	}
}

func TestBuildGoCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	if cmd.Long == "" {
		t.Error("buildGoCmd.Long should not be empty")
	}
}

func TestBuildGoCmd_HasProjectDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --project-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --project-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildGoCmd_HasBinaryNameFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("binary-name")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --binary-name flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --binary-name to be string, got %q", flag.Value.Type())
	}
}

func TestBuildGoCmd_HasArtifactDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("artifact-dir")
	if flag == nil {
		t.Fatal("buildGoCmd should have an --artifact-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --artifact-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildGoCmd_HasBuildImageFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("build-image")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --build-image flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --build-image to be string, got %q", flag.Value.Type())
	}
}

func TestBuildGoCmd_HasPullPolicyFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("pull-policy")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --pull-policy flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --pull-policy to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != builder.DefaultPullPolicy {
		t.Errorf("expected --pull-policy default to be %q, got %q", builder.DefaultPullPolicy, flag.DefValue)
	}
}

func TestBuildGoCmd_HasPullAlias(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("pull")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --pull alias flag")
	}
}

func TestBuildGoCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.InheritedFlags().Lookup("skip-validation")
	if flag == nil {
		t.Error("buildGoCmd should inherit --skip-validation from buildCmd")
	}
}

func TestBuildGoCmd_InheritsGenerateSBOM(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.InheritedFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Error("buildGoCmd should inherit --generate-sbom from buildCmd")
	}
}

func TestBuildGoCmd_HasTypeFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("type")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --type flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --type to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != "" {
		t.Errorf("expected --type default to be empty, got %q", flag.DefValue)
	}
}

func TestBuildGoCmd_HasBuildPackageFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("build-package")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --build-package flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --build-package to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != "" {
		t.Errorf("expected --build-package default to be empty, got %q", flag.DefValue)
	}
}

func TestBuildGoCmd_ProjectDirNotRequired(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("project-dir")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --project-dir flag")
	}
	annotations := flag.Annotations
	if _, ok := annotations["cobra_annotation_bash_completion_one_required_flag"]; ok {
		t.Error("--project-dir should not be marked as required")
	}
}

func TestBuildGoCmd_BinaryNameNotRequired(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("binary-name")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --binary-name flag")
	}
	annotations := flag.Annotations
	if _, ok := annotations["cobra_annotation_bash_completion_one_required_flag"]; ok {
		t.Error("--binary-name should not be marked as required")
	}
}

func TestBuildGoCmd_HasCoveragePathPrefixFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("coverage-path-prefix")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --coverage-path-prefix flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --coverage-path-prefix to be string, got %q", flag.Value.Type())
	}
	if flag.DefValue != "" {
		t.Errorf("expected --coverage-path-prefix default to be empty, got %q", flag.DefValue)
	}
}

func TestBuildGoCmd_TypeFlagAcceptsExecutable(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("type")
	if flag == nil {
		t.Fatal("--type flag not found")
	}
	if err := flag.Value.Set("executable"); err != nil {
		t.Errorf("--type should accept 'executable': %v", err)
	}
}

func TestBuildGoCmd_TypeFlagAcceptsLibrary(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("type")
	if flag == nil {
		t.Fatal("--type flag not found")
	}
	if err := flag.Value.Set("library"); err != nil {
		t.Errorf("--type should accept 'library': %v", err)
	}
}

func TestBuildGoCmd_AllFlagsPresent(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	expectedFlags := []string{
		"project-dir",
		"binary-name",
		"artifact-dir",
		"build-image",
		"coverage-path-prefix",
		"type",
		"local",
		"pull-policy",
		"pull",
		"go-cache-dir",
		"go-mod-cache-dir",
	}
	for _, name := range expectedFlags {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("buildGoCmd should have --%s flag", name)
		}
	}
}

func TestBuildGoCmd_FlagDefaults(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	emptyFlags := []string{"project-dir", "binary-name", "artifact-dir", "build-image", "coverage-path-prefix", "type"}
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

func TestDetectCI_RespectsEnvVar(t *testing.T) {
	t.Setenv("GOLEM_CI", "1")
	if !detectCI() {
		t.Error("detectCI should return true when GOLEM_CI is set")
	}
}

func TestDetectCI_FalseWhenClean(t *testing.T) {
	envVars := []string{"VERSION_TAG", "GOLEM_CI", "CI", "GITHUB_ACTIONS", "GITLAB_CI", "JENKINS_URL"}
	for _, v := range envVars {
		t.Setenv(v, "")
	}
	if detectCI() {
		t.Error("detectCI should return false when no CI vars are set")
	}
}

func TestDetectCI_AllVars(t *testing.T) {
	ciVars := []string{"VERSION_TAG", "GOLEM_CI", "CI", "GITHUB_ACTIONS", "GITLAB_CI", "JENKINS_URL"}
	for _, v := range ciVars {
		t.Run(v, func(t *testing.T) {
			// Clear all CI vars first
			for _, cv := range ciVars {
				t.Setenv(cv, "")
			}
			t.Setenv(v, "1")
			if !detectCI() {
				t.Errorf("detectCI should return true when %s is set", v)
			}
		})
	}
}

func TestGitCommitHash(t *testing.T) {
	tests := []struct {
		name     string
		abbrev   string
		detached bool
	}{
		{name: "seven-character abbreviation", abbrev: "7"},
		{name: "long abbreviation", abbrev: "12"},
		{name: "full-length abbreviation", abbrev: "40"},
		{name: "detached HEAD", abbrev: "12", detached: true},
		{name: "non-git directory"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			want := ""
			if tt.abbrev != "" {
				full := initGoMetadataRepo(t, dir, tt.abbrev)
				want = full[:8]
				if tt.detached {
					_ = runGoMetadataGit(t, dir, "checkout", "--detach", "HEAD")
				}
			}

			if hash := gitCommitHash(dir); hash != want {
				t.Errorf("gitCommitHash() = %q, want %q", hash, want)
			}
		})
	}
}

func runGoMetadataGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initGoMetadataRepo(t *testing.T, dir, abbrev string) string {
	t.Helper()
	_ = runGoMetadataGit(t, dir, "init")
	_ = runGoMetadataGit(t, dir, "config", "core.abbrev", abbrev)
	_ = runGoMetadataGit(t, dir, "-c", "user.email=test@test.com", "-c", "user.name=test",
		"-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "init")
	full := runGoMetadataGit(t, dir, "rev-parse", "HEAD")
	if len(full) < 8 {
		t.Fatalf("git returned a SHA too short for metadata: %q", full)
	}
	return full
}

func TestGitCommitHash_UnusableGitOutput(t *testing.T) {
	tests := []struct {
		name   string
		script string
	}{
		{name: "git error", script: "echo 'cannot read HEAD' >&2; exit 1"},
		{name: "empty output", script: "exit 0"},
		{name: "short output", script: "echo abc1234"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			if got := gitCommitHash(dir); got != "" {
				t.Errorf("gitCommitHash() = %q, want empty optional metadata", got)
			}
		})
	}
}

func TestExecuteGoBuild_GitMetadata(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprintf("local=%t", local), func(t *testing.T) {
			initTestDeps(t)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			full := initGoMetadataRepo(t, dir, "40")
			getwdFn = func() (string, error) { return dir, nil }
			var got builder.GoBuildOptions
			buildGoProjectFn = func(opts builder.GoBuildOptions) error {
				got = opts
				return nil
			}
			flags := goBuildFlags{
				projectDir:  dir,
				artifactDir: filepath.Join(t.TempDir(), "artifacts"),
				projectType: "executable",
				local:       local,
			}
			if err := executeGoBuild(nil, flags); err != nil {
				t.Fatal(err)
			}
			if got.GitCommit != full[:8] {
				t.Errorf("GitCommit = %q, want %q", got.GitCommit, full[:8])
			}
			if got.IsCI != !local {
				t.Errorf("IsCI = %t, want %t", got.IsCI, !local)
			}
			if got.Semver != "0.0.0-test" {
				t.Errorf("Semver = %q, want delegated version unchanged", got.Semver)
			}
		})
	}
}

func TestExecuteGoBuild(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		projectDir  string
		binaryName  string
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
			projectType: "invalid",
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
			buildErr: fmt.Errorf("go build failed"),
			wantErr:  "failed to build Go project",
		},
		{
			name:     "getwd-error",
			args:     []string{"myapp"},
			getwdErr: fmt.Errorf("no cwd"),
			wantErr:  "failed to get working directory",
		},
		{
			name:       "derives-binary-from-dir-basename",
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

			var capturedOpts builder.GoBuildOptions
			if tt.buildErr != nil {
				buildGoProjectFn = func(builder.GoBuildOptions) error { return tt.buildErr }
			} else {
				buildGoProjectFn = func(opts builder.GoBuildOptions) error {
					capturedOpts = opts
					return nil
				}
			}

			err := executeGoBuild(tt.args, mkGoFlags(tt.projectDir, tt.binaryName, "", "", "", tt.projectType, false, "", "", "", ""))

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

func TestExecuteGoBuild_PassesPullPolicy(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", false, "never", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy %q, got %q", "never", capturedOpts.PullPolicy)
	}
}

func TestExecuteGoBuild_RejectsInvalidPullPolicy(t *testing.T) {
	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", false, "bogus", "", "", ""))
	if err == nil {
		t.Fatal("expected error for invalid pull policy, got nil")
	}
	if !strings.Contains(err.Error(), "invalid pull policy") {
		t.Errorf("expected 'invalid pull policy' error, got %q", err.Error())
	}
}

func TestExecuteGoBuild_CoveragePrefix(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "projects/myapp", "executable", false, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.CoveragePathPrefix != "projects/myapp" {
		t.Errorf("expected CoveragePathPrefix 'projects/myapp', got %q", capturedOpts.CoveragePathPrefix)
	}
}

func TestExecuteGoBuild_AutoInfersCoveragePathPrefix(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	// No explicit coverage prefix — should be auto-inferred from project name
	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", false, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "projects/myapp"
	if capturedOpts.CoveragePathPrefix != expected {
		t.Errorf("expected auto-inferred CoveragePathPrefix %q, got %q", expected, capturedOpts.CoveragePathPrefix)
	}
}

func TestExecuteGoBuild_ExplicitCoveragePrefixOverridesAutoInfer(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	// Explicit prefix should take precedence over auto-inference
	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "custom/prefix", "executable", false, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.CoveragePathPrefix != "custom/prefix" {
		t.Errorf("expected explicit CoveragePathPrefix 'custom/prefix', got %q", capturedOpts.CoveragePathPrefix)
	}
}

func TestExecuteGoBuild_ResolvesFromName(t *testing.T) {
	initTestDeps(t)

	var resolvedDir, resolvedBin, resolvedArt string
	resolveProjectDirFn = func(name, _ string) string {
		resolvedDir = "./projects/" + name
		return resolvedDir
	}
	resolveGoBinaryNameFn = func(name, _ string) string {
		resolvedBin = name + "-bin"
		return resolvedBin
	}
	resolveGoArtifactDirFn = func(name, _ string) string {
		resolvedArt = "./artifacts/" + name
		return resolvedArt
	}

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", false, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.ProjectDir != resolvedDir {
		t.Errorf("expected ProjectDir %q, got %q", resolvedDir, capturedOpts.ProjectDir)
	}
	if capturedOpts.BinaryName != resolvedBin {
		t.Errorf("expected BinaryName %q, got %q", resolvedBin, capturedOpts.BinaryName)
	}
	if capturedOpts.ArtifactDir != resolvedArt {
		t.Errorf("expected ArtifactDir %q, got %q", resolvedArt, capturedOpts.ArtifactDir)
	}
}

func TestBuildGoCmd_HasLocalFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("local")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --local flag")
	}
	if flag.Value.Type() != "bool" {
		t.Errorf("expected --local to be bool, got %q", flag.Value.Type())
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --local default to be 'false', got %q", flag.DefValue)
	}
}

func TestExecuteGoBuild_DefaultIsContainer(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	// local=false (default) → container build
	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", false, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !capturedOpts.IsCI {
		t.Error("expected IsCI to be true when --local is not set (container is default)")
	}
}

func TestExecuteGoBuild_LocalSkipsContainer(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	// local=true → host toolchain
	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", true, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.IsCI {
		t.Error("expected IsCI to be false when --local is set")
	}
}

func TestExecuteGoBuild_LocalOverridesCIEnv(t *testing.T) {
	t.Setenv("GOLEM_CI", "1")

	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	// local=true overrides CI env — user explicitly wants host toolchain
	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", true, "", "", "", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.IsCI {
		t.Error("expected IsCI to be false when --local is set, even with CI env vars")
	}
}

func TestBuildGoCmd_HasGoCacheDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("go-cache-dir")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --go-cache-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --go-cache-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildGoCmd_HasGoModCacheDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("go-mod-cache-dir")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --go-mod-cache-dir flag")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --go-mod-cache-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildGoCmd_GoCacheDirDefaultsFromEnv(t *testing.T) {
	t.Setenv("GOCACHE", "/tmp/test-go-cache")
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("go-cache-dir")
	if flag == nil {
		t.Fatal("--go-cache-dir flag not found")
	}
	// Flag default is empty; value is resolved lazily in PersistentPreRunE.
	if flag.DefValue != "" {
		t.Errorf("expected empty default (deferred), got %q", flag.DefValue)
	}
}

func TestBuildGoCmd_GoModCacheDirDefaultsFromEnv(t *testing.T) {
	t.Setenv("GOMODCACHE", "/tmp/test-go-mod-cache")
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("go-mod-cache-dir")
	if flag == nil {
		t.Fatal("--go-mod-cache-dir flag not found")
	}
	// Flag default is empty; value is resolved lazily in PersistentPreRunE.
	if flag.DefValue != "" {
		t.Errorf("expected empty default (deferred), got %q", flag.DefValue)
	}
}

func TestGoEnvDefault_PrefersEnvVar(t *testing.T) {
	t.Setenv("GOCACHE", "/explicit/cache")
	got := goEnvDefault("GOCACHE")
	if got != "/explicit/cache" {
		t.Errorf("expected /explicit/cache, got %q", got)
	}
}

func TestGoEnvDefault_FallsBackToGoEnv(t *testing.T) {
	t.Setenv("GOCACHE", "")
	got := goEnvDefault("GOCACHE")
	// go env GOCACHE should return a non-empty path on any system with Go installed
	if got == "" {
		t.Error("expected goEnvDefault to discover GOCACHE via 'go env', got empty string")
	}
}

func TestExecuteGoBuild_PassesGoCacheDirs(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	err := executeGoBuild([]string{"myapp"}, mkGoFlags("", "", "", "", "", "executable", false, "", "/host/cache", "/host/mod", ""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.GoCacheDir != "/host/cache" {
		t.Errorf("expected GoCacheDir %q, got %q", "/host/cache", capturedOpts.GoCacheDir)
	}
	if capturedOpts.GoModCacheDir != "/host/mod" {
		t.Errorf("expected GoModCacheDir %q, got %q", "/host/mod", capturedOpts.GoModCacheDir)
	}
}

func TestBuildGoCmd_HasEnvFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("env")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --env flag")
	}
	if flag.Value.Type() != "stringArray" {
		t.Errorf("expected --env to be stringArray, got %q", flag.Value.Type())
	}
}

// TestBuildGoCmd_PassthroughEnvAndArgsForwarded exercises the full command
// wiring: repeated --env flags and trailing "--" args parsed by cobra reach
// GoBuildOptions.ExtraEnv / ExtraArgs unmodified.
func TestBuildGoCmd_PassthroughEnvAndArgsForwarded(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{
		"go", "myapp", "--local",
		"--env", "GOFLAGS=-mod=mod",
		"--env", "CGO_ENABLED=1",
		"--", "-trimpath", "-tags=prod",
	})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantEnv := []string{"GOFLAGS=-mod=mod", "CGO_ENABLED=1"}
	if !slices.Equal(wantEnv, capturedOpts.ExtraEnv) {
		t.Errorf("ExtraEnv mismatch:\n  want %#v\n  got  %#v", wantEnv, capturedOpts.ExtraEnv)
	}
	wantArgs := []string{"-trimpath", "-tags=prod"}
	if !slices.Equal(wantArgs, capturedOpts.ExtraArgs) {
		t.Errorf("ExtraArgs mismatch:\n  want %#v\n  got  %#v", wantArgs, capturedOpts.ExtraArgs)
	}
}

// TestBuildGoCmd_NoDashLeavesExtraArgsNil asserts that omitting "--" entirely
// leaves ExtraArgs nil (not an empty non-nil slice), preserving default
// behaviour for every existing caller that never uses pass-through args.
func TestBuildGoCmd_NoDashLeavesExtraArgsNil(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{"go", "myapp", "--local"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.ExtraArgs != nil {
		t.Errorf("expected nil ExtraArgs, got %#v", capturedOpts.ExtraArgs)
	}
	if capturedOpts.ExtraEnv != nil {
		t.Errorf("expected nil ExtraEnv, got %#v", capturedOpts.ExtraEnv)
	}
}

// TestBuildGoCmd_DashWithNothingAfterIsNil covers "--" with no trailing
// tokens: ExtraArgs must be nil, not an empty non-nil slice.
func TestBuildGoCmd_DashWithNothingAfterIsNil(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{"go", "myapp", "--local", "--"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.ExtraArgs != nil {
		t.Errorf("expected nil ExtraArgs, got %#v", capturedOpts.ExtraArgs)
	}
}

// TestBuildGoCmd_RejectsTooManyPositionalBeforeDash asserts maxPositionalArgs
// wiring end-to-end: more than one positional name before "--" is rejected,
// but pass-through tokens after "--" don't count toward the limit. Uses
// Execute() because cmd.ArgsLenAtDash() is only populated by cobra's flag
// parser, not by calling cmd.Args directly with a raw slice.
func TestBuildGoCmd_RejectsTooManyPositionalBeforeDash(t *testing.T) {
	initTestDeps(t)
	buildGoProjectFn = func(builder.GoBuildOptions) error { return nil }

	root := newTestCmd()
	root.SetArgs([]string{"go", "myapp", "extra"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	if err := root.Execute(); err == nil {
		t.Error("expected error for 2 positional args before --")
	}

	root2 := newTestCmd()
	root2.SetArgs([]string{"go", "myapp", "--local", "--", "-a", "-b", "-c"})
	root2.SetOut(io.Discard)
	root2.SetErr(io.Discard)
	if err := root2.Execute(); err != nil {
		t.Errorf("expected pass-through args after -- to not count, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// --platforms flag wiring
// ---------------------------------------------------------------------------

// TestBuildGoCmd_PlatformsFlagDefault asserts the flag exists, is a comma-
// separated string slice, and defaults to the historical linux+windows pair.
func TestBuildGoCmd_PlatformsFlagDefault(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("platforms")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --platforms flag")
	}
	if flag.Value.Type() != "stringSlice" {
		t.Errorf("expected --platforms to be stringSlice, got %q", flag.Value.Type())
	}
	if want := "[linux/amd64,windows/amd64]"; flag.DefValue != want {
		t.Errorf("expected default %q, got %q", want, flag.DefValue)
	}
}

// TestBuildGoCmd_PlatformsForwarded exercises the full command wiring: the
// parsed --platforms value reaches GoBuildOptions.Platforms unmodified.
func TestBuildGoCmd_PlatformsForwarded(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "default-when-flag-omitted",
			args: []string{"go", "myapp", "--local"},
			want: []string{"linux/amd64", "windows/amd64"},
		},
		{
			name: "comma-separated",
			args: []string{"go", "myapp", "--local", "--platforms", "linux/amd64,linux/arm64"},
			want: []string{"linux/amd64", "linux/arm64"},
		},
		{
			name: "repeated-flag",
			args: []string{"go", "myapp", "--local", "--platforms", "linux/amd64", "--platforms", "darwin/arm64"},
			want: []string{"linux/amd64", "darwin/arm64"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)

			var capturedOpts builder.GoBuildOptions
			buildGoProjectFn = func(opts builder.GoBuildOptions) error {
				capturedOpts = opts
				return nil
			}

			root := newTestCmd()
			root.SetArgs(tt.args)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)

			if err := root.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(tt.want, capturedOpts.Platforms) {
				t.Errorf("Platforms mismatch:\n  want %#v\n  got  %#v", tt.want, capturedOpts.Platforms)
			}
		})
	}
}

// TestBuildGoCmd_EmptyPlatformsRejected asserts an explicitly empty
// --platforms value fails the build rather than silently falling back to the
// default platform list, and that malformed entries are rejected by the
// builder's own validation.
func TestBuildGoCmd_EmptyPlatformsRejected(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantText string
	}{
		{
			name:     "empty-value",
			args:     []string{"go", "myapp", "--local", "--platforms", ""},
			wantText: "--platforms requires at least one",
		},
		{
			name:     "separator-only-value",
			args:     []string{"go", "myapp", "--local", "--platforms", ","},
			wantText: "invalid platform",
		},
		{
			name:     "malformed-entry",
			args:     []string{"go", "myapp", "--local", "--platforms", "linux"},
			wantText: "invalid platform",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			buildGoProjectFn = builder.BuildGoProject

			root := newTestCmd()
			root.SetArgs(tt.args)
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)

			err := root.Execute()
			if err == nil {
				t.Fatalf("expected an error for args %v", tt.args)
			}
			if !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("expected error containing %q, got %q", tt.wantText, err.Error())
			}
		})
	}
}

// TestExecuteGoBuild_ForwardsPlatforms asserts executeGoBuild copies the flag
// value onto the build options.
func TestExecuteGoBuild_ForwardsPlatforms(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	flags := mkGoFlags("", "", "", "", "", "executable", false, "", "", "", "")
	flags.platforms = []string{"linux/arm64"}

	if err := executeGoBuild([]string{"myapp"}, flags); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"linux/arm64"}; !slices.Equal(want, capturedOpts.Platforms) {
		t.Errorf("Platforms mismatch:\n  want %#v\n  got  %#v", want, capturedOpts.Platforms)
	}
}

// ---------------------------------------------------------------------------
// --test-arg flag wiring
// ---------------------------------------------------------------------------

// TestBuildGoCmd_HasTestArgFlag asserts the --test-arg flag exists and is
// registered as a repeatable stringArray (NOT stringSlice, which would split
// comma-containing values like "-tags=a,b").
func TestBuildGoCmd_HasTestArgFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "go")
	flag := cmd.Flags().Lookup("test-arg")
	if flag == nil {
		t.Fatal("buildGoCmd should have a --test-arg flag")
	}
	if flag.Value.Type() != "stringArray" {
		t.Errorf("expected --test-arg to be stringArray, got %q", flag.Value.Type())
	}
}

// TestExecuteGoBuild_ForwardsTestArgs asserts executeGoBuild copies the flag
// value onto the build options unmodified.
func TestExecuteGoBuild_ForwardsTestArgs(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	flags := mkGoFlags("", "", "", "", "", "executable", false, "", "", "", "")
	flags.testArgs = []string{"-race", "-tags=a,b"}

	if err := executeGoBuild([]string{"myapp"}, flags); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"-race", "-tags=a,b"}
	if !slices.Equal(want, capturedOpts.TestArgs) {
		t.Errorf("TestArgs mismatch:\n  want %#v\n  got  %#v", want, capturedOpts.TestArgs)
	}
}

// TestExecuteGoBuild_ForwardsMountRepo asserts --mount-repo reaches the
// build options in both states.
func TestExecuteGoBuild_ForwardsMountRepo(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			initTestDeps(t)
			var captured builder.GoBuildOptions
			buildGoProjectFn = func(opts builder.GoBuildOptions) error {
				captured = opts
				return nil
			}
			flags := mkGoFlags("", "", "", "", "", "executable", false, "", "", "", "")
			flags.mountRepo = on
			if err := executeGoBuild([]string{"myapp"}, flags); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if captured.MountRepo != on {
				t.Errorf("MountRepo = %v, want %v", captured.MountRepo, on)
			}
		})
	}
}

// TestBuildGoCmd_MountRepoFlagDefaultsOff checks the flag exists and is off.
func TestBuildGoCmd_MountRepoFlagDefaultsOff(t *testing.T) {
	flag := newGoCmd().Flags().Lookup("mount-repo")
	if flag == nil || flag.DefValue != "false" {
		t.Fatalf("expected --mount-repo defaulting to false, got %v", flag)
	}
}

// TestBuildGoCmd_TestArgAndPassthroughForwarded exercises the full command
// wiring: repeated --test-arg flags reach GoBuildOptions.TestArgs in order,
// a comma-containing value survives as a single entry (proving
// StringArrayVar, not StringSliceVar, was used), and a trailing "--"
// pass-through still lands in ExtraArgs, independent of TestArgs.
func TestBuildGoCmd_TestArgAndPassthroughForwarded(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{
		"go", "myapp", "--local",
		"--test-arg", "-race",
		"--test-arg", "-tags=integration,extra",
		"--", "-trimpath",
	})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantTestArgs := []string{"-race", "-tags=integration,extra"}
	if !slices.Equal(wantTestArgs, capturedOpts.TestArgs) {
		t.Errorf("TestArgs mismatch:\n  want %#v\n  got  %#v", wantTestArgs, capturedOpts.TestArgs)
	}
	wantExtraArgs := []string{"-trimpath"}
	if !slices.Equal(wantExtraArgs, capturedOpts.ExtraArgs) {
		t.Errorf("ExtraArgs mismatch:\n  want %#v\n  got  %#v", wantExtraArgs, capturedOpts.ExtraArgs)
	}
}

// TestBuildGoCmd_NoTestArgLeavesTestArgsNil asserts that omitting --test-arg
// entirely leaves TestArgs nil, preserving default behaviour for every
// existing caller that never uses the flag.
func TestBuildGoCmd_NoTestArgLeavesTestArgsNil(t *testing.T) {
	initTestDeps(t)

	var capturedOpts builder.GoBuildOptions
	buildGoProjectFn = func(opts builder.GoBuildOptions) error {
		capturedOpts = opts
		return nil
	}

	root := newTestCmd()
	root.SetArgs([]string{"go", "myapp", "--local"})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedOpts.TestArgs != nil {
		t.Errorf("expected nil TestArgs, got %#v", capturedOpts.TestArgs)
	}
}

// TestResolveGoProjectType_BuildPackage covers this: an explicit
// --build-package pointing at cmd/<name> must be detected as an executable
// rather than falling back to the module root, which holds no package main.
func TestResolveGoProjectType_BuildPackage(t *testing.T) {
	tests := []struct {
		name         string
		projectType  string
		buildPackage string
		wantType     builder.ProjectType
		wantErr      bool
	}{
		{name: "cmd name layout detected as executable", buildPackage: "./cmd/app", wantType: builder.ProjectTypeExecutable},
		{name: "no build package inspects project root", wantType: builder.ProjectTypeLibrary},
		{name: "non-main build package is an error", buildPackage: "./internal/cli", wantErr: true},
		{name: "explicit type wins over build package", projectType: "library", buildPackage: "./internal/cli", wantType: builder.ProjectTypeLibrary},
		{name: "invalid explicit type is rejected", projectType: "plugin", buildPackage: "./cmd/app", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectDir := t.TempDir()
			writeGoFile(t, filepath.Join(projectDir, "cmd", "app", "main.go"), "package main\n\nfunc main() {}\n")
			writeGoFile(t, filepath.Join(projectDir, "internal", "cli", "cli.go"), "package cli\n")

			flags := goBuildFlags{projectType: tt.projectType, buildPackage: tt.buildPackage}
			got, err := resolveGoProjectType(flags, projectDir)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %s", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.wantType {
				t.Errorf("type = %s, want %s", got, tt.wantType)
			}
		})
	}
}

func writeGoFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
