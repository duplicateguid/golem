package builder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

func TestExtractModuleName_ValidGoMod(t *testing.T) {
	tmp := t.TempDir()
	goMod := filepath.Join(tmp, "go.mod")
	if err := os.WriteFile(goMod, []byte("module github.com/example/myproject\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	got := extractModuleName(tmp, "fallback")
	expected := "github.com/example/myproject"
	if got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

func TestExtractModuleName_MissingGoMod(t *testing.T) {
	tmp := t.TempDir()
	got := extractModuleName(tmp, "fallback-name")
	if got != "fallback-name" {
		t.Errorf("expected fallback 'fallback-name', got %q", got)
	}
}

func TestExtractModuleName_EmptyGoMod(t *testing.T) {
	tmp := t.TempDir()
	goMod := filepath.Join(tmp, "go.mod")
	if err := os.WriteFile(goMod, []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	got := extractModuleName(tmp, "fallback")
	if got != "fallback" {
		t.Errorf("expected fallback 'fallback', got %q", got)
	}
}

func TestBuildGoLdflags_AllFields(t *testing.T) {
	got := buildGoLdflags("github.com/example/app", "1.2.3", "abc123", "2026-01-01")
	expected := "-X github.com/example/app/cmd.Version=1.2.3 -X github.com/example/app/cmd.GitCommit=abc123 -X github.com/example/app/cmd.BuildDate=2026-01-01"
	if got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

func TestBuildGoLdflags_EmptyFields(t *testing.T) {
	got := buildGoLdflags("github.com/example/app", "", "", "")
	if got != "" {
		t.Errorf("expected empty string for no flags, got %q", got)
	}
}

func TestBuildGoLdflags_PartialFields(t *testing.T) {
	got := buildGoLdflags("github.com/example/app", "1.0.0", "", "")
	expected := "-X github.com/example/app/cmd.Version=1.0.0"
	if got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

func TestGoBuildOptions_ResolveDefaults(t *testing.T) {
	opts := GoBuildOptions{
		ProjectDir: "/some/project",
		BinaryName: "myapp",
	}
	opts.resolveGoDefaults()

	expectedArtifact := filepath.Join("artifacts", "projects", "myapp")
	if opts.ArtifactDir != expectedArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", expectedArtifact, opts.ArtifactDir)
	}
	if opts.BuildImage != DefaultGoBuildImage {
		t.Errorf("expected BuildImage %q, got %q", DefaultGoBuildImage, opts.BuildImage)
	}
}

func TestGoBuildOptions_ResolveDefaults_CustomPullRegistry(t *testing.T) {
	setPullRegistry(t, testPullRegistry)

	opts := GoBuildOptions{ProjectDir: "/some/project", BinaryName: "myapp"}
	opts.resolveGoDefaults()

	want := testPullRegistry + "/duplicateguid/golem/build-go:1-latest"
	if opts.BuildImage != want {
		t.Errorf("expected BuildImage %q, got %q", want, opts.BuildImage)
	}
}

func TestGoBuildOptions_PreservesExplicitValues(t *testing.T) {
	opts := GoBuildOptions{
		ProjectDir:  "/some/project",
		BinaryName:  "myapp",
		ArtifactDir: "/custom/artifacts",
		BuildImage:  "custom-image:v1",
	}
	opts.resolveGoDefaults()

	if opts.ArtifactDir != "/custom/artifacts" {
		t.Errorf("expected ArtifactDir to remain '/custom/artifacts', got %q", opts.ArtifactDir)
	}
	if opts.BuildImage != "custom-image:v1" {
		t.Errorf("expected BuildImage to remain 'custom-image:v1', got %q", opts.BuildImage)
	}
}

func TestGoBuildOptions_PullPolicyDefaultsToAlways(t *testing.T) {
	opts := GoBuildOptions{ProjectDir: "/some/project", BinaryName: "myapp"}
	opts.resolveGoDefaults()

	if opts.PullPolicy != DefaultPullPolicy {
		t.Errorf("expected PullPolicy %q, got %q", DefaultPullPolicy, opts.PullPolicy)
	}
}

func TestGoBuildOptions_PreservesExplicitPullPolicy(t *testing.T) {
	opts := GoBuildOptions{ProjectDir: "/some/project", BinaryName: "myapp", PullPolicy: "never"}
	opts.resolveGoDefaults()

	if opts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy %q, got %q", "never", opts.PullPolicy)
	}
}

func TestGoBuildOptions_BuildPackageDefaultsToDot(t *testing.T) {
	opts := GoBuildOptions{ProjectDir: "/some/project", BinaryName: "myapp"}
	opts.resolveGoDefaults()

	if opts.BuildPackage != "." {
		t.Errorf("expected BuildPackage %q, got %q", ".", opts.BuildPackage)
	}
}

func TestGoBuildOptions_PreservesExplicitBuildPackage(t *testing.T) {
	opts := GoBuildOptions{ProjectDir: "/some/project", BinaryName: "myapp", BuildPackage: "./cmd"}
	opts.resolveGoDefaults()

	if opts.BuildPackage != "./cmd" {
		t.Errorf("expected BuildPackage %q, got %q", "./cmd", opts.BuildPackage)
	}
}

func TestBuildGoProject_CIPullPolicyInDockerArgs(t *testing.T) {
	tests := []struct {
		name       string
		pullPolicy string
	}{
		{name: "default-pull-policy", pullPolicy: ""},
		{name: "explicit-never", pullPolicy: "never"},
		{name: "explicit-missing", pullPolicy: "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     "testapp",
				ArtifactDir:    filepath.Join(tmp, "artifacts"),
				IsCI:           true,
				SkipValidation: true,
				Semver:         "1.0.0",
				PullPolicy:     tt.pullPolicy,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			expectedPolicy := tt.pullPolicy
			if expectedPolicy == "" {
				expectedPolicy = DefaultPullPolicy
			}

			// Verify --pull <policy> appears in the docker args for the linux build
			if len(fake.Args) == 0 {
				t.Fatal("expected at least one command invocation")
			}
			args := fake.Args[0]
			found := false
			for i, arg := range args {
				if arg == "--pull" && i+1 < len(args) && args[i+1] == expectedPolicy {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected docker args to contain --pull %s, got %v", expectedPolicy, args)
			}
		})
	}
}

func TestGoBuildOptions_DerivesBinaryNameFromProjectDir(t *testing.T) {
	opts := GoBuildOptions{
		ProjectDir: "/some/project/myapp",
	}
	opts.resolveGoDefaults()

	if opts.BinaryName != "myapp" {
		t.Errorf("expected BinaryName 'myapp', got %q", opts.BinaryName)
	}
	expectedArtifact := filepath.Join("artifacts", "projects", "myapp")
	if opts.ArtifactDir != expectedArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", expectedArtifact, opts.ArtifactDir)
	}
}

func TestGoBuildOptions_EmptyProjectDirAndBinaryName(t *testing.T) {
	opts := GoBuildOptions{}
	opts.resolveGoDefaults()

	if opts.BinaryName != "" {
		t.Errorf("expected BinaryName to remain empty, got %q", opts.BinaryName)
	}
	if opts.ArtifactDir != "" {
		t.Errorf("expected ArtifactDir to remain empty, got %q", opts.ArtifactDir)
	}
}

func TestGoBuildOptions_DotProjectDir(t *testing.T) {
	opts := GoBuildOptions{
		ProjectDir: ".",
	}
	opts.resolveGoDefaults()

	// filepath.Abs(".") gives the current working directory; Base gives its name
	abs, _ := filepath.Abs(".")
	expected := filepath.Base(abs)
	if opts.BinaryName != expected {
		t.Errorf("expected BinaryName %q from Abs(\".\"), got %q", expected, opts.BinaryName)
	}
	if opts.BinaryName == "." {
		t.Error("BinaryName should not be '.' — filepath.Abs should resolve it")
	}
}

func TestBuildGoProject_MissingGoMod(t *testing.T) {
	tmp := t.TempDir()
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir: tmp,
		BinaryName: "test",
		Semver:     "0.0.1",
	})

	if err == nil {
		t.Fatal("expected error for missing go.mod")
	}

	if len(fake.Commands) != 0 {
		t.Errorf("expected no commands to be run, got %v", fake.Commands)
	}
}

func TestBuildGoProject_LocalBuild(t *testing.T) {
	tmp := t.TempDir()
	// Create go.mod
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           false,
		SkipValidation: true,
		Semver:         "1.0.0",
		GitCommit:      "abc123",
		BuildDate:      "2026-01-01",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should have 2 commands: linux build + windows build (tests skipped)
	if len(fake.Commands) != 2 {
		t.Fatalf("expected 2 commands (linux + windows), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "go build linux/amd64 testapp" {
		t.Errorf("expected first command to be linux build, got %q", fake.Commands[0])
	}
	if fake.Commands[1] != "go build windows/amd64 testapp" {
		t.Errorf("expected second command to be windows build, got %q", fake.Commands[1])
	}
}

func TestBuildGoProject_LocalBuildVerboseAddsVFlag(t *testing.T) {
	origVerbose := taskrunner.IsVerbose()
	t.Cleanup(func() { taskrunner.SetVerbose(origVerbose) })
	taskrunner.SetVerbose(true)

	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           false,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Args) == 0 {
		t.Fatal("expected captured go build args")
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, "go build -v ") && !strings.HasSuffix(joined, "go build -v") && !strings.Contains(joined, " -v -ldflags ") {
		t.Fatalf("expected go build args to include -v, got: %s", joined)
	}
}

func TestBuildGoProject_LocalBuildWithTests(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           false,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should have 3 commands: linux build + windows build + test
	if len(fake.Commands) != 3 {
		t.Fatalf("expected 3 commands (linux + windows + test), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[2] != "go test" {
		t.Errorf("expected third command to be test, got %q", fake.Commands[2])
	}

	// Verify test command includes -coverprofile flag
	testArgs := fake.Args[2]
	var hasCoverprofile bool
	for _, arg := range testArgs {
		if strings.HasPrefix(arg, "-coverprofile=") {
			hasCoverprofile = true
			break
		}
	}
	if !hasCoverprofile {
		t.Errorf("expected test command to include -coverprofile flag, got args: %v", testArgs)
	}

	// Verify test-results directory was created
	testResultsDir := filepath.Join(tmp, "artifacts", "test-results")
	if _, err := os.Stat(testResultsDir); err != nil {
		t.Errorf("expected test-results dir to be created: %v", err)
	}
}

func TestBuildGoProject_CIBuild(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// CI mode: 2 docker commands (linux + windows), no local test (IsCI skips tests)
	if len(fake.Commands) != 2 {
		t.Fatalf("expected 2 commands in CI, got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "go build linux/amd64 testapp (docker)" {
		t.Errorf("expected first command to be docker linux build, got %q", fake.Commands[0])
	}
	if fake.Commands[1] != "go build windows/amd64 testapp (docker)" {
		t.Errorf("expected second command to be docker windows build, got %q", fake.Commands[1])
	}
}

func TestBuildGoProject_CIBuildDirPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission test not applicable on Windows")
	}

	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The build directory should be world-writable (0777) so Docker
	// containers running as a different UID can write build artifacts.
	buildDir := filepath.Join(tmp, "artifacts")
	info, err := os.Stat(buildDir)
	if err != nil {
		t.Fatalf("expected build dir to exist: %v", err)
	}
	perm := info.Mode().Perm()
	if perm != 0777 {
		t.Errorf("expected build dir permissions 0777, got %04o", perm)
	}

	// The test-results subdirectory should also exist and be world-writable
	// so the Docker image can write coverage.out.
	testResultsDir := filepath.Join(buildDir, "test-results")
	info, err = os.Stat(testResultsDir)
	if err != nil {
		t.Fatalf("expected test-results dir to exist: %v", err)
	}
	perm = info.Mode().Perm()
	if perm != 0777 {
		t.Errorf("expected test-results dir permissions 0777, got %04o", perm)
	}
}

func TestBuildGoProject_CIRelocatedDirPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission test not applicable on Windows")
	}

	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "project")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	ciArtifacts := filepath.Join(projectDir, "artifacts")
	finalArtifacts := filepath.Join(tmp, "final-artifacts")

	fakeRunnerForFiles := func() (*fakeRunner, func()) {
		fake, cleanup := installFakeRunner(nil)
		runner := &fileCreatingRunner{
			fakeRunner: fake,
			files: map[string]string{
				filepath.Join(ciArtifacts, "testapp"):     "linux-binary",
				filepath.Join(ciArtifacts, "testapp.exe"): "windows-binary",
			},
		}
		Runner = runner
		return fake, cleanup
	}

	_, cleanup := fakeRunnerForFiles()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     projectDir,
		BinaryName:     "testapp",
		ArtifactDir:    finalArtifacts,
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The final artifact directory should be world-writable (0777) in CI.
	info, err := os.Stat(finalArtifacts)
	if err != nil {
		t.Fatalf("expected final artifacts dir to exist: %v", err)
	}
	perm := info.Mode().Perm()
	if perm != 0777 {
		t.Errorf("expected final artifact dir permissions 0777, got %04o", perm)
	}
}

func TestBuildGoProject_LocalBuildDirNotWorldWritable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission test not applicable on Windows")
	}

	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           false,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Local builds should NOT be world-writable.
	buildDir := filepath.Join(tmp, "artifacts")
	info, err := os.Stat(buildDir)
	if err != nil {
		t.Fatalf("expected build dir to exist: %v", err)
	}
	perm := info.Mode().Perm()
	if perm&0002 != 0 {
		t.Errorf("local build dir should not be world-writable, got %04o", perm)
	}
}

// TestBuildGoProject_CleansArtifactDir exercises --artifact-dir as a directory
// distinct from the project's own build dir. Its previous fixture set
// ArtifactDir to <ProjectDir>/artifacts, which is exactly the build dir, so
// needsRelocate was false, relocateToFinalDir never ran, and the cleaning it
// observed was prepareBuildDir wiping the build directory. The assertion could
// not fail when the flag's behaviour was wrong, because the flag was never
// exercised.
func TestBuildGoProject_CleansArtifactDir(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "project")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(tmp, "out")
	if artifactDir == filepath.Join(projectDir, "artifacts") {
		t.Fatal("fixture does not exercise --artifact-dir: it names the build directory")
	}
	if err := os.MkdirAll(artifactDir, 0755); err != nil {
		t.Fatal(err)
	}

	// A binary this project recorded in a previous build, for a platform the
	// build below does not produce.
	staleFile := filepath.Join(artifactDir, "testapp.exe")
	if err := os.WriteFile(staleFile, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeArtifactManifest(artifactDir, []string{"testapp", "testapp.exe"}); err != nil {
		t.Fatal(err)
	}
	// Content golem did not produce, which must survive the same run.
	unownedFile := filepath.Join(artifactDir, "important.txt")
	if err := os.WriteFile(unownedFile, []byte("irreplaceable"), 0644); err != nil {
		t.Fatal(err)
	}

	buildDir := filepath.Join(projectDir, "artifacts")
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files:      map[string]string{filepath.Join(buildDir, "testapp"): "new"},
	}
	origRunner := Runner
	Runner = runner
	defer func() { Runner = origRunner }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     projectDir,
		BinaryName:     "testapp",
		ArtifactDir:    artifactDir,
		Platforms:      []string{"linux/amd64"},
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Error("the recorded stale binary survived, want it removed")
	}
	if _, err := os.Stat(unownedFile); err != nil {
		t.Errorf("content golem did not produce was destroyed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(artifactDir, "testapp")); err != nil {
		t.Errorf("the current build's output is missing: %v", err)
	}
	if _, err := os.Stat(artifactDir); err != nil {
		t.Errorf("expected artifact dir to exist, got error: %v", err)
	}
}

func TestBuildGoProject_CIRelocatesArtifacts(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "project")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Simulate a CI build that outputs to projectDir/artifacts/
	ciArtifacts := filepath.Join(projectDir, "artifacts")
	finalArtifacts := filepath.Join(tmp, "final-artifacts")

	// The fake runner simulates Docker placing files in projectDir/artifacts/
	fakeRunnerThatCreatesFiles := func() (*fakeRunner, func()) {
		fake, cleanup := installFakeRunner(nil)
		origRunCmd := fake.Err
		_ = origRunCmd
		// We override the runner to also create files when "docker" commands are run
		runner := &fileCreatingRunner{
			fakeRunner: fake,
			files: map[string]string{
				filepath.Join(ciArtifacts, "testapp"):     "linux-binary",
				filepath.Join(ciArtifacts, "testapp.exe"): "windows-binary",
			},
		}
		Runner = runner
		return fake, cleanup
	}

	_, cleanup := fakeRunnerThatCreatesFiles()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     projectDir,
		BinaryName:     "testapp",
		ArtifactDir:    finalArtifacts,
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify files were relocated to finalArtifacts
	for _, name := range []string{"testapp", "testapp.exe"} {
		path := filepath.Join(finalArtifacts, name)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected %s in final artifacts dir, got error: %v", name, err)
		}
	}

	// Source dir should be cleaned up
	if _, err := os.Stat(ciArtifacts); !os.IsNotExist(err) {
		t.Errorf("expected CI artifacts dir to be removed after relocation")
	}
}

func TestRewriteCoveragePaths(t *testing.T) {
	tests := []struct {
		name            string
		moduleName      string
		coveragePrefix  string
		coverageContent string
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:            "bare module name",
			moduleName:      "golem",
			coveragePrefix:  "projects/golem",
			coverageContent: "mode: set\ngolem/cmd/root.go:10.1,12.2 1 1\ngolem/internal/builder/golang.go:5.1,8.3 1 0\nother/pkg/file.go:1.1,2.2 1 1\n",
			wantContains:    []string{"projects/golem/cmd/root.go", "projects/golem/internal/builder/golang.go", "other/pkg/file.go", "mode: set"},
			wantNotContains: []string{"\ngolem/"},
		},
		{
			name:            "domain-qualified module name",
			moduleName:      "github.com/org/app",
			coveragePrefix:  "projects/app",
			coverageContent: "mode: set\ngithub.com/org/app/cmd/root.go:10.1,12.2 1 1\ngithub.com/org/app/pkg/util.go:5.1,8.3 1 0\nother/pkg/file.go:1.1,2.2 1 1\n",
			wantContains:    []string{"projects/app/cmd/root.go", "projects/app/pkg/util.go", "other/pkg/file.go", "mode: set"},
			wantNotContains: []string{"\ngithub.com/org/app/"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			testResultsDir := filepath.Join(tmp, "test-results")
			if err := os.MkdirAll(testResultsDir, 0755); err != nil {
				t.Fatal(err)
			}
			coveragePath := filepath.Join(testResultsDir, "coverage.out")
			if err := os.WriteFile(coveragePath, []byte(tt.coverageContent), 0644); err != nil {
				t.Fatal(err)
			}

			err := rewriteCoveragePaths(tmp, tt.moduleName, tt.coveragePrefix)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			data, err := os.ReadFile(coveragePath)
			if err != nil {
				t.Fatal(err)
			}
			result := string(data)

			for _, want := range tt.wantContains {
				if !strings.Contains(result, want) {
					t.Errorf("expected result to contain %q, got:\n%s", want, result)
				}
			}
			for _, notWant := range tt.wantNotContains {
				if strings.Contains(result, notWant) {
					t.Errorf("expected result NOT to contain %q, got:\n%s", notWant, result)
				}
			}
		})
	}
}

func TestRewriteCoveragePaths_NoCoverageFile(t *testing.T) {
	tmp := t.TempDir()
	// No coverage file exists — should be a no-op, not an error
	err := rewriteCoveragePaths(tmp, "golem", "projects/golem")
	if err != nil {
		t.Errorf("expected no error for missing coverage file, got: %v", err)
	}
}

// --- Library build path tests ---

func TestBuildGoProject_LibraryLocalBuild(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(t.TempDir(), "lib-artifacts")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ArtifactDir:    artifactDir,
		ProjectType:    ProjectTypeLibrary,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Library local: go vet + go test, no build commands
	if len(fake.Commands) != 2 {
		t.Fatalf("expected 2 commands (vet + test), got %d: %v", len(fake.Commands), fake.Commands)
	}
	if fake.Commands[0] != "go vet" {
		t.Errorf("expected first command to be go vet, got %q", fake.Commands[0])
	}
	if fake.Commands[1] != "go test" {
		t.Errorf("expected second command to be go test, got %q", fake.Commands[1])
	}

	// Verify test command includes -coverprofile flag
	testArgs := fake.Args[1]
	var hasCoverprofile bool
	for _, arg := range testArgs {
		if strings.HasPrefix(arg, "-coverprofile=") {
			hasCoverprofile = true
			break
		}
	}
	if !hasCoverprofile {
		t.Errorf("expected test command to include -coverprofile flag, got args: %v", testArgs)
	}

	// Verify test-results directory was created in artifact dir
	testResultsDir := filepath.Join(artifactDir, "test-results")
	if _, err := os.Stat(testResultsDir); err != nil {
		t.Errorf("expected test-results dir to be created in artifact dir: %v", err)
	}
}

func TestBuildGoProject_LibrarySkipValidation(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ProjectType:    ProjectTypeLibrary,
		SkipValidation: true,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Library + skip-validation: only go vet
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (vet only), got %d: %v", len(fake.Commands), fake.Commands)
	}
	if fake.Commands[0] != "go vet" {
		t.Errorf("expected go vet, got %q", fake.Commands[0])
	}
}

func TestBuildGoProject_LibraryCIBuild(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		ProjectType:    ProjectTypeLibrary,
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// CI library: single docker test command
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (docker test), got %d: %v", len(fake.Commands), fake.Commands)
	}
	if fake.Commands[0] != "go test mylib (docker)" {
		t.Errorf("expected docker test command, got %q", fake.Commands[0])
	}
}

func TestBuildGoProject_LibraryCISkipValidation(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ProjectType:    ProjectTypeLibrary,
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// CI library + skip-validation: nothing runs
	if len(fake.Commands) != 0 {
		t.Fatalf("expected 0 commands, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestBuildGoProject_ExecutableDefaultBehavior(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		ProjectType:    ProjectTypeExecutable,
		IsCI:           false,
		SkipValidation: true,
		Semver:         "1.0.0",
		GitCommit:      "abc123",
		BuildDate:      "2026-01-01",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Same as existing behavior: linux + windows builds, tests skipped
	if len(fake.Commands) != 2 {
		t.Fatalf("expected 2 commands (linux + windows), got %d: %v", len(fake.Commands), fake.Commands)
	}
	if fake.Commands[0] != "go build linux/amd64 testapp" {
		t.Errorf("expected linux build, got %q", fake.Commands[0])
	}
	if fake.Commands[1] != "go build windows/amd64 testapp" {
		t.Errorf("expected windows build, got %q", fake.Commands[1])
	}
}

func TestBuildGoProject_BuildPackageCustomPath(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		ProjectType:    ProjectTypeExecutable,
		IsCI:           false,
		SkipValidation: true,
		BuildPackage:   "./cmd",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(fake.Args))
	}
	// Verify the build package is passed as the last arg to go build
	linuxArgs := fake.Args[0]
	lastArg := linuxArgs[len(linuxArgs)-1]
	if lastArg != "./cmd" {
		t.Errorf("expected linux build to use './cmd', got %q (full args: %v)", lastArg, linuxArgs)
	}
	windowsArgs := fake.Args[1]
	lastArg = windowsArgs[len(windowsArgs)-1]
	if lastArg != "./cmd" {
		t.Errorf("expected windows build to use './cmd', got %q (full args: %v)", lastArg, windowsArgs)
	}
}

func TestBuildGoProject_BuildPackageDefaultDot(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		ProjectType:    ProjectTypeExecutable,
		IsCI:           false,
		SkipValidation: true,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(fake.Args))
	}
	// Default should be "."
	linuxArgs := fake.Args[0]
	lastArg := linuxArgs[len(linuxArgs)-1]
	if lastArg != "." {
		t.Errorf("expected linux build to use '.', got %q", lastArg)
	}
}

// --- Additional coverage tests ---

func TestBuildGoProject_LocalBuildLinuxFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(errors.New("compile error"))
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		SkipValidation: true,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from linux build failure")
	}
	if !strings.Contains(err.Error(), "building linux-amd64") {
		t.Errorf("expected error to contain 'building linux-amd64', got %q", err.Error())
	}
}

func TestBuildGoLdflags_CommitAndDateNoVersion(t *testing.T) {
	got := buildGoLdflags("github.com/example/app", "", "abc123", "2026-01-01")
	if !strings.Contains(got, "GitCommit=abc123") {
		t.Errorf("expected GitCommit flag, got %q", got)
	}
	if !strings.Contains(got, "BuildDate=2026-01-01") {
		t.Errorf("expected BuildDate flag, got %q", got)
	}
	if strings.Contains(got, "Version=") {
		t.Errorf("expected no Version flag when version is empty, got %q", got)
	}
}

func TestExtractModuleName_MalformedFirstLine(t *testing.T) {
	tmp := t.TempDir()
	goMod := filepath.Join(tmp, "go.mod")
	if err := os.WriteFile(goMod, []byte("not-a-module-line\n"), 0644); err != nil {
		t.Fatal(err)
	}

	got := extractModuleName(tmp, "fallback")
	if got != "fallback" {
		t.Errorf("expected fallback for malformed go.mod first line, got %q", got)
	}
}

func TestBuildGoProject_LibraryLocalVetFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(errors.New("vet found issues"))
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ProjectType:    ProjectTypeLibrary,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from go vet failure")
	}
	if !strings.Contains(err.Error(), "go vet failed") {
		t.Errorf("expected 'go vet failed' in error, got %q", err.Error())
	}
}

func TestRewriteCoveragePaths_NoMatchingPrefix(t *testing.T) {
	tmp := t.TempDir()
	testResultsDir := filepath.Join(tmp, "test-results")
	if err := os.MkdirAll(testResultsDir, 0755); err != nil {
		t.Fatal(err)
	}

	coverageContent := "mode: set\nother/pkg/file.go:1.1,2.2 1 1\nanother/pkg/file.go:3.3,4.4 1 0\n"
	coveragePath := filepath.Join(testResultsDir, "coverage.out")
	if err := os.WriteFile(coveragePath, []byte(coverageContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Pass the module name directly (no matching prefix in coverage content).
	err := rewriteCoveragePaths(tmp, "myproject", "projects/myproject")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(coveragePath)
	if err != nil {
		t.Fatal(err)
	}

	// No lines match "myproject/" prefix, so content should be unchanged
	if string(data) != coverageContent {
		t.Errorf("expected content unchanged when no prefix matches, got:\n%s", string(data))
	}
}

func TestRewriteCoveragePaths_ReadOnlyFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}

	tmp := t.TempDir()
	testResultsDir := filepath.Join(tmp, "test-results")
	// Parent directory must be writable (simulates CI 0777 dirs)
	if err := os.MkdirAll(testResultsDir, 0777); err != nil {
		t.Fatal(err)
	}

	coverageContent := "mode: set\nmyapp/main.go:12.13,14.16 2 0\nmyapp/setup.go:13.65,21.39 6 1\n"
	coveragePath := filepath.Join(testResultsDir, "coverage.out")
	if err := os.WriteFile(coveragePath, []byte(coverageContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Make file read-only to simulate container-owned file (UID 65532, 0644)
	// where the host user has read but not write permission.
	if err := os.Chmod(coveragePath, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(coveragePath, 0644) })

	err := rewriteCoveragePaths(tmp, "myapp", "projects/myapp")
	if err != nil {
		t.Fatalf("expected rewrite to succeed on read-only file, got: %v", err)
	}

	data, err := os.ReadFile(coveragePath)
	if err != nil {
		t.Fatal(err)
	}

	result := string(data)
	if !strings.Contains(result, "projects/myapp/main.go") {
		t.Errorf("expected rewritten path projects/myapp/main.go, got:\n%s", result)
	}
	if !strings.Contains(result, "projects/myapp/setup.go") {
		t.Errorf("expected rewritten path projects/myapp/setup.go, got:\n%s", result)
	}
	if strings.Contains(result, "\nmyapp/") {
		t.Errorf("expected no unrewritten myapp/ paths, got:\n%s", result)
	}
}

// ── copyPath tests ─────────────────────────────────────────────────────────

func TestCopyPath(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, src string) string // returns the path to copy
		check func(t *testing.T, dst string)
	}{
		{
			name: "single file",
			setup: func(t *testing.T, src string) string {
				t.Helper()
				p := filepath.Join(src, "file.txt")
				if err := os.WriteFile(p, []byte("content"), 0644); err != nil {
					t.Fatal(err)
				}
				return p
			},
			check: func(t *testing.T, dst string) {
				t.Helper()
				data, err := os.ReadFile(dst)
				if err != nil {
					t.Fatalf("file not copied: %v", err)
				}
				if string(data) != "content" {
					t.Errorf("expected 'content', got %q", string(data))
				}
			},
		},
		{
			name: "directory with files",
			setup: func(t *testing.T, src string) string {
				t.Helper()
				dir := filepath.Join(src, "mydir")
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("aaa"), 0644); err != nil {
					t.Fatal(err)
				}
				sub := filepath.Join(dir, "sub")
				if err := os.MkdirAll(sub, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(sub, "b.txt"), []byte("bbb"), 0644); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			check: func(t *testing.T, dst string) {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(dst, "a.txt"))
				if err != nil {
					t.Fatalf("a.txt not copied: %v", err)
				}
				if string(data) != "aaa" {
					t.Errorf("expected 'aaa', got %q", string(data))
				}
				data, err = os.ReadFile(filepath.Join(dst, "sub", "b.txt"))
				if err != nil {
					t.Fatalf("sub/b.txt not copied: %v", err)
				}
				if string(data) != "bbb" {
					t.Errorf("expected 'bbb', got %q", string(data))
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := t.TempDir()
			srcPath := tt.setup(t, src)

			dst := filepath.Join(t.TempDir(), "dest")
			if err := copyPath(srcPath, dst); err != nil {
				t.Fatalf("copyPath failed: %v", err)
			}

			tt.check(t, dst)
		})
	}
}

func TestCopyPath_NonexistentSource(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "dest")
	err := copyPath("/nonexistent/source/file.txt", dst)
	if err == nil {
		t.Fatal("expected error for non-existent source, got nil")
	}
}

// ── relocateArtifacts cross-filesystem fallback test ───────────────────────

func TestRelocateArtifacts_CopyFallback(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(srcDir, "binary"), []byte("exe"), 0644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(srcDir, "subdir")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "lib.so"), []byte("lib"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := relocateArtifacts(srcDir, dstDir); err != nil {
		t.Fatalf("relocateArtifacts failed: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dstDir, "binary"))
	if err != nil {
		t.Fatalf("binary not relocated: %v", err)
	}
	if string(data) != "exe" {
		t.Errorf("expected 'exe', got %q", string(data))
	}

	data, err = os.ReadFile(filepath.Join(dstDir, "subdir", "lib.so"))
	if err != nil {
		t.Fatalf("subdir/lib.so not relocated: %v", err)
	}
	if string(data) != "lib" {
		t.Errorf("expected 'lib', got %q", string(data))
	}
}

// ── Additional coverage: Windows build failure ─────────────────────────────

func TestBuildGoProject_WindowsBuildFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	callCount := 0
	fake := &fakeRunner{}
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: fake,
		failAfter:  1,
		err:        errors.New("windows compile error"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		SkipValidation: true,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from windows build failure")
	}
	if !strings.Contains(err.Error(), "building windows-amd64") {
		t.Errorf("expected 'building windows-amd64' in error, got %q", err.Error())
	}
}

// ── Additional coverage: test failure path ─────────────────────────────────

func TestBuildGoProject_TestFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	callCount := 0
	fake := &fakeRunner{}
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: fake,
		failAfter:  2, // linux+windows succeed, tests fail
		err:        errors.New("test failure"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from test failure")
	}
	if !strings.Contains(err.Error(), "tests failed") {
		t.Errorf("expected 'tests failed' in error, got %q", err.Error())
	}
}

// ── Additional coverage: executable build with coverage rewrite ────────────

func TestBuildGoProject_CoverageRewrite(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "myproject")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module myproject\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(tmp, "final-artifacts")
	buildDir := filepath.Join(projectDir, "artifacts")

	// Create a runner that simulates building and producing coverage output
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(buildDir, "testapp"):                      "binary",
			filepath.Join(buildDir, "test-results", "coverage.out"): "mode: set\nmyproject/main.go:1.1,2.2 1 1\n",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:         projectDir,
		BinaryName:         "testapp",
		ArtifactDir:        artifactDir,
		SkipValidation:     true,
		Semver:             "1.0.0",
		CoveragePathPrefix: "projects/myproject",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify coverage was rewritten
	data, err := os.ReadFile(filepath.Join(artifactDir, "test-results", "coverage.out"))
	if err != nil {
		t.Fatalf("coverage.out not found: %v", err)
	}
	if !strings.Contains(string(data), "projects/myproject/main.go") {
		t.Errorf("expected rewritten coverage path, got: %s", string(data))
	}
}

// ── Additional coverage: library CI with coverage rewrite ──────────────────

// ── CI executable build with coverage rewrite ─────────────────────────────
// Simulates real Docker CI behaviour where the Linux "test" command generates
// coverage but the subsequent Windows "build" command does NOT.

func TestBuildGoProject_CIExecutableCoverageRewrite(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "myproject")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module myproject\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(tmp, "final-artifacts")
	buildDir := filepath.Join(projectDir, "artifacts")

	// Selective runner: create coverage only during the first RunCmd call
	// (Linux Docker "test"), not the second (Windows Docker "build").
	callCount := 0
	runner := &selectiveFileCreatingRunner{
		fakeRunner: &fakeRunner{},
		callFiles: map[int]map[string]string{
			0: {
				filepath.Join(buildDir, "myproject"):                    "linux-binary",
				filepath.Join(buildDir, "test-results", "coverage.out"): "mode: set\nmyproject/main.go:1.1,2.2 1 1\nmyproject/util.go:5.1,8.3 1 0\n",
			},
			1: {
				filepath.Join(buildDir, "myproject.exe"): "windows-binary",
			},
		},
		count: &callCount,
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:         projectDir,
		BinaryName:         "myproject",
		ArtifactDir:        artifactDir,
		IsCI:               true,
		SkipValidation:     false,
		Semver:             "1.0.0",
		CoveragePathPrefix: "projects/myproject",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify coverage was rewritten in the final artifact dir
	data, err := os.ReadFile(filepath.Join(artifactDir, "test-results", "coverage.out"))
	if err != nil {
		t.Fatalf("coverage.out not found in final artifact dir: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "projects/myproject/main.go") {
		t.Errorf("expected rewritten main.go path, got: %s", content)
	}
	if !strings.Contains(content, "projects/myproject/util.go") {
		t.Errorf("expected rewritten util.go path, got: %s", content)
	}
	if strings.Contains(content, "\nmyproject/") {
		t.Errorf("expected all myproject/ prefixes to be rewritten, got: %s", content)
	}
}

func TestBuildGoProject_LibraryCICoverageRewrite(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "mylib")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(t.TempDir(), "final-artifacts")

	// Docker writes coverage into the project-local artifacts dir, not the
	// final artifact dir. buildGoLibrary copies it to the final location.
	buildDir := filepath.Join(projectDir, "artifacts")
	covDir := filepath.Join(buildDir, "test-results")

	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(covDir, "coverage.out"): "mode: set\nmylib/pkg.go:1.1,2.2 1 1\n",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:         projectDir,
		BinaryName:         "mylib",
		ArtifactDir:        artifactDir,
		ProjectType:        ProjectTypeLibrary,
		IsCI:               true,
		SkipValidation:     false,
		Semver:             "1.0.0",
		CoveragePathPrefix: "projects/mylib",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify coverage was copied to the final artifact dir and paths were rewritten
	data, err := os.ReadFile(filepath.Join(artifactDir, "test-results", "coverage.out"))
	if err != nil {
		t.Fatalf("coverage.out not found in final artifact dir: %v", err)
	}
	if !strings.Contains(string(data), "projects/mylib/pkg.go") {
		t.Errorf("expected rewritten coverage path, got: %s", string(data))
	}
}

// ── Additional coverage: library local build with coverage rewrite ─────────

func TestBuildGoProject_LibraryLocalCoverageRewrite(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "mylib")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(t.TempDir(), "lib-artifacts")

	// Simulate tests producing coverage output in the artifact dir
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(artifactDir, "test-results", "coverage.out"): "mode: set\nmylib/pkg.go:1.1,2.2 1 1\n",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:         projectDir,
		BinaryName:         "mylib",
		ArtifactDir:        artifactDir,
		ProjectType:        ProjectTypeLibrary,
		SkipValidation:     false,
		Semver:             "1.0.0",
		CoveragePathPrefix: "projects/mylib",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify coverage paths were rewritten in the artifact dir
	data, err := os.ReadFile(filepath.Join(artifactDir, "test-results", "coverage.out"))
	if err != nil {
		t.Fatalf("coverage.out not found: %v", err)
	}
	if !strings.Contains(string(data), "projects/mylib/pkg.go") {
		t.Errorf("expected rewritten coverage path, got: %s", string(data))
	}
}

// ── Additional coverage: library local test failure ────────────────────────

func TestBuildGoProject_LibraryLocalTestFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	callCount := 0
	fake := &fakeRunner{}
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: fake,
		failAfter:  1, // vet succeeds, test fails
		err:        errors.New("test failure"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ArtifactDir:    filepath.Join(t.TempDir(), "lib-artifacts"),
		ProjectType:    ProjectTypeLibrary,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from test failure")
	}
	if !strings.Contains(err.Error(), "tests failed") {
		t.Errorf("expected 'tests failed' in error, got %q", err.Error())
	}
}

// ── Additional coverage: library CI build failure ──────────────────────────

func TestBuildGoProject_LibraryCIBuildFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(errors.New("docker failed"))
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ArtifactDir:    filepath.Join(t.TempDir(), "out"),
		ProjectType:    ProjectTypeLibrary,
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from CI library build failure")
	}
	if !strings.Contains(err.Error(), "CI library tests failed") {
		t.Errorf("expected 'CI library tests failed' in error, got %q", err.Error())
	}
}

// ── prepareBuildDir tests ──────────────────────────────────────────────────

func TestPrepareBuildDir_Local(t *testing.T) {
	buildDir := filepath.Join(t.TempDir(), "build")
	if err := prepareBuildDir(buildDir, false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	info, err := os.Stat(buildDir)
	if err != nil {
		t.Fatalf("build dir not created: %v", err)
	}
	if info.Mode().Perm()&0002 != 0 {
		t.Errorf("local build dir should not be world-writable, got %04o", info.Mode().Perm())
	}
	// No test-results dir in local mode
	if _, err := os.Stat(filepath.Join(buildDir, dirTestResults)); !os.IsNotExist(err) {
		t.Error("expected no test-results dir in local mode")
	}
}

func TestPrepareBuildDir_CI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission test not applicable on Windows")
	}
	buildDir := filepath.Join(t.TempDir(), "build")
	if err := prepareBuildDir(buildDir, true, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	info, err := os.Stat(buildDir)
	if err != nil {
		t.Fatalf("build dir not created: %v", err)
	}
	if info.Mode().Perm() != 0777 {
		t.Errorf("CI build dir should be 0777, got %04o", info.Mode().Perm())
	}
	trInfo, err := os.Stat(filepath.Join(buildDir, dirTestResults))
	if err != nil {
		t.Fatalf("test-results dir not created: %v", err)
	}
	if trInfo.Mode().Perm() != 0777 {
		t.Errorf("CI test-results dir should be 0777, got %04o", trInfo.Mode().Perm())
	}
}

func TestPrepareBuildDir_CISkipValidation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission test not applicable on Windows")
	}
	buildDir := filepath.Join(t.TempDir(), "build")
	if err := prepareBuildDir(buildDir, true, true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Build dir exists and is world-writable
	info, err := os.Stat(buildDir)
	if err != nil {
		t.Fatalf("build dir not created: %v", err)
	}
	if info.Mode().Perm() != 0777 {
		t.Errorf("CI build dir should be 0777, got %04o", info.Mode().Perm())
	}
	// No test-results dir when validation is skipped
	if _, err := os.Stat(filepath.Join(buildDir, dirTestResults)); !os.IsNotExist(err) {
		t.Error("expected no test-results dir when skip-validation is set")
	}
}

func TestPrepareBuildDir_CleansExistingDir(t *testing.T) {
	buildDir := filepath.Join(t.TempDir(), "build")
	if err := os.MkdirAll(buildDir, 0755); err != nil {
		t.Fatal(err)
	}
	staleFile := filepath.Join(buildDir, "stale")
	if err := os.WriteFile(staleFile, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := prepareBuildDir(buildDir, false, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Error("expected stale file to be removed")
	}
}

// ── runLocalTests tests ────────────────────────────────────────────────────

func TestRunLocalTests_CreatesTestResultsDir(t *testing.T) {
	parentDir := t.TempDir()
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	if err := runLocalTests("/some/project", parentDir, GoBuildOptions{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	trDir := filepath.Join(parentDir, dirTestResults)
	if _, err := os.Stat(trDir); err != nil {
		t.Fatalf("test-results dir not created: %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}
	if fake.Commands[0] != "go test" {
		t.Errorf("expected 'go test', got %q", fake.Commands[0])
	}
}

func TestRunLocalTests_PropagatesTestError(t *testing.T) {
	parentDir := t.TempDir()
	_, cleanup := installFakeRunner(errors.New("test failed"))
	defer cleanup()

	err := runLocalTests("/some/project", parentDir, GoBuildOptions{})
	if err == nil {
		t.Fatal("expected error from test failure")
	}
}

// ── relocateToFinalDir tests ───────────────────────────────────────────────

func TestRelocateToFinalDir_Local(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "binary"), []byte("exe"), 0644); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(t.TempDir(), "final")
	if err := relocateToFinalDir(srcDir, dstDir, false); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dstDir, "binary"))
	if err != nil {
		t.Fatalf("binary not relocated: %v", err)
	}
	if string(data) != "exe" {
		t.Errorf("expected 'exe', got %q", string(data))
	}
}

func TestRelocateToFinalDir_CI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission test not applicable on Windows")
	}
	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "binary"), []byte("exe"), 0644); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(t.TempDir(), "final")
	if err := relocateToFinalDir(srcDir, dstDir, true); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	info, err := os.Stat(dstDir)
	if err != nil {
		t.Fatalf("dst dir not created: %v", err)
	}
	if info.Mode().Perm() != 0777 {
		t.Errorf("CI final dir should be 0777, got %04o", info.Mode().Perm())
	}
}

func TestRelocateToFinalDir_RelocateError(t *testing.T) {
	dstDir := filepath.Join(t.TempDir(), "final")
	err := relocateToFinalDir("/nonexistent/src/dir/12345", dstDir, false)
	if err == nil {
		t.Fatal("expected error for nonexistent source dir")
	}
	if !strings.Contains(err.Error(), "relocating artifacts") {
		t.Errorf("expected 'relocating artifacts' in error, got %q", err.Error())
	}
}

// ── rewriteCoverageIfNeeded tests ──────────────────────────────────────────

func TestRewriteCoverageIfNeeded_EmptyPrefix(t *testing.T) {
	// Should be a no-op — no panic, no error
	rewriteCoverageIfNeeded(t.TempDir(), "somemodule", "")
}

func TestRewriteCoverageIfNeeded_WithPrefix(t *testing.T) {
	tmp := t.TempDir()
	trDir := filepath.Join(tmp, dirTestResults)
	if err := os.MkdirAll(trDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(trDir, "coverage.out"), []byte("mode: set\nmylib/pkg.go:1.1,2.2 1 1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Pass module name directly (matching coverage paths).
	rewriteCoverageIfNeeded(tmp, "mylib", "projects/mylib")

	data, err := os.ReadFile(filepath.Join(trDir, "coverage.out"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "projects/mylib/pkg.go") {
		t.Errorf("expected rewritten path, got: %s", string(data))
	}
}

func TestRewriteCoverageIfNeeded_ReadError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	tmp := t.TempDir()
	trDir := filepath.Join(tmp, dirTestResults)
	if err := os.MkdirAll(trDir, 0755); err != nil {
		t.Fatal(err)
	}
	covPath := filepath.Join(trDir, "coverage.out")
	if err := os.WriteFile(covPath, []byte("data"), 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(covPath, 0644) })

	// Should log a warning but not panic
	rewriteCoverageIfNeeded(tmp, "myproject", "projects/myproject")
}

func TestRunLocalTests_MkdirAllError(t *testing.T) {
	// A regular file as the parent makes MkdirAll fail with ENOTDIR for every
	// uid, unlike a read-only directory, which root ignores.
	parent := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(parent, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := runLocalTests("/some/project", parent, GoBuildOptions{})
	if err == nil {
		t.Fatal("expected error from MkdirAll under a regular file")
	}
	if !strings.Contains(err.Error(), "creating test-results directory") {
		t.Errorf("expected 'creating test-results directory' in error, got %q", err.Error())
	}
}

// ── relocateArtifacts error paths ──────────────────────────────────────────

func TestRelocateArtifacts_NonexistentSrcDir(t *testing.T) {
	err := relocateArtifacts("/nonexistent/src/dir/12345", t.TempDir())
	if err == nil {
		t.Fatal("expected error for nonexistent srcDir")
	}
	if !strings.Contains(err.Error(), "reading source directory") {
		t.Errorf("expected 'reading source directory' in error, got %q", err.Error())
	}
}

// ── copyPath error paths ───────────────────────────────────────────────────

func TestCopyPath_UnreadableSourceFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	src := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(src, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(src, 0644) })

	dst := filepath.Join(t.TempDir(), "dest.txt")
	err := copyPath(src, dst)
	if err == nil {
		t.Fatal("expected error for unreadable source file")
	}
}

func TestCopyPath_ReadOnlyDestDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	src := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(src, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	roDir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(roDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0755) })

	dst := filepath.Join(roDir, "file.txt")
	err := copyPath(src, dst)
	if err == nil {
		t.Fatal("expected error for read-only dest dir")
	}
}

func TestCopyPath_DirMkdirAllError(t *testing.T) {
	srcDir := filepath.Join(t.TempDir(), "mydir")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}

	// A regular file where the destination's parent must be makes MkdirAll
	// fail with ENOTDIR for every uid, unlike a read-only parent.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(blocker, "mydir")
	err := copyPath(srcDir, dst)
	if err == nil {
		t.Fatal("expected error for MkdirAll under a regular file")
	}
}

func TestCopyPath_DirUnreadableSubdir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	srcDir := filepath.Join(t.TempDir(), "parent")
	subDir := filepath.Join(srcDir, "child")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "f.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	// Make child unreadable after parent is already readable
	if err := os.Chmod(subDir, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(subDir, 0755) })

	dst := filepath.Join(t.TempDir(), "dest")
	err := copyPath(srcDir, dst)
	if err == nil {
		t.Fatal("expected error for unreadable subdirectory")
	}
}

// ── resetDockerPermissions error paths ─────────────────────────────────────

func TestResetDockerPermissions_ChownError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only test")
	}
	// Passing a nonexistent directory should trigger a chown error
	// (logged as warning, not fatal). Verify no panic.
	resetDockerPermissions("/nonexistent/dir/12345/xyz")
}

func TestResetDockerPermissions_MultipleDirs(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux-only test")
	}
	// One real, one fake — should not panic even if chown fails on the fake one.
	resetDockerPermissions(t.TempDir(), "/nonexistent/dir/12345/xyz")
}

// ldflagsValue returns the -ldflags value carried by args, accepting either the
// two-element form ("-ldflags", "<value>") or the single-token form
// ("-ldflags=<value>"). Both keep the value in exactly one argv entry, which is
// the property that matters here, so callers stay agnostic to the encoding.
// The bool reports whether the flag was present at all.
func ldflagsValue(args []string) (string, bool) {
	for i, arg := range args {
		if arg == flagLDFlags {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
		if v, found := strings.CutPrefix(arg, flagLDFlags+"="); found {
			return v, true
		}
	}
	return "", false
}

func TestBuildGoProject_CILdflagsNotQuoted(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.2.3",
		GitCommit:      "b177e73",
		BuildDate:      "2026-07-29",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Docker args go to exec.Command, which never invokes a shell, so the
	// ldflags value must arrive verbatim in a single argv slot. Adding literal
	// quote characters makes them part of the value and `go build` rejects an
	// -ldflags value that starts with a quote.
	seen := 0
	for i, args := range runner.CmdArgs {
		val, ok := ldflagsValue(args)
		if !ok {
			continue
		}
		seen++
		if val == "" {
			t.Errorf("command %d: -ldflags carried no value", i)
			continue
		}
		if strings.HasPrefix(val, "\"") || strings.HasSuffix(val, "\"") {
			t.Errorf("command %d: expected unquoted ldflags, got %q", i, val)
		}
		// The whole flag string, spaces included, must stay one argv entry.
		if !strings.Contains(val, " ") || !strings.Contains(val, "Version=1.2.3") {
			t.Errorf("command %d: expected the full ldflags string in one argv entry, got %q", i, val)
		}
	}
	if seen == 0 {
		t.Fatal("expected at least one command to carry -ldflags")
	}
}

func TestBuildGoProject_CIDockerArgsIncludeGOTOOLCHAIN(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Both Linux and Windows CI docker commands should include GOTOOLCHAIN=auto
	for i, args := range runner.CmdArgs {
		found := false
		for _, arg := range args {
			if arg == "GOTOOLCHAIN=auto" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("command %d: expected GOTOOLCHAIN=auto in docker args, got %v", i, args)
		}
	}
}

func TestBuildGoProject_LibraryCIDockerArgsIncludeGOTOOLCHAIN(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		ProjectType:    ProjectTypeLibrary,
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Library CI docker test command should include GOTOOLCHAIN=auto
	if len(runner.CmdArgs) != 1 {
		t.Fatalf("expected 1 command, got %d", len(runner.CmdArgs))
	}
	found := false
	for _, arg := range runner.CmdArgs[0] {
		if arg == "GOTOOLCHAIN=auto" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected GOTOOLCHAIN=auto in docker args, got %v", runner.CmdArgs[0])
	}
}

// TestBuildGoProject_LibraryCIUsesTestOnly verifies that the library CI path
// passes the image's "test-only" command rather than "test". Libraries have no
// main package, so the image's build+test "test" command would fail with
// "go: no main packages to build".
func TestBuildGoProject_LibraryCIUsesTestOnly(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/mylib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "mylib",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		ProjectType:    ProjectTypeLibrary,
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(runner.CmdArgs) != 1 {
		t.Fatalf("expected 1 command, got %d", len(runner.CmdArgs))
	}
	foundTestOnly := false
	for _, arg := range runner.CmdArgs[0] {
		if arg == "test-only" {
			foundTestOnly = true
		}
		if arg == "test" {
			t.Errorf("library CI must not pass bare \"test\" (forces a build of a no-main package); args: %v", runner.CmdArgs[0])
		}
	}
	if !foundTestOnly {
		t.Errorf("expected \"test-only\" in docker args, got %v", runner.CmdArgs[0])
	}
}

// TestBuildGoProject_CIMountArgUsesForwardSlashes verifies that all CI build paths
// (linux/amd64, windows/amd64, library) pass forward-slash paths to Docker --mount.
// On Windows, filepath.ToSlash converts backslashes; this test documents the
// contract and catches regressions if any ToSlash call is ever removed.
func TestBuildGoProject_CIMountArgUsesForwardSlashes(t *testing.T) {
	tests := []struct {
		name           string
		projectType    ProjectType
		skipValidation bool
		wantCmds       int
	}{
		{"executable linux+windows", ProjectTypeExecutable, true, 2},
		{"library CI", ProjectTypeLibrary, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			runner, cleanup := installArgCapturingRunner()
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     "testapp",
				ArtifactDir:    filepath.Join(tmp, "out"),
				BuildImage:     "test-image:latest",
				IsCI:           true,
				SkipValidation: tt.skipValidation,
				ProjectType:    tt.projectType,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(runner.CmdArgs) != tt.wantCmds {
				t.Fatalf("expected %d docker command(s), got %d", tt.wantCmds, len(runner.CmdArgs))
			}

			for i, args := range runner.CmdArgs {
				foundMount := false
				for j, arg := range args {
					if arg == "--mount" && j+1 < len(args) {
						foundMount = true
						mountVal := args[j+1]
						if strings.Contains(mountVal, `\`) {
							t.Errorf("command[%d]: mount arg contains backslash, want forward slashes only: %q", i, mountVal)
						}
						if !strings.HasPrefix(mountVal, "type=bind,src=") {
							t.Errorf("command[%d]: mount arg has unexpected format: %q", i, mountVal)
						}
					}
				}
				if !foundMount {
					t.Errorf("command[%d]: --mount flag not found in args: %v", i, args)
				}
			}
		})
	}
}

// ── goCacheMountArgs ───────────────────────────────────────────────────────

func TestGoCacheMountArgs_Empty(t *testing.T) {
	args := goCacheMountArgs(GoBuildOptions{})
	if len(args) != 0 {
		t.Errorf("expected no args for empty cache dirs, got %v", args)
	}
}

func TestGoCacheMountArgs_GoCacheOnly(t *testing.T) {
	cacheDir := filepath.Join(t.TempDir(), "go-cache")
	args := goCacheMountArgs(GoBuildOptions{GoCacheDir: cacheDir})
	expected := []string{
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/tmp/go-cache", filepath.ToSlash(cacheDir)),
		"-e", "GOCACHE=/tmp/go-cache",
	}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestGoCacheMountArgs_GoModCacheOnly(t *testing.T) {
	modDir := filepath.Join(t.TempDir(), "go-mod")
	args := goCacheMountArgs(GoBuildOptions{GoModCacheDir: modDir})
	expected := []string{
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/tmp/go-mod-cache", filepath.ToSlash(modDir)),
		"-e", "GOMODCACHE=/tmp/go-mod-cache",
	}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

func TestGoCacheMountArgs_BothCaches(t *testing.T) {
	tmpBase := t.TempDir()
	cacheDir := filepath.Join(tmpBase, "go-cache")
	modDir := filepath.Join(tmpBase, "go-mod")
	args := goCacheMountArgs(GoBuildOptions{
		GoCacheDir:    cacheDir,
		GoModCacheDir: modDir,
	})
	expected := []string{
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/tmp/go-cache", filepath.ToSlash(cacheDir)),
		"-e", "GOCACHE=/tmp/go-cache",
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/tmp/go-mod-cache", filepath.ToSlash(modDir)),
		"-e", "GOMODCACHE=/tmp/go-mod-cache",
	}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, want := range expected {
		if args[i] != want {
			t.Errorf("arg[%d]: expected %q, got %q", i, want, args[i])
		}
	}
}

// ── Go cache mounts in Docker args ─────────────────────────────────────────

func TestBuildGoProject_CIGoCacheMountsInDockerArgs(t *testing.T) {
	tests := []struct {
		name          string
		goCacheDir    string
		goModCacheDir string
		wantMount     []string // substrings expected in mount args
		wantEnv       []string
		wantAbsent    []string
	}{
		{
			name:       "go-cache-only",
			goCacheDir: "set",
			wantMount:  []string{"dst=/tmp/go-cache"},
			wantEnv:    []string{"GOCACHE=/tmp/go-cache"},
			wantAbsent: []string{"GOMODCACHE"},
		},
		{
			name:          "mod-cache-only",
			goModCacheDir: "set",
			wantMount:     []string{"dst=/tmp/go-mod-cache"},
			wantEnv:       []string{"GOMODCACHE=/tmp/go-mod-cache"},
			wantAbsent:    []string{"GOCACHE=/tmp/go-cache"},
		},
		{
			name:          "both-caches",
			goCacheDir:    "set",
			goModCacheDir: "set",
			wantMount: []string{
				"dst=/tmp/go-cache",
				"dst=/tmp/go-mod-cache",
			},
			wantEnv: []string{
				"GOCACHE=/tmp/go-cache",
				"GOMODCACHE=/tmp/go-mod-cache",
			},
		},
		{
			name:       "no-caches",
			wantAbsent: []string{"GOCACHE=/tmp/go-cache", "GOMODCACHE=/tmp/go-mod-cache"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			// Use real temp subdirs for cache paths so MkdirAll succeeds.
			cacheDir := tt.goCacheDir
			if cacheDir != "" {
				cacheDir = filepath.Join(tmp, "caches", "go-cache")
			}
			modCacheDir := tt.goModCacheDir
			if modCacheDir != "" {
				modCacheDir = filepath.Join(tmp, "caches", "go-mod-cache")
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     "testapp",
				ArtifactDir:    filepath.Join(tmp, "out"),
				IsCI:           true,
				SkipValidation: true,
				Semver:         "1.0.0",
				GoCacheDir:     cacheDir,
				GoModCacheDir:  modCacheDir,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(fake.Args) == 0 {
				t.Fatal("expected at least one command invocation")
			}
			args := fake.Args[0]
			joined := strings.Join(args, " ")

			for _, wm := range tt.wantMount {
				if !strings.Contains(joined, wm) {
					t.Errorf("expected docker args to contain mount %q, got %v", wm, args)
				}
			}
			for _, we := range tt.wantEnv {
				if !strings.Contains(joined, we) {
					t.Errorf("expected docker args to contain env %q, got %v", we, args)
				}
			}
			for _, wa := range tt.wantAbsent {
				if strings.Contains(joined, wa) {
					t.Errorf("expected docker args NOT to contain %q, got %v", wa, args)
				}
			}
		})
	}
}

func TestBuildGoProject_LocalBuildIgnoresCacheDirs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "out"),
		IsCI:           false,
		SkipValidation: true,
		Semver:         "1.0.0",
		GoCacheDir:     "/host/cache",
		GoModCacheDir:  "/host/mod",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Local builds use "go build" directly, not Docker — no cache mount args
	for i, args := range fake.Args {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "/tmp/go-cache") || strings.Contains(joined, "/tmp/go-mod-cache") {
			t.Errorf("command[%d]: local build should not contain cache mount args, got %v", i, args)
		}
	}
}

// findOutputTarget returns the value following the "-o" flag in a captured
// command's args, or "" if "-o" is not present.
func findOutputTarget(args []string) string {
	for i, a := range args {
		if a == "-o" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// TestBuildGoProject_CIOutputHonorsBinaryName verifies that the CI/Docker
// build path passes -o artifacts/<binaryName> for both the Linux and Windows
// targets, so the emitted binary filename honors --binary-name (a regression
// test for that behaviour). It also covers the fallback to the dir-derived
// name when BinaryName is unset, and the Windows ".exe" suffix.
func TestBuildGoProject_CIOutputHonorsBinaryName(t *testing.T) {
	tests := []struct {
		name        string
		binaryName  string
		projectDir  string // basename used when binaryName is empty
		wantLinux   string
		wantWindows string
	}{
		{
			name:        "explicit binary name overrides dir name",
			binaryName:  "pkictl",
			projectDir:  "pickle",
			wantLinux:   "artifacts/pkictl",
			wantWindows: "artifacts/pkictl.exe",
		},
		{
			name:        "falls back to dir-derived name when unset",
			binaryName:  "",
			projectDir:  "pickle",
			wantLinux:   "artifacts/pickle",
			wantWindows: "artifacts/pickle.exe",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			projectDir := filepath.Join(t.TempDir(), tt.projectDir)
			if err := os.MkdirAll(projectDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			runner, cleanup := installArgCapturingRunner()
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     projectDir,
				BinaryName:     tt.binaryName,
				ArtifactDir:    filepath.Join(t.TempDir(), "out"),
				ProjectType:    ProjectTypeExecutable,
				IsCI:           true,
				SkipValidation: true,
				Semver:         "1.0.0",
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(runner.CmdArgs) != 2 {
				t.Fatalf("expected 2 docker commands (linux+windows), got %d", len(runner.CmdArgs))
			}

			if got := findOutputTarget(runner.CmdArgs[0]); got != tt.wantLinux {
				t.Errorf("linux -o target = %q, want %q (args: %v)", got, tt.wantLinux, runner.CmdArgs[0])
			}
			if got := findOutputTarget(runner.CmdArgs[1]); got != tt.wantWindows {
				t.Errorf("windows -o target = %q, want %q (args: %v)", got, tt.wantWindows, runner.CmdArgs[1])
			}
		})
	}
}

// TestBuildGoProject_CIDefaultBuildPackagePassesOutputAndDot verifies that
// when BuildPackage is the default ("."), the CI build still passes both the
// -o output target and the "." package, rather than omitting -o entirely
// (which previously let the container name the binary after the directory).
func TestBuildGoProject_CIDefaultBuildPackagePassesOutputAndDot(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(t.TempDir(), "out"),
		ProjectType:    ProjectTypeExecutable,
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(runner.CmdArgs) != 2 {
		t.Fatalf("expected 2 docker commands, got %d", len(runner.CmdArgs))
	}
	for i, args := range runner.CmdArgs {
		if findOutputTarget(args) == "" {
			t.Errorf("command[%d]: expected -o output target, got none (args: %v)", i, args)
		}
		if args[len(args)-1] != "." {
			t.Errorf("command[%d]: expected last arg to be \".\", got %q (args: %v)", i, args[len(args)-1], args)
		}
	}
}

// ── Local replace directive parsing ────────────────────────────────────────

func TestParseLocalReplaceTargets(t *testing.T) {
	tests := []struct {
		name  string
		goMod string
		want  []string
	}{
		{
			name:  "single-line relative parent",
			goMod: "module example.com/app\n\ngo 1.21\n\nreplace example.com/lib => ../lib\n",
			want:  []string{"../lib"},
		},
		{
			name: "block form multiple",
			goMod: "module example.com/app\n\nrequire example.com/lib v0.0.0\n\n" +
				"replace (\n\texample.com/lib => ../lib\n\texample.com/other => ./vendored\n)\n",
			want: []string{"../lib", "./vendored"},
		},
		{
			name:  "module version replacement ignored",
			goMod: "module example.com/app\n\nreplace example.com/lib => example.com/fork v1.2.3\n",
			want:  nil,
		},
		{
			name:  "absolute path ignored",
			goMod: "module example.com/app\n\nreplace example.com/lib => /opt/lib\n",
			want:  nil,
		},
		{
			name:  "comment with arrow ignored",
			goMod: "module example.com/app\n\n// replace example.com/lib => ../lib\n",
			want:  nil,
		},
		{
			name:  "no replace",
			goMod: "module example.com/app\n\ngo 1.21\n\nrequire example.com/lib v1.0.0\n",
			want:  nil,
		},
		{
			name:  "trailing comment stripped",
			goMod: "module example.com/app\n\nreplace example.com/lib => ../lib // keep local\n",
			want:  []string{"../lib"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			goModPath := filepath.Join(dir, "go.mod")
			if err := os.WriteFile(goModPath, []byte(tt.goMod), 0644); err != nil {
				t.Fatal(err)
			}
			got, err := parseLocalReplaceTargets(goModPath)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !equalStringSlices(got, tt.want) {
				t.Errorf("parseLocalReplaceTargets() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseLocalReplaceTargets_MissingGoMod(t *testing.T) {
	_, err := parseLocalReplaceTargets(filepath.Join(t.TempDir(), "go.mod"))
	if err == nil {
		t.Fatal("expected error for missing go.mod, got nil")
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ── localReplaceMountArgs ──────────────────────────────────────────────────

func TestLocalReplaceMountArgs(t *testing.T) {
	t.Run("relative sibling mounted read-only", func(t *testing.T) {
		base := t.TempDir()
		appDir := filepath.Join(base, "app")
		libDir := filepath.Join(base, "lib")
		if err := os.MkdirAll(appDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0755); err != nil {
			t.Fatal(err)
		}
		writeGoMod(t, appDir, "module example.com/app\n\nreplace example.com/lib => ../lib\n")
		stubRepoRoot(t, base)

		args := localReplaceMountArgs(appDir)
		wantMount := fmt.Sprintf("type=bind,src=%s,dst=/lib,readonly", filepath.ToSlash(libDir))
		assertMountPresent(t, args, wantMount)
	})

	t.Run("inside-app replace skipped", func(t *testing.T) {
		appDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(appDir, "internal", "x"), 0755); err != nil {
			t.Fatal(err)
		}
		writeGoMod(t, appDir, "module example.com/app\n\nreplace example.com/x => ./internal/x\n")
		stubRepoRoot(t, appDir)

		if args := localReplaceMountArgs(appDir); len(args) != 0 {
			t.Errorf("expected no mounts for inside-app replace, got %v", args)
		}
	})

	t.Run("missing target skipped", func(t *testing.T) {
		base := t.TempDir()
		appDir := filepath.Join(base, "app")
		if err := os.MkdirAll(appDir, 0755); err != nil {
			t.Fatal(err)
		}
		writeGoMod(t, appDir, "module example.com/app\n\nreplace example.com/lib => ../lib\n")
		stubRepoRoot(t, base)

		if args := localReplaceMountArgs(appDir); len(args) != 0 {
			t.Errorf("expected no mounts for missing target, got %v", args)
		}
	})

	t.Run("absolute path ignored", func(t *testing.T) {
		appDir := t.TempDir()
		writeGoMod(t, appDir, "module example.com/app\n\nreplace example.com/lib => /opt/lib\n")
		stubRepoRoot(t, appDir)

		if args := localReplaceMountArgs(appDir); len(args) != 0 {
			t.Errorf("expected no mounts for absolute replace, got %v", args)
		}
	})

	t.Run("duplicate targets deduplicated", func(t *testing.T) {
		base := t.TempDir()
		appDir := filepath.Join(base, "app")
		libDir := filepath.Join(base, "lib")
		if err := os.MkdirAll(appDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0755); err != nil {
			t.Fatal(err)
		}
		writeGoMod(t, appDir, "module example.com/app\n\n"+
			"replace example.com/a => ../lib\nreplace example.com/b => ../lib\n")
		stubRepoRoot(t, base)

		args := localReplaceMountArgs(appDir)
		if got := countMountFlags(args); got != 1 {
			t.Errorf("expected 1 deduplicated mount, got %d (args: %v)", got, args)
		}
	})

	t.Run("no replace yields no mounts", func(t *testing.T) {
		appDir := t.TempDir()
		writeGoMod(t, appDir, "module example.com/app\n\ngo 1.21\n")
		stubRepoRoot(t, appDir)

		if args := localReplaceMountArgs(appDir); len(args) != 0 {
			t.Errorf("expected no mounts, got %v", args)
		}
	})

	t.Run("no local replace skips git root lookup", func(t *testing.T) {
		appDir := t.TempDir()
		writeGoMod(t, appDir, "module example.com/app\n\ngo 1.21\n\n"+
			"replace example.com/lib => example.com/fork v1.0.0\n")

		called := false
		orig := repoRootForDirFn
		repoRootForDirFn = func(string) (string, bool) { called = true; return appDir, true }
		t.Cleanup(func() { repoRootForDirFn = orig })

		if args := localReplaceMountArgs(appDir); len(args) != 0 {
			t.Errorf("expected no mounts, got %v", args)
		}
		if called {
			t.Error("git root was resolved for a go.mod with no local replace")
		}
	})

	t.Run("path traversal target skipped", func(t *testing.T) {
		base := t.TempDir()
		repoRoot := filepath.Join(base, "repo")
		appDir := filepath.Join(repoRoot, "app")
		libDir := filepath.Join(repoRoot, "lib")
		evilDir := filepath.Join(base, "evil")
		for _, dir := range []string{appDir, libDir, evilDir} {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}
		writeGoMod(t, appDir, "module example.com/app\n\n"+
			"replace example.com/lib => ../lib\n"+
			"replace example.com/evil => ../../evil\n")
		stubRepoRoot(t, repoRoot)

		args := localReplaceMountArgs(appDir)
		wantMount := fmt.Sprintf("type=bind,src=%s,dst=/lib,readonly", filepath.ToSlash(libDir))
		assertMountPresent(t, args, wantMount)
		if got := countMountFlags(args); got != 1 {
			t.Errorf("expected only the in-root mount, got %d mounts (args: %v)", got, args)
		}
		if strings.Contains(strings.Join(args, " "), filepath.ToSlash(evilDir)) {
			t.Errorf("expected outside-root target not to be mounted, got %v", args)
		}
	})

	t.Run("no git root skips all mounts", func(t *testing.T) {
		base := t.TempDir()
		appDir := filepath.Join(base, "app")
		libDir := filepath.Join(base, "lib")
		if err := os.MkdirAll(appDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0755); err != nil {
			t.Fatal(err)
		}
		writeGoMod(t, appDir, "module example.com/app\n\nreplace example.com/lib => ../lib\n")

		orig := repoRootForDirFn
		repoRootForDirFn = func(string) (string, bool) { return "", false }
		t.Cleanup(func() { repoRootForDirFn = orig })

		if args := localReplaceMountArgs(appDir); len(args) != 0 {
			t.Errorf("expected no mounts without a git root, got %v", args)
		}
	})
}

func writeGoMod(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func stubRepoRoot(t *testing.T, root string) {
	t.Helper()
	orig := repoRootForDirFn
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("resolve repo root %s: %v", root, err)
	}
	repoRootForDirFn = func(string) (string, bool) { return filepath.Clean(resolvedRoot), true }
	t.Cleanup(func() { repoRootForDirFn = orig })
}

func countMountFlags(args []string) int {
	n := 0
	for _, a := range args {
		if a == flagMount {
			n++
		}
	}
	return n
}

func assertMountPresent(t *testing.T, args []string, want string) {
	t.Helper()
	for _, a := range args {
		if a == want {
			return
		}
	}
	t.Errorf("mount %q not found in args: %v", want, args)
}

// ── Local replace mounts in Docker args ────────────────────────────────────

func TestBuildGoProject_CILocalReplaceMountInDockerArgs(t *testing.T) {
	tests := []struct {
		name           string
		projectType    ProjectType
		skipValidation bool
		wantCmds       int
	}{
		{"executable linux+windows", ProjectTypeExecutable, true, 2},
		{"library CI", ProjectTypeLibrary, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			appDir := filepath.Join(base, "app")
			libDir := filepath.Join(base, "lib")
			if err := os.MkdirAll(appDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(libDir, 0755); err != nil {
				t.Fatal(err)
			}
			writeGoMod(t, appDir, "module example.com/app\n\ngo 1.21\n\nreplace example.com/lib => ../lib\n")
			stubRepoRoot(t, base)

			runner, cleanup := installArgCapturingRunner()
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     appDir,
				BinaryName:     "app",
				ArtifactDir:    filepath.Join(appDir, "out"),
				BuildImage:     "test-image:latest",
				IsCI:           true,
				SkipValidation: tt.skipValidation,
				ProjectType:    tt.projectType,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(runner.CmdArgs) != tt.wantCmds {
				t.Fatalf("expected %d docker command(s), got %d", tt.wantCmds, len(runner.CmdArgs))
			}

			wantMount := fmt.Sprintf("type=bind,src=%s,dst=/lib,readonly", filepath.ToSlash(libDir))
			for i, args := range runner.CmdArgs {
				assertMountPresent(t, args, wantMount)
				if !mountPrecedesAppMount(args, wantMount) {
					t.Errorf("command[%d]: replace mount must precede the /app mount; args: %v", i, args)
				}
			}
		})
	}
}

func mountPrecedesAppMount(args []string, replaceMount string) bool {
	replaceIdx, appIdx := -1, -1
	for i, a := range args {
		if a == replaceMount {
			replaceIdx = i
		}
		if strings.HasSuffix(a, ",dst=/app") {
			appIdx = i
		}
	}
	return replaceIdx >= 0 && appIdx >= 0 && replaceIdx < appIdx
}

// TestBuildGoTarget_DefaultArgsUnchanged is a hard regression guard: with no
// ExtraArgs and no ExtraEnv, the generated "docker run" argument slice for
// an executable CI build must be byte-identical to the pre-pass-through
// baseline. Any accidental change to arg ordering or contents here is a
// breaking change for every existing gol build go caller.
func TestBuildGoTarget_DefaultArgsUnchanged(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		BuildImage:     "test-image:latest",
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
		PullPolicy:     "missing",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) != 2 {
		t.Fatalf("expected 2 docker invocations (linux+windows), got %d", len(fake.Args))
	}

	wantLinux := []string{
		"docker", "run", "--rm", "--pull", "missing",
		"-e", envGoToolchainAuto,
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(tmp)),
		"test-image:latest",
		flagLDFlags, `-X github.com/test/app/cmd.Version=1.0.0`,
		"build", "-o", "artifacts/testapp", ".",
	}
	wantWindows := []string{
		"docker", "run", "--rm", "--pull", "missing",
		"-e", envGoToolchainAuto,
		"-e", "GOOS=windows",
		"-e", envGoArchPrefix + goarchAMD64,
		"-e", envCGODisabled,
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(tmp)),
		"test-image:latest",
		flagLDFlags, `-X github.com/test/app/cmd.Version=1.0.0`,
		"build", "-o", "artifacts/testapp.exe", ".",
	}

	assertStringSliceEqual(t, "linux docker args", wantLinux, fake.Args[0])
	assertStringSliceEqual(t, "windows docker args", wantWindows, fake.Args[1])
}

// TestBuildGoTarget_CIExtraEnvAndArgsOrdering verifies that caller-supplied
// --env values are appended after golem's own built-in "-e" flags (so they
// win Docker's "last -e wins" semantics), and that ExtraArgs are appended
// after every golem-generated flag but immediately before the build
// package, which stays last.
func TestBuildGoTarget_CIExtraEnvAndArgsOrdering(t *testing.T) {
	tests := []struct {
		name      string
		extraEnv  []string
		extraArgs []string
	}{
		{name: "single-env", extraEnv: []string{"GOFLAGS=-mod=mod"}},
		{name: "multiple-env", extraEnv: []string{"GOFLAGS=-mod=mod", "CGO_ENABLED=1"}},
		{name: "env-with-comma", extraEnv: []string{"GOFLAGS=-mod=mod,-x"}},
		{name: "extra-args-only", extraArgs: []string{"-trimpath", "-tags=prod"}},
		{name: "env-and-args", extraEnv: []string{"GOFLAGS=-mod=mod"}, extraArgs: []string{"-race"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     "testapp",
				ArtifactDir:    filepath.Join(tmp, "artifacts"),
				BuildImage:     "test-image:latest",
				IsCI:           true,
				SkipValidation: true,
				Semver:         "1.0.0",
				ExtraEnv:       tt.extraEnv,
				ExtraArgs:      tt.extraArgs,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) == 0 {
				t.Fatal("expected at least one docker invocation")
			}
			linuxArgs := fake.Args[0]

			// Every caller -e must appear, and each must come after the
			// built-in GOTOOLCHAIN -e flag.
			toolchainIdx := indexOf(linuxArgs, envGoToolchainAuto)
			if toolchainIdx < 0 {
				t.Fatalf("expected built-in GOTOOLCHAIN -e flag in args: %v", linuxArgs)
			}
			for _, env := range tt.extraEnv {
				idx := indexOf(linuxArgs, env)
				if idx < 0 {
					t.Fatalf("expected caller env %q in docker args: %v", env, linuxArgs)
				}
				if idx < toolchainIdx {
					t.Errorf("caller env %q (idx %d) must come after built-in -e (idx %d)", env, idx, toolchainIdx)
				}
				if linuxArgs[idx-1] != "-e" {
					t.Errorf("caller env %q must be preceded by -e flag, got %q", env, linuxArgs[idx-1])
				}
			}

			// ExtraArgs must directly precede the build package, which is
			// the final element of the arg list.
			assertPassThroughBeforePackage(t, linuxArgs, tt.extraArgs)
		})
	}
}

// TestBuildGoLibraryCI_ExtraEnvAndArgs verifies the library "test-only" CI
// path also forwards caller -e flags after the built-ins and ExtraArgs
// after the "test-only" argument.
func TestBuildGoLibraryCI_ExtraEnvAndArgs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/lib\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:  tmp,
		BinaryName:  "testlib",
		ArtifactDir: filepath.Join(tmp, "artifacts"),
		BuildImage:  "test-image:latest",
		IsCI:        true,
		ProjectType: ProjectTypeLibrary,
		ExtraEnv:    []string{"GOFLAGS=-mod=mod"},
		ExtraArgs:   []string{"-run", "TestFoo"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 docker invocation, got %d", len(fake.Args))
	}
	args := fake.Args[0]

	testOnlyIdx := indexOf(args, "test-only")
	if testOnlyIdx < 0 {
		t.Fatalf("expected 'test-only' in args: %v", args)
	}
	envIdx := indexOf(args, "GOFLAGS=-mod=mod")
	if envIdx < 0 || envIdx > testOnlyIdx {
		t.Errorf("expected caller env before 'test-only', got env at %d, test-only at %d: %v", envIdx, testOnlyIdx, args)
	}
	if args[envIdx-1] != "-e" {
		t.Errorf("expected caller env preceded by -e, got %q", args[envIdx-1])
	}

	wantTrailing := []string{"-run", "TestFoo"}
	got := args[len(args)-len(wantTrailing):]
	assertStringSliceEqual(t, "trailing ExtraArgs", wantTrailing, got)
}

// TestBuildGoTarget_CIValidatingNoTestArgsUnchanged is a hard regression
// guard: with SkipValidation false (so the linux/amd64 target uses the
// container "test" command) and no TestArgs, the generated "docker run"
// argument slices for BOTH the validating ("test") target and the
// non-validating ("build") target must be byte-identical to the
// pre---test-arg baseline. This is the most important test in this file:
// any accidental emission of --test-arg (or reordering) here is a breaking
// change for every existing "gol build go" caller.
func TestBuildGoTarget_CIValidatingNoTestArgsUnchanged(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		BuildImage:     "test-image:latest",
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
		PullPolicy:     "missing",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) != 2 {
		t.Fatalf("expected 2 docker invocations (linux+windows), got %d", len(fake.Args))
	}

	wantLinux := []string{
		"docker", "run", "--rm", "--pull", "missing",
		"-e", envGoToolchainAuto,
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(tmp)),
		"test-image:latest",
		flagLDFlags, `-X github.com/test/app/cmd.Version=1.0.0`,
		"test", "-o", "artifacts/testapp", ".",
	}
	wantWindows := []string{
		"docker", "run", "--rm", "--pull", "missing",
		"-e", envGoToolchainAuto,
		"-e", "GOOS=windows",
		"-e", envGoArchPrefix + goarchAMD64,
		"-e", envCGODisabled,
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(tmp)),
		"test-image:latest",
		flagLDFlags, `-X github.com/test/app/cmd.Version=1.0.0`,
		"build", "-o", "artifacts/testapp.exe", ".",
	}

	assertStringSliceEqual(t, "linux (validating/test) docker args", wantLinux, fake.Args[0])
	assertStringSliceEqual(t, "windows (non-validating/build) docker args", wantWindows, fake.Args[1])
}

// TestBuildGoTarget_CITestArgOrdering is table-driven and covers the
// --test-arg contract on the executable CI path:
//   - each TestArgs entry becomes its own "--test-arg <value>" pair, in
//     caller order;
//   - a value containing a comma (e.g. "-tags=a,b") survives as ONE entry,
//     proving StringArrayVar (not StringSliceVar) semantics end-to-end;
//   - --test-arg pairs come after the golem-generated flags and before
//     ExtraArgs, which in turn precede the build package operand;
//   - the non-validating ("build") target never receives --test-arg, even
//     though TestArgs is set, since the image would ignore it there.
func TestBuildGoTarget_CITestArgOrdering(t *testing.T) {
	tests := []struct {
		name      string
		testArgs  []string
		extraArgs []string
	}{
		{name: "single-test-arg", testArgs: []string{"-race"}},
		{name: "multiple-test-args", testArgs: []string{"-race", "-tags=integration"}},
		{name: "comma-in-value-preserved", testArgs: []string{"-tags=a,b"}},
		{name: "test-args-and-extra-args", testArgs: []string{"-race"}, extraArgs: []string{"-trimpath"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     "testapp",
				ArtifactDir:    filepath.Join(tmp, "artifacts"),
				BuildImage:     "test-image:latest",
				IsCI:           true,
				SkipValidation: false,
				Semver:         "1.0.0",
				TestArgs:       tt.testArgs,
				ExtraArgs:      tt.extraArgs,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) != 2 {
				t.Fatalf("expected 2 docker invocations (linux+windows), got %d", len(fake.Args))
			}

			linuxArgs := fake.Args[0]   // validating target: ciCommand "test"
			windowsArgs := fake.Args[1] // non-validating target: ciCommand "build"

			// Every --test-arg <value> pair must appear, in order, on the
			// validating target.
			wantTestArgPairs := testArgDockerArgs(tt.testArgs)
			testIdx := indexOf(linuxArgs, "test")
			if testIdx < 0 {
				t.Fatalf("expected \"test\" command in linux args: %v", linuxArgs)
			}
			pairStart := testIdx + 3 // "test", "-o", "artifacts/testapp"
			gotPairs := linuxArgs[pairStart : pairStart+len(wantTestArgPairs)]
			assertStringSliceEqual(t, "--test-arg pairs", wantTestArgPairs, gotPairs)

			// ExtraArgs follow the test-arg pairs and directly precede the
			// build package, which stays last.
			assertPassThroughBeforePackage(t, linuxArgs, tt.extraArgs)

			// The non-validating ("build") target must never see --test-arg.
			if indexOf(windowsArgs, flagTestArg) >= 0 {
				t.Errorf("expected no --test-arg on \"build\" command target, got args: %v", windowsArgs)
			}
		})
	}
}

// TestBuildGoLibraryCI_TestArgs verifies the library "test-only" CI path
// appends --test-arg pairs after the positional "test-only" argument and
// before ExtraArgs, and that omitting TestArgs entirely leaves the argument
// list unchanged from the pre---test-arg baseline.
func TestBuildGoLibraryCI_TestArgs(t *testing.T) {
	tests := []struct {
		name      string
		testArgs  []string
		extraArgs []string
	}{
		{name: "no-test-args-unchanged"},
		{name: "single-test-arg", testArgs: []string{"-race"}},
		{name: "multiple-test-args-and-extra-args", testArgs: []string{"-race", "-tags=a,b"}, extraArgs: []string{"-run", "TestFoo"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/lib\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:  tmp,
				BinaryName:  "testlib",
				ArtifactDir: filepath.Join(tmp, "artifacts"),
				BuildImage:  "test-image:latest",
				IsCI:        true,
				ProjectType: ProjectTypeLibrary,
				TestArgs:    tt.testArgs,
				ExtraArgs:   tt.extraArgs,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) != 1 {
				t.Fatalf("expected 1 docker invocation, got %d", len(fake.Args))
			}
			args := fake.Args[0]

			testOnlyIdx := indexOf(args, "test-only")
			if testOnlyIdx < 0 {
				t.Fatalf("expected 'test-only' in args: %v", args)
			}

			wantPairs := testArgDockerArgs(tt.testArgs)
			gotPairs := args[testOnlyIdx+1 : testOnlyIdx+1+len(wantPairs)]
			assertStringSliceEqual(t, "--test-arg pairs", wantPairs, gotPairs)

			if len(tt.extraArgs) > 0 {
				got := args[len(args)-len(tt.extraArgs):]
				assertStringSliceEqual(t, "trailing ExtraArgs", tt.extraArgs, got)
			}
		})
	}
}

// TestBuildGoProject_LocalTestArgsReachGoTestOnly verifies the --local path:
// TestArgs are appended to "go test" (after "./..." and after any ExtraArgs
// pass-through), and never reach the "go build" invocations.
func TestBuildGoProject_LocalTestArgsReachGoTestOnly(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           false,
		SkipValidation: false,
		Semver:         "1.0.0",
		ExtraArgs:      []string{"-trimpath"},
		TestArgs:       []string{"-race", "-tags=a,b"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 3 commands: linux build, windows build, go test.
	if len(fake.Commands) != 3 {
		t.Fatalf("expected 3 commands (linux + windows + test), got %d: %v", len(fake.Commands), fake.Commands)
	}
	for i, label := range []string{fake.Commands[0], fake.Commands[1]} {
		if indexOf(fake.Args[i], "-race") >= 0 || indexOf(fake.Args[i], "-tags=a,b") >= 0 {
			t.Errorf("go build command %q must not receive TestArgs, got args: %v", label, fake.Args[i])
		}
	}

	testCmdArgs := fake.Args[2]
	wantTrailing := []string{"-trimpath", "-race", "-tags=a,b"}
	got := testCmdArgs[len(testCmdArgs)-len(wantTrailing):]
	assertStringSliceEqual(t, "trailing ExtraArgs+TestArgs on go test", wantTrailing, got)
}

// TestBuildGoProject_InvalidExtraEnvRejected asserts that an invalid --env
// entry fails fast in BuildGoProject before any Docker invocation, rather
// than surfacing as an opaque Docker error later.
func TestBuildGoProject_InvalidExtraEnvRejected(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:  tmp,
		BinaryName:  "testapp",
		ArtifactDir: filepath.Join(tmp, "artifacts"),
		IsCI:        true,
		ExtraEnv:    []string{"1BADKEY=x"},
	})
	if err == nil {
		t.Fatal("expected error for invalid env entry, got nil")
	}
	if len(fake.Args) != 0 {
		t.Errorf("expected no docker invocations before validation failure, got %d", len(fake.Args))
	}
}

// TestBuildGoTarget_LocalExtraArgsAndEnv covers the --local (non-Docker)
// path: ExtraArgs are inserted on the "go build" command line ahead of the
// build package, "KEY=VALUE"
// ExtraEnv entries are added to the subprocess environment verbatim, a bare
// "KEY" entry is resolved from the host environment when set, and skipped
// entirely when unset (mirroring Docker's valueless "-e KEY" semantics).
func TestBuildGoTarget_LocalExtraArgsAndEnv(t *testing.T) {
	tests := []struct {
		name        string
		extraEnv    []string
		setHostVar  bool
		hostVarName string
		hostVarVal  string
		wantEnv     string // expected env entry present in cmd.Env, empty to skip check
		wantAbsent  string // expected env-key-prefix absent from cmd.Env, empty to skip check
	}{
		{
			name:     "key-value-passthrough",
			extraEnv: []string{"GOFLAGS=-mod=mod"},
			wantEnv:  "GOFLAGS=-mod=mod",
		},
		{
			name:        "bare-key-inherits-when-set",
			extraEnv:    []string{"MY_HOST_VAR"},
			setHostVar:  true,
			hostVarName: "MY_HOST_VAR",
			hostVarVal:  "hostvalue",
			wantEnv:     "MY_HOST_VAR=hostvalue",
		},
		{
			name:       "bare-key-skipped-when-unset",
			extraEnv:   []string{"MY_UNSET_VAR"},
			wantAbsent: "MY_UNSET_VAR=",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setHostVar {
				t.Setenv(tt.hostVarName, tt.hostVarVal)
			} else if tt.name == "bare-key-skipped-when-unset" {
				_ = os.Unsetenv("MY_UNSET_VAR")
			}

			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     "testapp",
				ArtifactDir:    filepath.Join(tmp, "artifacts"),
				SkipValidation: true,
				Semver:         "1.0.0",
				ExtraEnv:       tt.extraEnv,
				ExtraArgs:      []string{"-trimpath"},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) == 0 {
				t.Fatal("expected at least one local build invocation")
			}
			args := fake.Args[0]
			assertPassThroughBeforePackage(t, args, []string{"-trimpath"})

			env := fake.Env(0)
			if tt.wantEnv != "" && !containsEnv(env, tt.wantEnv) {
				t.Errorf("expected env to contain %q, got: %v", tt.wantEnv, env)
			}
			if tt.wantAbsent != "" {
				for _, e := range env {
					if strings.HasPrefix(e, tt.wantAbsent) {
						t.Errorf("expected no env entry with prefix %q, found %q", tt.wantAbsent, e)
					}
				}
			}
		})
	}
}

// TestBuildGoTarget_LocalNoExtraArgsOrEnv is a regression guard for the
// local build path: with no ExtraArgs/ExtraEnv, the "go build" argument
// list is unchanged from the pre-pass-through baseline.
func TestBuildGoTarget_LocalNoExtraArgsOrEnv(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "testapp",
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		SkipValidation: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Args) == 0 {
		t.Fatal("expected at least one local build invocation")
	}
	outputPath := filepath.Join(filepath.Join(tmp, "artifacts"), "testapp")
	want := []string{"go", "build", flagLDFlags, "", "-o", outputPath, "."}
	assertStringSliceEqual(t, labelLocalGoBuildArgs, want, fake.Args[0])
}

// ---------------------------------------------------------------------------
// pass-through argument placement on "go build" command lines
// ---------------------------------------------------------------------------

const (
	// wantBuildPackage is the default Go build package operand. It must
	// always be the final argument of a "go build" command line, because
	// "go build" stops parsing flags at the first non-flag operand.
	wantBuildPackage      = "."
	labelLocalGoBuildArgs = "local go build args"
	archARM64             = "arm64"
	extraArgTrimpath      = "-trimpath"
	extraArgTagsProd      = "-tags=prod"
	testArgRace           = "-race"
	envGoflagsModMod      = "GOFLAGS=-mod=mod"
)

// assertPassThroughBeforePackage asserts that the build package operand is
// the last element of a "go build" argument list and that the caller
// pass-through arguments sit directly before it, in caller order. A
// pass-through FLAG after the package would be parsed as a further package
// path ("malformed import path"), both locally and inside the build image,
// whose entrypoint replays unrecognised arguments in the order it saw them.
func assertPassThroughBeforePackage(t *testing.T, args, passThrough []string) {
	t.Helper()
	if len(args) == 0 {
		t.Fatal("expected a non-empty argument list")
	}
	if got := args[len(args)-1]; got != wantBuildPackage {
		t.Fatalf("expected build package %q as the last argument, got %q in %v", wantBuildPackage, got, args)
	}
	if len(passThrough) == 0 {
		return
	}
	start := len(args) - 1 - len(passThrough)
	if start < 0 {
		t.Fatalf("argument list %v too short to hold pass-through args %v", args, passThrough)
	}
	assertStringSliceEqual(t, "pass-through args before build package", passThrough, args[start:len(args)-1])
}

// TestBuildGoTarget_CIPassThroughPrecedesBuildPackage pins the full docker
// argument slice for the executable CI path. Cases without pass-through
// arguments are byte-identical regression guards for both the validating
// ("test") and non-validating ("build") container commands; cases with
// pass-through arguments prove they land after every golem-generated flag
// but before the build package, which stays last.
func TestBuildGoTarget_CIPassThroughPrecedesBuildPackage(t *testing.T) {
	tests := []struct {
		name           string
		skipValidation bool
		extraArgs      []string
		testArgs       []string
		extraEnv       []string
		wantCmd        string
		wantEnvs       []string
		wantTail       []string
	}{
		{
			name:    "no-pass-through-validating-target",
			wantCmd: ciCommandTest,
		},
		{
			name:           "no-pass-through-non-validating-target",
			skipValidation: true,
			wantCmd:        ciCommandBuild,
		},
		{
			name:      "extra-args-precede-package",
			extraArgs: []string{extraArgTrimpath, extraArgTagsProd},
			wantCmd:   ciCommandTest,
			wantTail:  []string{extraArgTrimpath, extraArgTagsProd},
		},
		{
			name:           "extra-args-precede-package-on-build-command",
			skipValidation: true,
			extraArgs:      []string{extraArgTrimpath},
			wantCmd:        ciCommandBuild,
			wantTail:       []string{extraArgTrimpath},
		},
		{
			name:      "test-arg-pairs-then-extra-args-then-package",
			testArgs:  []string{testArgRace},
			extraArgs: []string{extraArgTrimpath},
			wantCmd:   ciCommandTest,
			wantTail:  []string{flagTestArg, testArgRace, extraArgTrimpath},
		},
		{
			name:      "env-test-arg-and-extra-args-combined",
			extraEnv:  []string{envGoflagsModMod},
			testArgs:  []string{testArgRace, "-tags=a,b"},
			extraArgs: []string{extraArgTrimpath, "-x"},
			wantCmd:   ciCommandTest,
			// linux/amd64 emits no platform "-e" flags, so the caller --env
			// value is the only "-e" pair after the built-in GOTOOLCHAIN one.
			wantEnvs: []string{envGoflagsModMod},
			wantTail: []string{flagTestArg, testArgRace, flagTestArg, "-tags=a,b", extraArgTrimpath, "-x"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := buildForPlatforms(t, []string{specLinuxAMD64}, tt.skipValidation, func(opts *GoBuildOptions) {
				opts.ExtraArgs = tt.extraArgs
				opts.TestArgs = tt.testArgs
				opts.ExtraEnv = tt.extraEnv
			})
			if len(fake.Args) != 1 {
				t.Fatalf("expected 1 docker invocation, got %d", len(fake.Args))
			}
			got := fake.Args[0]
			want := wantGoDockerArgs(projectDirFromArgs(t, got), tt.wantEnvs, tt.wantCmd, platformTestBinary, tt.wantTail...)
			assertStringSliceEqual(t, labelLinuxDockerArgs, want, got)
			assertPassThroughBeforePackage(t, got, tt.extraArgs)
		})
	}
}

// TestBuildGoTarget_CIPassThroughOrderingAcrossPlatforms asserts the operand
// ordering holds for every target of a multi-platform run, including the
// cross-compiled ones that carry extra "-e" flags.
func TestBuildGoTarget_CIPassThroughOrderingAcrossPlatforms(t *testing.T) {
	specs := []string{specLinuxAMD64, specLinuxARM64, specWindowsAMD64}
	extraArgs := []string{extraArgTrimpath}

	fake := buildForPlatforms(t, specs, true, func(opts *GoBuildOptions) {
		opts.ExtraArgs = extraArgs
	})
	if len(fake.Args) != len(specs) {
		t.Fatalf("expected %d docker invocations, got %d", len(specs), len(fake.Args))
	}

	dir := projectDirFromArgs(t, fake.Args[0])
	want := [][]string{
		wantGoDockerArgs(dir, nil, ciCommandBuild, platformTestBinary, extraArgTrimpath),
		wantGoDockerArgs(dir,
			[]string{envGoOSPrefix + goosLinux, envGoArchPrefix + archARM64, envCGODisabled},
			ciCommandBuild, platformTestBinary+"-"+goosLinux+"-"+archARM64, extraArgTrimpath),
		wantGoDockerArgs(dir,
			[]string{envGoOSPrefix + goosWindows, envGoArchPrefix + goarchAMD64, envCGODisabled},
			ciCommandBuild, platformTestBinary+extWindows, extraArgTrimpath),
	}

	for i, spec := range specs {
		assertStringSliceEqual(t, spec+" docker args", want[i], fake.Args[i])
		assertPassThroughBeforePackage(t, fake.Args[i], extraArgs)
	}
}

// TestBuildGoTarget_LocalPassThroughPrecedesBuildPackage pins the full local
// "go build" argument slice. The no-pass-through case is a byte-identical
// regression guard; the others prove pass-through arguments are inserted
// before the build package and that TestArgs never reach "go build".
func TestBuildGoTarget_LocalPassThroughPrecedesBuildPackage(t *testing.T) {
	tests := []struct {
		name      string
		extraArgs []string
		testArgs  []string
	}{
		{name: "no-pass-through"},
		{name: "single-extra-arg", extraArgs: []string{extraArgTrimpath}},
		{name: "multiple-extra-args", extraArgs: []string{extraArgTrimpath, extraArgTagsProd}},
		{name: "test-args-never-reach-go-build", extraArgs: []string{extraArgTrimpath}, testArgs: []string{testArgRace}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := mkGoModDir(t)
			artifactDir := filepath.Join(tmp, "artifacts")

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     platformTestBinary,
				ArtifactDir:    artifactDir,
				SkipValidation: true,
				Platforms:      []string{specLinuxAMD64},
				ExtraArgs:      tt.extraArgs,
				TestArgs:       tt.testArgs,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) != 1 {
				t.Fatalf("expected 1 local go build invocation, got %d", len(fake.Args))
			}

			want := []string{"go", "build", flagLDFlags, "", "-o", filepath.Join(artifactDir, platformTestBinary)}
			want = append(want, tt.extraArgs...)
			want = append(want, wantBuildPackage)
			assertStringSliceEqual(t, labelLocalGoBuildArgs, want, fake.Args[0])
			assertPassThroughBeforePackage(t, fake.Args[0], tt.extraArgs)
		})
	}
}

// TestGoTestPassThroughStaysTrailing pins the deliberate asymmetry with
// "go build": "go test" keeps parsing flags after its package pattern, and
// the image's "test-only" command takes no package operand from golem, so
// pass-through arguments remain the trailing elements on both test paths.
func TestGoTestPassThroughStaysTrailing(t *testing.T) {
	extraArgs := []string{"-run", "TestFoo"}
	testArgs := []string{testArgRace}

	tests := []struct {
		name         string
		isCI         bool
		wantPattern  string
		wantTrailing []string
	}{
		{
			name:         "local-go-test-keeps-pattern-first",
			wantPattern:  "./...",
			wantTrailing: []string{"-run", "TestFoo", testArgRace},
		},
		{
			name:         "container-test-only-keeps-extra-args-last",
			isCI:         true,
			wantTrailing: []string{"-run", "TestFoo"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := mkGoModDir(t)

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:  tmp,
				BinaryName:  "testlib",
				ArtifactDir: filepath.Join(tmp, "artifacts"),
				BuildImage:  platformTestImage,
				IsCI:        tt.isCI,
				ProjectType: ProjectTypeLibrary,
				ExtraArgs:   extraArgs,
				TestArgs:    testArgs,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) == 0 {
				t.Fatal("expected at least one recorded invocation")
			}

			args := fake.Args[len(fake.Args)-1]
			start := len(args) - len(tt.wantTrailing)
			assertStringSliceEqual(t, "trailing pass-through on go test", tt.wantTrailing, args[start:])
			if tt.wantPattern == "" {
				return
			}
			if idx := indexOf(args, tt.wantPattern); idx < 0 || idx >= start {
				t.Errorf("expected package pattern %q before the pass-through args, got %v", tt.wantPattern, args)
			}
		})
	}
}

func containsEnv(s []string, v string) bool {
	return indexOf(s, v) >= 0
}

// effectiveEnvValue returns the value the process would actually see for key,
// which is the last assignment to win. The local build env is built on top of
// os.Environ(), so an ambient value may legitimately appear before the one
// golem appends; asserting on absence would fail whenever the surrounding
// environment already sets the variable (for example when the suite itself
// runs inside a cross-compiling build container).
func effectiveEnvValue(env []string, key string) string {
	prefix := key + "="
	value := ""
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			value = strings.TrimPrefix(entry, prefix)
		}
	}
	return value
}

// assertStringSliceEqual fails the test with a descriptive message if want
// and got differ, naming the comparison via label.
func assertStringSliceEqual(t *testing.T, label string, want, got []string) {
	t.Helper()
	if !slices.Equal(want, got) {
		t.Errorf("%s mismatch:\n  want %#v\n  got  %#v", label, want, got)
	}
}

// ---------------------------------------------------------------------------
// --platforms support
// ---------------------------------------------------------------------------

const (
	platformTestImage    = "test-image:latest"
	platformTestModule   = "module github.com/test/app\n\ngo 1.21\n"
	platformTestBinary   = "testapp"
	platformTestLdflags  = `-X github.com/test/app/cmd.Version=1.0.0`
	platformTestSemver   = "1.0.0"
	platformTestPull     = "missing"
	specLinuxAMD64       = "linux/amd64"
	specLinuxARM64       = "linux/arm64"
	specWindowsAMD64     = "windows/amd64"
	specWindowsARM64     = "windows/arm64"
	specDarwinARM64      = "darwin/arm64"
	labelLinuxDockerArgs = "linux/amd64 docker args"
)

// mkGoModDir creates a temporary project directory containing a go.mod.
// Every path a test writes to lives under t.TempDir().
func mkGoModDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, goModFilename), []byte(platformTestModule), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// wantGoDockerArgs renders the expected "docker run" argument slice for a
// single Go build target. The ordering is hard-coded here rather than derived
// from the implementation so a change in argument order fails the test.
// passThrough holds any caller-supplied arguments (--test-arg pairs followed
// by pass-through args), which sit after the golem-generated flags and
// before the build package operand.
func wantGoDockerArgs(projectDir string, platformEnvs []string, ciCmd, binaryName string, passThrough ...string) []string {
	args := []string{"docker", "run", "--rm", flagPull, platformTestPull, "-e", envGoToolchainAuto}
	for _, env := range platformEnvs {
		args = append(args, "-e", env)
	}
	args = append(args,
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(projectDir)),
		platformTestImage,
		flagLDFlags, platformTestLdflags,
		ciCmd, "-o", "artifacts/"+binaryName,
	)
	args = append(args, passThrough...)
	return append(args, wantBuildPackage)
}

// buildForPlatforms runs a CI BuildGoProject for the given platform specs and
// returns the recorded docker invocations.
func buildForPlatforms(t *testing.T, specs []string, skipValidation bool, mutate func(*GoBuildOptions)) *fakeRunner {
	t.Helper()
	tmp := mkGoModDir(t)
	fake, cleanup := installFakeRunner(nil)
	t.Cleanup(cleanup)

	opts := GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     platformTestBinary,
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		BuildImage:     platformTestImage,
		IsCI:           true,
		SkipValidation: skipValidation,
		Semver:         platformTestSemver,
		PullPolicy:     platformTestPull,
		Platforms:      specs,
	}
	if mutate != nil {
		mutate(&opts)
	}
	if err := BuildGoProject(opts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return fake
}

// projectDirFromArgs recovers the bind-mounted project dir from a recorded
// docker invocation so expectations can be rebuilt without threading the
// temp dir through every helper.
func projectDirFromArgs(t *testing.T, args []string) string {
	t.Helper()
	for i, arg := range args {
		if arg == flagMount && i+1 < len(args) && strings.HasSuffix(args[i+1], ",dst=/app") {
			return strings.TrimSuffix(strings.TrimPrefix(args[i+1], "type=bind,src="), ",dst=/app")
		}
	}
	t.Fatalf("no /app bind mount found in %v", args)
	return ""
}

// ciCommandFromArgs returns the container entrypoint command ("build" or
// "test") of a recorded docker invocation: the argument immediately before
// the "-o" output flag.
func ciCommandFromArgs(t *testing.T, args []string) string {
	t.Helper()
	for i, arg := range args {
		if arg == "-o" && i > 0 {
			return args[i-1]
		}
	}
	t.Fatalf("no -o flag found in %v", args)
	return ""
}

func TestParseGoPlatforms_Valid(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
		want  []GoPlatform
	}{
		{
			name:  "nil-defaults-to-linux-and-windows",
			specs: nil,
			want: []GoPlatform{
				{OS: goosLinux, Arch: goarchAMD64},
				{OS: goosWindows, Arch: goarchAMD64},
			},
		},
		{
			name:  "empty-defaults-to-linux-and-windows",
			specs: []string{},
			want: []GoPlatform{
				{OS: goosLinux, Arch: goarchAMD64},
				{OS: goosWindows, Arch: goarchAMD64},
			},
		},
		{
			name:  "single",
			specs: []string{specLinuxAMD64},
			want:  []GoPlatform{{OS: goosLinux, Arch: goarchAMD64}},
		},
		{
			name:  "order-preserved",
			specs: []string{specWindowsAMD64, specDarwinARM64, specLinuxAMD64},
			want: []GoPlatform{
				{OS: goosWindows, Arch: goarchAMD64},
				{OS: "darwin", Arch: "arm64"},
				{OS: goosLinux, Arch: goarchAMD64},
			},
		},
		{
			name:  "duplicates-removed-keeping-first-position",
			specs: []string{specLinuxAMD64, specWindowsAMD64, specLinuxAMD64},
			want: []GoPlatform{
				{OS: goosLinux, Arch: goarchAMD64},
				{OS: goosWindows, Arch: goarchAMD64},
			},
		},
		{
			name:  "whitespace-trimmed",
			specs: []string{"  linux / amd64 ", "\twindows/amd64\n"},
			want: []GoPlatform{
				{OS: goosLinux, Arch: goarchAMD64},
				{OS: goosWindows, Arch: goarchAMD64},
			},
		},
		{
			// No allowlist: every lowercase-alphanumeric component is
			// accepted, so ports Go adds after this release work without a
			// golem change.
			name:  "less-common-and-future-ports-accepted",
			specs: []string{"js/wasm", "wasip1/wasm", "linux/ppc64le", "linux/riscv64", "linux/loong64", "windows/386", "aix/ppc64"},
			want: []GoPlatform{
				{OS: "js", Arch: "wasm"},
				{OS: "wasip1", Arch: "wasm"},
				{OS: goosLinux, Arch: "ppc64le"},
				{OS: goosLinux, Arch: "riscv64"},
				{OS: goosLinux, Arch: "loong64"},
				{OS: goosWindows, Arch: "386"},
				{OS: "aix", Arch: "ppc64"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseGoPlatforms(tt.specs)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("platforms mismatch:\n  want %#v\n  got  %#v", tt.want, got)
			}
		})
	}
}

func TestParseGoPlatforms_Invalid(t *testing.T) {
	tests := []struct {
		name  string
		specs []string
	}{
		{name: "empty-entry", specs: []string{""}},
		{name: "whitespace-entry", specs: []string{"   "}},
		{name: "no-separator", specs: []string{goosLinux}},
		{name: "missing-arch", specs: []string{"linux/"}},
		{name: "missing-os", specs: []string{"/amd64"}},
		{name: "too-many-separators", specs: []string{"a/b/c"}},
		{name: "separator-only", specs: []string{platformSeparator}},
		{name: "invalid-after-valid", specs: []string{specLinuxAMD64, "windows"}},
		// Component character set. Both halves are interpolated into the
		// artifact filename, so anything but lowercase alphanumerics is
		// rejected at the CLI boundary where the message is actionable.
		{name: "backslash-in-os", specs: []string{`..\..\tmp/amd64`}},
		{name: "backslash-in-arch", specs: []string{`linux/amd64\..`}},
		{name: "dot-dot-os", specs: []string{"../amd64"}},
		{name: "dot-dot-arch", specs: []string{"linux/.."}},
		{name: "uppercase-os", specs: []string{"Linux/amd64"}},
		{name: "uppercase-arch", specs: []string{"linux/AMD64"}},
		{name: "embedded-space-os", specs: []string{"lin ux/amd64"}},
		{name: "embedded-space-arch", specs: []string{"linux/amd 64"}},
		{name: "dot-in-os", specs: []string{"li.nux/amd64"}},
		{name: "dot-in-arch", specs: []string{"linux/amd64.exe"}},
		{name: "hyphen-in-arch", specs: []string{"linux/amd-64"}},
		{name: "underscore-in-os", specs: []string{"li_nux/amd64"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseGoPlatforms(tt.specs)
			if err == nil {
				t.Fatalf("expected error for %#v, got %#v", tt.specs, got)
			}
			if !strings.Contains(err.Error(), "invalid platform") {
				t.Errorf("expected an actionable error, got %q", err.Error())
			}
		})
	}
}

func TestDefaultGoPlatformSpecs(t *testing.T) {
	want := []string{specLinuxAMD64, specWindowsAMD64}
	if got := DefaultGoPlatformSpecs(); !slices.Equal(want, got) {
		t.Errorf("default specs mismatch:\n  want %#v\n  got  %#v", want, got)
	}
}

func TestGoPlatform_String(t *testing.T) {
	if got := (GoPlatform{OS: goosLinux, Arch: "arm64"}).String(); got != specLinuxARM64 {
		t.Errorf("expected %q, got %q", specLinuxARM64, got)
	}
}

func TestPlatformBinaryName(t *testing.T) {
	tests := []struct {
		name     string
		platform GoPlatform
		want     string
	}{
		{name: "linux-amd64-unsuffixed", platform: GoPlatform{OS: goosLinux, Arch: goarchAMD64}, want: platformTestBinary},
		{name: "windows-amd64-exe", platform: GoPlatform{OS: goosWindows, Arch: goarchAMD64}, want: platformTestBinary + extWindows},
		{name: "linux-arm64-suffixed", platform: GoPlatform{OS: goosLinux, Arch: "arm64"}, want: platformTestBinary + "-linux-arm64"},
		{name: "windows-arm64-suffixed-exe", platform: GoPlatform{OS: goosWindows, Arch: "arm64"}, want: platformTestBinary + "-windows-arm64" + extWindows},
		{name: "darwin-arm64-suffixed", platform: GoPlatform{OS: "darwin", Arch: "arm64"}, want: platformTestBinary + "-darwin-arm64"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := platformBinaryName(platformTestBinary, tt.platform); got != tt.want {
				t.Errorf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestPlatformDockerEnvs(t *testing.T) {
	tests := []struct {
		name     string
		platform GoPlatform
		want     []string
	}{
		{name: "linux-amd64-emits-nothing", platform: GoPlatform{OS: goosLinux, Arch: goarchAMD64}, want: nil},
		{
			name:     "windows-amd64",
			platform: GoPlatform{OS: goosWindows, Arch: goarchAMD64},
			want:     []string{"GOOS=windows", "GOARCH=amd64", envCGODisabled},
		},
		{
			name:     "linux-arm64",
			platform: GoPlatform{OS: goosLinux, Arch: "arm64"},
			want:     []string{"GOOS=linux", "GOARCH=arm64", envCGODisabled},
		},
		{
			name:     "darwin-arm64",
			platform: GoPlatform{OS: "darwin", Arch: "arm64"},
			want:     []string{"GOOS=darwin", "GOARCH=arm64", envCGODisabled},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertStringSliceEqual(t, "platform envs", tt.want, platformDockerEnvs(tt.platform))
		})
	}
}

func TestValidatingPlatformIndex(t *testing.T) {
	linux := GoPlatform{OS: goosLinux, Arch: goarchAMD64}
	windows := GoPlatform{OS: goosWindows, Arch: goarchAMD64}
	darwin := GoPlatform{OS: "darwin", Arch: "arm64"}

	tests := []struct {
		name           string
		platforms      []GoPlatform
		skipValidation bool
		want           int
	}{
		{name: "linux-first", platforms: []GoPlatform{linux, windows}, want: 0},
		{name: "linux-not-first", platforms: []GoPlatform{windows, darwin, linux}, want: 2},
		// The build image is linux/amd64-only, so a list without it has no
		// target that can execute the test binary. Callers reach this state
		// only on the --local path or with SkipValidation, because
		// assertGoPlatformsCanValidate rejects it up front on the CI path.
		{name: "linux-absent-no-validating-target", platforms: []GoPlatform{windows, darwin}, want: -1},
		{name: "skip-validation", platforms: []GoPlatform{linux, windows}, skipValidation: true, want: -1},
		{name: "empty-list", platforms: nil, want: -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validatingPlatformIndex(tt.platforms, tt.skipValidation); got != tt.want {
				t.Errorf("expected index %d, got %d", tt.want, got)
			}
		})
	}
}

func TestGoBuildTargetFor(t *testing.T) {
	tests := []struct {
		name       string
		platform   GoPlatform
		validating bool
		wantCmd    string
		wantEnvs   []string
	}{
		{
			name:     "linux-build",
			platform: GoPlatform{OS: goosLinux, Arch: goarchAMD64},
			wantCmd:  ciCommandBuild,
		},
		{
			name:       "linux-test",
			platform:   GoPlatform{OS: goosLinux, Arch: goarchAMD64},
			validating: true,
			wantCmd:    ciCommandTest,
		},
		{
			name:     "windows-build",
			platform: GoPlatform{OS: goosWindows, Arch: goarchAMD64},
			wantCmd:  ciCommandBuild,
			wantEnvs: []string{"GOOS=windows", "GOARCH=amd64", envCGODisabled},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := goBuildTargetFor(tt.platform, tt.validating)
			if got.platform != tt.platform {
				t.Errorf("expected platform %v, got %v", tt.platform, got.platform)
			}
			if got.ciCommand != tt.wantCmd {
				t.Errorf("expected ciCommand %q, got %q", tt.wantCmd, got.ciCommand)
			}
			assertStringSliceEqual(t, "target envs", tt.wantEnvs, got.extraEnvs)
		})
	}
}

// TestBuildGoProject_DefaultPlatformsArgsUnchanged is the hard backwards
// compatibility guard for --platforms: the docker arguments generated for the
// default platform list must be byte-identical to the pre-flag linux+windows
// output, whether the default comes from an unset field or from explicitly
// passing the default specs. The expected slices are written out literally so
// they cannot drift with the implementation.
func TestBuildGoProject_DefaultPlatformsArgsUnchanged(t *testing.T) {
	tests := []struct {
		name           string
		specs          []string
		skipValidation bool
		wantLinuxCmd   string
	}{
		{name: "implicit-default-skip-validation", specs: nil, skipValidation: true, wantLinuxCmd: "build"},
		{name: "explicit-default-skip-validation", specs: DefaultGoPlatformSpecs(), skipValidation: true, wantLinuxCmd: "build"},
		{name: "implicit-default-with-validation", specs: nil, wantLinuxCmd: "test"},
		{name: "explicit-default-with-validation", specs: DefaultGoPlatformSpecs(), wantLinuxCmd: "test"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := buildForPlatforms(t, tt.specs, tt.skipValidation, nil)
			if len(fake.Args) != 2 {
				t.Fatalf("expected 2 docker invocations (linux+windows), got %d", len(fake.Args))
			}
			projectDir := projectDirFromArgs(t, fake.Args[0])

			wantLinux := []string{
				"docker", "run", "--rm", "--pull", "missing",
				"-e", envGoToolchainAuto,
				flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(projectDir)),
				platformTestImage,
				flagLDFlags, platformTestLdflags,
				tt.wantLinuxCmd, "-o", "artifacts/testapp", ".",
			}
			wantWindows := []string{
				"docker", "run", "--rm", "--pull", "missing",
				"-e", envGoToolchainAuto,
				"-e", "GOOS=windows",
				"-e", "GOARCH=amd64",
				"-e", envCGODisabled,
				flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(projectDir)),
				platformTestImage,
				flagLDFlags, platformTestLdflags,
				"build", "-o", "artifacts/testapp.exe", ".",
			}

			assertStringSliceEqual(t, labelLinuxDockerArgs, wantLinux, fake.Args[0])
			assertStringSliceEqual(t, "windows/amd64 docker args", wantWindows, fake.Args[1])
		})
	}
}

// TestBuildGoProject_SinglePlatform covers a one-entry list: a single docker
// invocation that also carries the validating "test" command.
func TestBuildGoProject_SinglePlatform(t *testing.T) {
	fake := buildForPlatforms(t, []string{specLinuxAMD64}, false, nil)
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 docker invocation, got %d", len(fake.Args))
	}
	projectDir := projectDirFromArgs(t, fake.Args[0])
	want := wantGoDockerArgs(projectDir, nil, ciCommandTest, platformTestBinary)
	assertStringSliceEqual(t, labelLinuxDockerArgs, want, fake.Args[0])
}

// TestBuildGoProject_ThreePlatforms covers a 3+ platform run, asserting the
// per-platform env flags, binary names, and build order.
func TestBuildGoProject_ThreePlatforms(t *testing.T) {
	specs := []string{specLinuxAMD64, specLinuxARM64, specWindowsARM64}
	fake := buildForPlatforms(t, specs, true, nil)
	if len(fake.Args) != 3 {
		t.Fatalf("expected 3 docker invocations, got %d", len(fake.Args))
	}
	projectDir := projectDirFromArgs(t, fake.Args[0])

	wants := [][]string{
		wantGoDockerArgs(projectDir, nil, ciCommandBuild, platformTestBinary),
		wantGoDockerArgs(projectDir, []string{"GOOS=linux", "GOARCH=arm64", envCGODisabled},
			ciCommandBuild, platformTestBinary+"-linux-arm64"),
		wantGoDockerArgs(projectDir, []string{"GOOS=windows", "GOARCH=arm64", envCGODisabled},
			ciCommandBuild, platformTestBinary+"-windows-arm64.exe"),
	}
	for i, want := range wants {
		assertStringSliceEqual(t, fmt.Sprintf("%s docker args", specs[i]), want, fake.Args[i])
	}
}

// TestBuildGoProject_ValidatingTargetSelection asserts which platform runs the
// container "test" command for a variety of platform orderings.
func TestBuildGoProject_ValidatingTargetSelection(t *testing.T) {
	tests := []struct {
		name           string
		specs          []string
		skipValidation bool
		wantCommands   []string
	}{
		{
			name:         "linux-first",
			specs:        []string{specLinuxAMD64, specWindowsAMD64},
			wantCommands: []string{ciCommandTest, ciCommandBuild},
		},
		{
			name:         "linux-last",
			specs:        []string{specWindowsAMD64, specDarwinARM64, specLinuxAMD64},
			wantCommands: []string{ciCommandBuild, ciCommandBuild, ciCommandTest},
		},
		{
			// Without linux/amd64 no target can validate; the CI path only
			// reaches the build loop at all with --skip-validation, and then
			// every target uses the plain "build" command.
			name:           "linux-absent-skip-validation-all-build",
			specs:          []string{specWindowsAMD64, specDarwinARM64},
			skipValidation: true,
			wantCommands:   []string{ciCommandBuild, ciCommandBuild},
		},
		{
			name:           "skip-validation-nobody-tests",
			specs:          []string{specWindowsAMD64, specLinuxAMD64},
			skipValidation: true,
			wantCommands:   []string{ciCommandBuild, ciCommandBuild},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := buildForPlatforms(t, tt.specs, tt.skipValidation, nil)
			if len(fake.Args) != len(tt.wantCommands) {
				t.Fatalf("expected %d docker invocations, got %d", len(tt.wantCommands), len(fake.Args))
			}
			got := make([]string, 0, len(fake.Args))
			for _, args := range fake.Args {
				got = append(got, ciCommandFromArgs(t, args))
			}
			assertStringSliceEqual(t, "ci commands", tt.wantCommands, got)
		})
	}
}

// TestBuildGoProject_InvalidPlatformsRejected asserts that a bad --platforms
// value fails before any build runs, for both project types.
func TestBuildGoProject_InvalidPlatformsRejected(t *testing.T) {
	tests := []struct {
		name        string
		projectType ProjectType
	}{
		{name: "executable", projectType: ProjectTypeExecutable},
		{name: "library", projectType: ProjectTypeLibrary},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := mkGoModDir(t)
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     platformTestBinary,
				ArtifactDir:    filepath.Join(tmp, "artifacts"),
				IsCI:           true,
				SkipValidation: true,
				ProjectType:    tt.projectType,
				Platforms:      []string{""},
			})
			if err == nil {
				t.Fatal("expected an error for an empty platform entry")
			}
			if !strings.Contains(err.Error(), "invalid platform") {
				t.Errorf("expected an actionable error, got %q", err.Error())
			}
			if len(fake.Args) != 0 {
				t.Errorf("expected no build invocations, got %d", len(fake.Args))
			}
		})
	}
}

// TestBuildGoProject_LocalUsesPlatformGoarch asserts the local (non-CI) path
// derives GOOS/GOARCH from the requested platform instead of hard-coding
// amd64, and names the output binary accordingly.
func TestBuildGoProject_LocalUsesPlatformGoarch(t *testing.T) {
	tmp := mkGoModDir(t)
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     platformTestBinary,
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           false,
		SkipValidation: true,
		Platforms:      []string{specLinuxARM64},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 local build invocation, got %d", len(fake.Args))
	}

	env := fake.Env(0)
	for _, want := range []string{envCGODisabled, "GOOS=linux", "GOARCH=arm64"} {
		if !containsEnv(env, want) {
			t.Errorf("expected %q in build env", want)
		}
	}
	if got := effectiveEnvValue(env, "GOARCH"); got != "arm64" {
		t.Errorf("expected effective GOARCH=arm64 in build env, got %q", got)
	}

	outputPath := filepath.Join(tmp, "artifacts", platformTestBinary+"-linux-arm64")
	want := []string{"go", "build", flagLDFlags, "", "-o", outputPath, "."}
	assertStringSliceEqual(t, "local go build args", want, fake.Args[0])

	wantLabel := "go build linux/arm64 " + platformTestBinary
	if len(fake.Commands) == 0 || fake.Commands[0] != wantLabel {
		t.Errorf("expected label %q, got %#v", wantLabel, fake.Commands)
	}
}

// TestBuildGoProject_CoverageRewrittenAfterValidatingTarget asserts the
// coverage rewrite still happens immediately after the validating target,
// even when linux/amd64 is not the first platform built.
func TestBuildGoProject_CoverageRewrittenAfterValidatingTarget(t *testing.T) {
	tmp := t.TempDir()
	projectDir := filepath.Join(tmp, "myproject")
	if err := os.MkdirAll(projectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, goModFilename), []byte("module myproject\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}

	artifactDir := filepath.Join(tmp, "final-artifacts")
	buildDir := filepath.Join(projectDir, "artifacts")

	// windows builds first, linux/amd64 validates second, darwin builds third.
	callCount := 0
	runner := &selectiveFileCreatingRunner{
		fakeRunner: &fakeRunner{},
		callFiles: map[int]map[string]string{
			0: {filepath.Join(buildDir, "myproject.exe"): "windows-binary"},
			1: {
				filepath.Join(buildDir, "myproject"):                    "linux-binary",
				filepath.Join(buildDir, dirTestResults, "coverage.out"): "mode: set\nmyproject/main.go:1.1,2.2 1 1\n",
			},
			2: {filepath.Join(buildDir, "myproject-darwin-arm64"): "darwin-binary"},
		},
		count: &callCount,
	}
	defer stubGuard(&Runner, taskrunner.CommandRunner(runner))()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:         projectDir,
		BinaryName:         "myproject",
		ArtifactDir:        artifactDir,
		IsCI:               true,
		Semver:             platformTestSemver,
		CoveragePathPrefix: "projects/myproject",
		Platforms:          []string{specWindowsAMD64, specLinuxAMD64, specDarwinARM64},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if callCount != 3 {
		t.Fatalf("expected 3 docker invocations, got %d", callCount)
	}

	data, err := os.ReadFile(filepath.Join(artifactDir, dirTestResults, "coverage.out"))
	if err != nil {
		t.Fatalf("coverage.out not found in final artifact dir: %v", err)
	}
	if !strings.Contains(string(data), "projects/myproject/main.go") {
		t.Errorf("expected rewritten main.go path, got: %s", data)
	}
}

// TestBuildGoProject_PlatformEnvsPrecedeCallerArgs asserts that
// platform-derived env flags never displace the pass-through channels:
// caller --env stays after golem's own -e flags and pass-through args stay
// after every golem-generated flag, immediately before the build package.
func TestBuildGoProject_PlatformEnvsPrecedeCallerArgs(t *testing.T) {
	fake := buildForPlatforms(t, []string{specDarwinARM64}, true, func(opts *GoBuildOptions) {
		opts.ExtraEnv = []string{"GOFLAGS=-mod=mod"}
		opts.ExtraArgs = []string{"-trimpath"}
	})
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 docker invocation, got %d", len(fake.Args))
	}
	projectDir := projectDirFromArgs(t, fake.Args[0])

	want := []string{
		"docker", "run", "--rm", "--pull", platformTestPull,
		"-e", envGoToolchainAuto,
		"-e", "GOOS=darwin",
		"-e", "GOARCH=arm64",
		"-e", envCGODisabled,
		"-e", "GOFLAGS=-mod=mod",
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(projectDir)),
		platformTestImage,
		flagLDFlags, platformTestLdflags,
		"build", "-o", "artifacts/testapp-darwin-arm64",
		"-trimpath", ".",
	}
	assertStringSliceEqual(t, "darwin/arm64 docker args", want, fake.Args[0])
}

// TestBuildGoProject_PlatformBuildFailureNamesPlatform asserts the wrapped
// error identifies the failing platform.
func TestBuildGoProject_PlatformBuildFailureNamesPlatform(t *testing.T) {
	tmp := mkGoModDir(t)
	_, cleanup := installFakeRunner(errors.New("boom"))
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     platformTestBinary,
		ArtifactDir:    filepath.Join(tmp, "artifacts"),
		IsCI:           true,
		SkipValidation: true,
		Platforms:      []string{specLinuxARM64},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "building linux-arm64") {
		t.Errorf("expected 'building linux-arm64' in error, got %q", err.Error())
	}
}

// ---------------------------------------------------------------------------
// Fail-fast when the requested platforms cannot validate in the build image
// ---------------------------------------------------------------------------

// toolDocker is the docker executable name as recorded in fakeRunner.Args[0].
const toolDocker = "docker"

// wantNoValidatingPlatformErr is the verbatim, user-facing message produced
// when a container build is asked to validate a platform list with no
// linux/amd64 target. Hard-coded (not rendered from errNoValidatingPlatform)
// so a change to the wording is a deliberate, visible test edit.
const wantNoValidatingPlatformErr = `cannot run tests for platforms [windows/amd64, darwin/arm64]: ` +
	`the Go build image only executes linux/amd64 binaries; ` +
	`re-run with --skip-validation to build without validating, or include "linux/amd64" in --platforms`

func TestFormatGoPlatforms(t *testing.T) {
	tests := []struct {
		name      string
		platforms []GoPlatform
		want      string
	}{
		{name: "empty", platforms: nil, want: ""},
		{name: "single", platforms: []GoPlatform{{OS: goosLinux, Arch: goarchAMD64}}, want: specLinuxAMD64},
		{
			name:      "order-preserved",
			platforms: []GoPlatform{{OS: goosWindows, Arch: goarchAMD64}, {OS: "darwin", Arch: "arm64"}},
			want:      specWindowsAMD64 + ", " + specDarwinARM64,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatGoPlatforms(tt.platforms); got != tt.want {
				t.Errorf("expected %q, got %q", tt.want, got)
			}
		})
	}
}

func TestAssertGoPlatformsCanValidate(t *testing.T) {
	linux := GoPlatform{OS: goosLinux, Arch: goarchAMD64}
	windows := GoPlatform{OS: goosWindows, Arch: goarchAMD64}
	darwin := GoPlatform{OS: "darwin", Arch: "arm64"}

	tests := []struct {
		name           string
		platforms      []GoPlatform
		isCI           bool
		skipValidation bool
		wantErr        string
	}{
		{name: "linux-first-ok", platforms: []GoPlatform{linux, windows}, isCI: true},
		{name: "linux-last-still-wins", platforms: []GoPlatform{windows, darwin, linux}, isCI: true},
		{name: "linux-absent-skip-validation-ok", platforms: []GoPlatform{windows, darwin}, isCI: true, skipValidation: true},
		{name: "linux-absent-local-ok", platforms: []GoPlatform{windows, darwin}},
		{name: "empty-list-ok", platforms: nil, isCI: true},
		{
			name:      "linux-absent-ci-rejected",
			platforms: []GoPlatform{windows, darwin},
			isCI:      true,
			wantErr:   wantNoValidatingPlatformErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := GoBuildOptions{IsCI: tt.isCI, SkipValidation: tt.skipValidation}
			err := assertGoPlatformsCanValidate(tt.platforms, opts)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			if err.Error() != tt.wantErr {
				t.Errorf("error mismatch:\n  want %q\n  got  %q", tt.wantErr, err.Error())
			}
		})
	}
}

// TestBuildGoProject_PlatformsWithoutLinuxFailFast asserts the CI executable
// path rejects a platform list that cannot validate *before* running any
// command, so users get an actionable message instead of an opaque
// "exec format error" from inside the container.
func TestBuildGoProject_PlatformsWithoutLinuxFailFast(t *testing.T) {
	tmp := mkGoModDir(t)
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:  tmp,
		BinaryName:  platformTestBinary,
		ArtifactDir: filepath.Join(tmp, "artifacts"),
		BuildImage:  platformTestImage,
		IsCI:        true,
		PullPolicy:  platformTestPull,
		Platforms:   []string{specWindowsAMD64, specDarwinARM64},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if err.Error() != wantNoValidatingPlatformErr {
		t.Errorf("error mismatch:\n  want %q\n  got  %q", wantNoValidatingPlatformErr, err.Error())
	}
	if len(fake.Commands) != 0 {
		t.Errorf("expected no command to run before failing, got %#v", fake.Commands)
	}
	if _, statErr := os.Stat(filepath.Join(tmp, "artifacts")); !os.IsNotExist(statErr) {
		t.Error("expected fail-fast before the build directory was prepared")
	}
}

// TestBuildGoProject_PlatformsWithoutLinuxAllowed covers the configurations
// that must keep working: --skip-validation, --local, and library projects
// (which run the image's "test-only" command with no GOOS/GOARCH overrides).
func TestBuildGoProject_PlatformsWithoutLinuxAllowed(t *testing.T) {
	tests := []struct {
		name           string
		isCI           bool
		skipValidation bool
		projectType    ProjectType
		wantCommands   int
	}{
		{name: "ci-skip-validation", isCI: true, skipValidation: true, wantCommands: 2},
		{name: "local-runs-tests-natively", wantCommands: 3},
		{name: "ci-library", isCI: true, projectType: ProjectTypeLibrary, wantCommands: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := mkGoModDir(t)
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:     tmp,
				BinaryName:     platformTestBinary,
				ArtifactDir:    filepath.Join(tmp, "artifacts"),
				BuildImage:     platformTestImage,
				IsCI:           tt.isCI,
				SkipValidation: tt.skipValidation,
				ProjectType:    tt.projectType,
				PullPolicy:     platformTestPull,
				Platforms:      []string{specWindowsAMD64, specDarwinARM64},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Commands) != tt.wantCommands {
				t.Fatalf("expected %d commands, got %d: %#v", tt.wantCommands, len(fake.Commands), fake.Commands)
			}
			for _, args := range fake.Args {
				if args[0] != toolDocker || !slices.Contains(args, ciCommandTest) {
					continue
				}
				t.Errorf("no target may run the container %q command: %v", ciCommandTest, args)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// --env reaches "go test" and "go vet" on the local path
// ---------------------------------------------------------------------------

// localEnvCase is one --env scenario for the local "go test" / "go vet"
// paths: how ExtraEnv is spelled, what the host provides, and what must (or
// must not) end up on the subprocess environment.
type localEnvCase struct {
	name string
	// extraEnv is the GoBuildOptions.ExtraEnv value under test.
	extraEnv []string
	// hostEnv is applied with t.Setenv before the command runs.
	hostEnv map[string]string
	// wantEnv entries must be present on the resolved command environment.
	wantEnv []string
	// wantAbsentPrefixes must not prefix any resolved environment entry.
	wantAbsentPrefixes []string
}

// localEnvCases are shared by the "go test" and "go vet" tables so both
// commands are proven to honour --env identically.
func localEnvCases() []localEnvCase {
	return []localEnvCase{
		{
			name:               "no-extra-env-leaves-host-env",
			wantAbsentPrefixes: []string{"GOLEM_TEST_ENV="},
		},
		{
			name:     "key-value-forwarded",
			extraEnv: []string{"GOLEM_TEST_ENV=on", "CGO_ENABLED=1"},
			wantEnv:  []string{"GOLEM_TEST_ENV=on", "CGO_ENABLED=1"},
		},
		{
			name:     "bare-key-inherits-from-host",
			extraEnv: []string{"GOLEM_TEST_ENV"},
			hostEnv:  map[string]string{"GOLEM_TEST_ENV": "from-host"},
			wantEnv:  []string{"GOLEM_TEST_ENV=from-host"},
		},
		{
			name:               "bare-key-omitted-when-unset",
			extraEnv:           []string{"GOLEM_UNSET_ENV"},
			wantAbsentPrefixes: []string{"GOLEM_UNSET_ENV="},
		},
	}
}

// applyHostEnv sets tt.hostEnv for the duration of the test and clears any
// variable the case expects to be absent, so a leaked value from the outer
// environment cannot mask a regression.
func applyHostEnv(t *testing.T, tt localEnvCase) {
	t.Helper()
	for key, value := range tt.hostEnv {
		t.Setenv(key, value)
	}
	for _, prefix := range tt.wantAbsentPrefixes {
		key := strings.TrimSuffix(prefix, "=")
		if _, ok := os.LookupEnv(key); ok {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatalf("unsetting %s: %v", key, err)
			}
		}
	}
}

// assertLocalEnv checks the recorded command environment against the case's
// presence and absence expectations.
func assertLocalEnv(t *testing.T, tt localEnvCase, env []string) {
	t.Helper()
	if len(env) == 0 {
		t.Fatal("expected the command environment to be set, got none")
	}
	for _, want := range tt.wantEnv {
		if !containsEnv(env, want) {
			t.Errorf("expected env to contain %q, got: %v", want, env)
		}
	}
	for _, prefix := range tt.wantAbsentPrefixes {
		for _, entry := range env {
			if strings.HasPrefix(entry, prefix) {
				t.Errorf("expected no env entry with prefix %q, found %q", prefix, entry)
			}
		}
	}
}

func TestRunGoTests_ExtraEnvReachesSubprocess(t *testing.T) {
	for _, tt := range localEnvCases() {
		t.Run(tt.name, func(t *testing.T) {
			applyHostEnv(t, tt)
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			if err := runGoTests(goTestParams{dir: t.TempDir(), extraEnv: tt.extraEnv}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertLocalEnv(t, tt, fake.Env(0))
		})
	}
}

func TestRunGoVet_ExtraEnvReachesSubprocess(t *testing.T) {
	for _, tt := range localEnvCases() {
		t.Run(tt.name, func(t *testing.T) {
			applyHostEnv(t, tt)
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			if err := runGoVet(t.TempDir(), tt.extraEnv); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertLocalEnv(t, tt, fake.Env(0))
			assertStringSliceEqual(t, "go vet args", []string{"go", "vet", "./..."}, fake.Args[0])
		})
	}
}

// TestBuildGoProject_LocalExtraEnvReachesEveryStep is the end-to-end guard
// for issue 2: on --local, --env must reach "go build", "go test", and
// "go vet" alike, matching the container path where "docker run -e" applies
// to the whole container.
func TestBuildGoProject_LocalExtraEnvReachesEveryStep(t *testing.T) {
	tests := []struct {
		name         string
		projectType  ProjectType
		wantCommands []string
	}{
		{
			name:         "executable-build-then-test",
			projectType:  ProjectTypeExecutable,
			wantCommands: []string{"go build linux/amd64 " + platformTestBinary, "go test"},
		},
		{
			name:         "library-vet-then-test",
			projectType:  ProjectTypeLibrary,
			wantCommands: []string{"go vet", "go test"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GOLEM_TEST_HOST_ENV", "from-host")
			tmp := mkGoModDir(t)
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildGoProject(GoBuildOptions{
				ProjectDir:  tmp,
				BinaryName:  platformTestBinary,
				ArtifactDir: filepath.Join(tmp, "artifacts"),
				IsCI:        false,
				ProjectType: tt.projectType,
				Platforms:   []string{specLinuxAMD64},
				ExtraEnv:    []string{"GOLEM_TEST_ENV=on", "GOLEM_TEST_HOST_ENV", "GOLEM_UNSET_ENV"},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertStringSliceEqual(t, "local commands", tt.wantCommands, fake.Commands)

			for i := range tt.wantCommands {
				assertLocalEnv(t, localEnvCase{
					wantEnv:            []string{"GOLEM_TEST_ENV=on", "GOLEM_TEST_HOST_ENV=from-host"},
					wantAbsentPrefixes: []string{"GOLEM_UNSET_ENV="},
				}, fake.Env(i))
			}
		})
	}
}
