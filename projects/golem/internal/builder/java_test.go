package builder

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestJavaBuildOptions_ResolveDefaults(t *testing.T) {
	opts := JavaBuildOptions{
		ProjectDir:  "/some/project",
		ProjectName: "myapp",
	}
	opts.resolveJavaDefaults()

	expectedArtifact := filepath.Join("artifacts", "projects", "myapp")
	if opts.ArtifactDir != expectedArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", expectedArtifact, opts.ArtifactDir)
	}
	if opts.BuildImage != DefaultJavaBuildImage {
		t.Errorf("expected BuildImage %q, got %q", DefaultJavaBuildImage, opts.BuildImage)
	}
	if opts.ContainerMountDir != DefaultJavaContainerMountDir {
		t.Errorf("expected ContainerMountDir %q, got %q", DefaultJavaContainerMountDir, opts.ContainerMountDir)
	}
}

func TestJavaBuildOptions_PreservesExplicitValues(t *testing.T) {
	opts := JavaBuildOptions{
		ProjectDir:        "/some/project",
		ProjectName:       "myapp",
		ArtifactDir:       "/custom/artifacts",
		BuildImage:        "custom-maven:v1",
		ContainerMountDir: "/custom/mount",
	}
	opts.resolveJavaDefaults()

	if opts.ArtifactDir != "/custom/artifacts" {
		t.Errorf("expected ArtifactDir to remain '/custom/artifacts', got %q", opts.ArtifactDir)
	}
	if opts.BuildImage != "custom-maven:v1" {
		t.Errorf("expected BuildImage to remain 'custom-maven:v1', got %q", opts.BuildImage)
	}
	if opts.ContainerMountDir != "/custom/mount" {
		t.Errorf("expected ContainerMountDir to remain '/custom/mount', got %q", opts.ContainerMountDir)
	}
}

func TestJavaBuildOptions_DerivesProjectNameFromProjectDir(t *testing.T) {
	opts := JavaBuildOptions{
		ProjectDir: "/some/project/myservice",
	}
	opts.resolveJavaDefaults()

	if opts.ProjectName != "myservice" {
		t.Errorf("expected ProjectName 'myservice', got %q", opts.ProjectName)
	}
	expectedArtifact := filepath.Join("artifacts", "projects", "myservice")
	if opts.ArtifactDir != expectedArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", expectedArtifact, opts.ArtifactDir)
	}
}

func TestJavaBuildOptions_EmptyProjectDirAndName(t *testing.T) {
	opts := JavaBuildOptions{}
	opts.resolveJavaDefaults()

	if opts.ProjectName != "" {
		t.Errorf("expected ProjectName to remain empty, got %q", opts.ProjectName)
	}
	if opts.ArtifactDir != "" {
		t.Errorf("expected ArtifactDir to remain empty, got %q", opts.ArtifactDir)
	}
}

func TestJavaBuildOptions_DotProjectDir(t *testing.T) {
	opts := JavaBuildOptions{
		ProjectDir: ".",
	}
	opts.resolveJavaDefaults()

	abs, _ := filepath.Abs(".")
	expected := filepath.Base(abs)
	if opts.ProjectName != expected {
		t.Errorf("expected ProjectName %q from Abs(\".\"), got %q", expected, opts.ProjectName)
	}
	if opts.ProjectName == "." {
		t.Error("ProjectName should not be '.' — filepath.Abs should resolve it")
	}
}

func TestBuildJavaProject_MissingPomXml(t *testing.T) {
	tmp := t.TempDir()
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error for missing pom.xml")
	}

	if len(fake.Commands) != 0 {
		t.Errorf("expected no commands to be run, got %v", fake.Commands)
	}
}

func TestBuildJavaProject_CIBuild(t *testing.T) {
	tmp := t.TempDir()
	// Create pom.xml
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// In CI mode, Spotless is skipped, only maven build runs
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (maven build), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "maven build myapp" {
		t.Errorf("expected command 'maven build myapp', got %q", fake.Commands[0])
	}
}

func TestBuildJavaProject_LocalBuildWithSpotless(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		IsCI:           false,
		SkipValidation: false,
		Semver:         "1.0.0",
		M2Home:         "/home/user/.m2",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Local mode with M2Home: spotless + maven build
	if len(fake.Commands) != 2 {
		t.Fatalf("expected 2 commands (spotless + maven), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "spotless:apply" {
		t.Errorf("expected first command 'spotless:apply', got %q", fake.Commands[0])
	}
	if fake.Commands[1] != "maven build myapp" {
		t.Errorf("expected second command 'maven build myapp', got %q", fake.Commands[1])
	}
}

func TestBuildJavaProject_LocalBuildNoM2Home(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		IsCI:           false,
		SkipValidation: false,
		Semver:         "1.0.0",
		M2Home:         "", // no M2_HOME
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// No M2_HOME: spotless is skipped, only maven build
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (maven only, spotless skipped), got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestBuildJavaProject_LibraryCIBuild(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "mylib",
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
		ProjectType:    ProjectTypeLibrary,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Library CI build still uses the same Maven package goal
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (maven build), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "maven build mylib" {
		t.Errorf("expected command 'maven build mylib', got %q", fake.Commands[0])
	}
}

func TestBuildJavaProject_LibrarySkipValidation(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "mylib",
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0",
		ProjectType:    ProjectTypeLibrary,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Library with skip-validation still runs the same Maven build with -DskipTests
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (maven build), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "maven build mylib" {
		t.Errorf("expected command 'maven build mylib', got %q", fake.Commands[0])
	}
}

func TestBuildJavaProject_ExecutableDefaultBehavior(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		IsCI:           true,
		SkipValidation: false,
		Semver:         "1.0.0",
		ProjectType:    ProjectTypeExecutable,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Executable uses the same package goal — behavior unchanged
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (maven build), got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "maven build myapp" {
		t.Errorf("expected command 'maven build myapp', got %q", fake.Commands[0])
	}
}

func TestBuildJavaProject_SpotlessFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(errors.New("spotless check failed"))
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        false,
		Semver:      "1.0.0",
		M2Home:      "/home/user/.m2",
	})

	if err == nil {
		t.Fatal("expected error from spotless failure")
	}
	if !strings.Contains(err.Error(), "spotless formatting failed") {
		t.Errorf("expected 'spotless formatting failed' in error, got %q", err.Error())
	}
}

func TestBuildJavaProject_WithBuildArgs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		BuildArgs:   "-Dsome.property=true -Pprofile",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}
	if fake.Commands[0] != "maven build myapp" {
		t.Errorf("expected command 'maven build myapp', got %q", fake.Commands[0])
	}
}

func TestBuildJavaProject_CIWithM2Home(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		M2Home:      "/home/user/.m2",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// CI mode: only maven build, no spotless
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command (maven build), got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestBuildJavaProject_MissingPomXml_ErrorMessage(t *testing.T) {
	tmp := t.TempDir()
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error for missing pom.xml")
	}
	if !strings.Contains(err.Error(), "pom.xml") {
		t.Errorf("expected error to mention 'pom.xml', got %q", err.Error())
	}
	if !strings.Contains(err.Error(), tmp) {
		t.Errorf("expected error to mention project dir, got %q", err.Error())
	}
}

func TestJavaBuildOptions_HasProjectType(t *testing.T) {
	opts := JavaBuildOptions{
		ProjectDir:  "/some/dir",
		ProjectName: "myapp",
		ProjectType: ProjectTypeLibrary,
	}
	if opts.ProjectType != ProjectTypeLibrary {
		t.Errorf("expected ProjectType to be %q, got %q", ProjectTypeLibrary, opts.ProjectType)
	}

	opts.ProjectType = ProjectTypeExecutable
	if opts.ProjectType != ProjectTypeExecutable {
		t.Errorf("expected ProjectType to be %q, got %q", ProjectTypeExecutable, opts.ProjectType)
	}
}

func TestBuildJavaProject_CopiesArtifacts(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	// The runner simulates the build creating artifacts inside the project dir
	srcArtifacts := filepath.Join(tmp, "artifacts")
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(srcArtifacts, "myapp.jar"):             "jar-content",
			filepath.Join(srcArtifacts, "lib", "dependency.jar"): "dep-content",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	artifactDir := filepath.Join(t.TempDir(), "output")

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		ArtifactDir: artifactDir,
		IsCI:        true,
		Semver:      "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify artifacts were copied
	data, err := os.ReadFile(filepath.Join(artifactDir, "myapp.jar"))
	if err != nil {
		t.Fatalf("expected myapp.jar in artifact dir: %v", err)
	}
	if string(data) != "jar-content" {
		t.Errorf("expected 'jar-content', got %q", string(data))
	}

	data, err = os.ReadFile(filepath.Join(artifactDir, "lib", "dependency.jar"))
	if err != nil {
		t.Fatalf("expected lib/dependency.jar in artifact dir: %v", err)
	}
	if string(data) != "dep-content" {
		t.Errorf("expected 'dep-content', got %q", string(data))
	}
}

func TestBuildJavaProject_NoArtifactsDirSkipsCopy(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	artifactDir := filepath.Join(t.TempDir(), "output")

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		ArtifactDir: artifactDir,
		IsCI:        true,
		Semver:      "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// No artifacts dir created by the build → artifact dir should not exist
	if _, err := os.Stat(artifactDir); !os.IsNotExist(err) {
		t.Errorf("expected artifact dir to not exist when no artifacts produced, got: %v", err)
	}
}

// argCapturingRunner records both labels and the full exec.Cmd args.
type argCapturingRunner struct {
	mu       sync.Mutex
	Err      error
	Commands []string
	CmdArgs  [][]string // Args from each exec.Cmd (includes program name)
}

func (r *argCapturingRunner) RunCmd(label string, cmd *exec.Cmd) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Commands = append(r.Commands, label)
	r.CmdArgs = append(r.CmdArgs, cmd.Args)
	if r.Err == nil {
		createStubOutput(cmd)
	}
	return r.Err
}

func installArgCapturingRunner() (*argCapturingRunner, func()) {
	orig := Runner
	r := &argCapturingRunner{}
	Runner = r
	return r, func() { Runner = orig }
}

func TestBuildJavaProject_DockerArgs_Package(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "ipsec-operator",
		IsCI:        true,
		Semver:      "1.0.0-alpha.1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.CmdArgs) != 1 {
		t.Fatalf("expected 1 command, got %d", len(fake.CmdArgs))
	}

	args := fake.CmdArgs[0] // includes "docker" as args[0]
	// Verify --version and --name are separate args passed to the container entrypoint
	assertContainsArgPair(t, args, "--version", "1.0.0-alpha.1")
	assertContainsArgPair(t, args, "--name", "ipsec-operator")
	assertContainsArg(t, args, "package")
	assertNotContainsArg(t, args, "-DskipTests,package")
}

func TestBuildJavaProject_DockerArgs_SkipValidation(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "ipsec-operator",
		IsCI:           true,
		SkipValidation: true,
		Semver:         "2.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.CmdArgs[0]
	assertContainsArgPair(t, args, "--version", "2.0.0")
	assertContainsArgPair(t, args, "--name", "ipsec-operator")
	assertContainsArg(t, args, "-DskipTests,package")
}

func TestBuildJavaProject_DockerArgs_WithBuildArgs(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		BuildArgs:   "-Dsome.property=true -Pprofile",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.CmdArgs[0]
	assertContainsArgPair(t, args, "--version", "1.0.0")
	assertContainsArgPair(t, args, "--name", "myapp")
	assertContainsArg(t, args, "-Dsome.property=true")
	assertContainsArg(t, args, "-Pprofile")
}

func TestBuildJavaProject_DockerArgs_M2Mount(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		M2Home:      "/home/user/.m2",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.CmdArgs[0]
	// M2 mount should be present as a separate --mount arg
	found := false
	for _, a := range args {
		if strings.Contains(a, "/home/user/.m2") && strings.Contains(a, "type=bind") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected M2 mount arg containing '/home/user/.m2', args: %v", args)
	}
}

func TestBuildJavaProject_DockerArgs_NoM2Mount(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		M2Home:      "",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.CmdArgs[0]
	for _, a := range args {
		if strings.Contains(a, "/app/.m2") {
			t.Errorf("unexpected M2 mount arg when M2Home is empty, args: %v", args)
			break
		}
	}
}

func TestBuildJavaProject_DockerArgs_ArgsAreSeparate(t *testing.T) {
	// Regression test: --version and --name must be separate elements,
	// not concatenated into a single string that gets passed as one arg.
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "ipsec-operator",
		IsCI:           true,
		SkipValidation: true,
		Semver:         "1.0.0-alpha.133.h7e76425",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.CmdArgs[0]
	// Ensure no single arg contains both "--version" and "--name"
	for _, a := range args {
		if strings.Contains(a, "--version") && strings.Contains(a, "--name") {
			t.Errorf("found concatenated arg %q; --version and --name must be separate args", a)
		}
	}

	// Verify the image comes before the container entrypoint args
	imageIdx := -1
	for i, a := range args {
		if a == DefaultJavaBuildImage {
			imageIdx = i
			break
		}
	}
	if imageIdx < 0 {
		t.Fatalf("build image %q not found in args: %v", DefaultJavaBuildImage, args)
	}

	// Everything after the image should be container entrypoint args
	entrypointArgs := args[imageIdx+1:]
	expected := []string{"-DskipTests,package", "--version", "1.0.0-alpha.133.h7e76425", "--name", "ipsec-operator"}
	if len(entrypointArgs) != len(expected) {
		t.Fatalf("expected entrypoint args %v, got %v", expected, entrypointArgs)
	}
	for i, e := range expected {
		if entrypointArgs[i] != e {
			t.Errorf("entrypoint arg[%d]: expected %q, got %q", i, e, entrypointArgs[i])
		}
	}
}

// helpers

func assertContainsArgPair(t *testing.T, args []string, flag, value string) {
	t.Helper()
	for i, a := range args {
		if a == flag {
			if i+1 < len(args) && args[i+1] == value {
				return
			}
			t.Errorf("found %q but next arg is %q, expected %q", flag, args[i+1], value)
			return
		}
	}
	t.Errorf("flag %q not found in args: %v", flag, args)
}

func assertContainsArg(t *testing.T, args []string, want string) {
	t.Helper()
	for _, a := range args {
		if a == want {
			return
		}
	}
	t.Errorf("arg %q not found in args: %v", want, args)
}

func assertNotContainsArg(t *testing.T, args []string, unwanted string) {
	t.Helper()
	for _, a := range args {
		if a == unwanted {
			t.Errorf("unexpected arg %q found in args: %v", unwanted, args)
			return
		}
	}
}

// TestBuildJavaProject_MountArgsUseForwardSlashes verifies that all --mount values
// passed to docker by BuildJavaProject contain only forward slashes in the src= segment.
// On Windows, filepath.ToSlash converts backslashes; this table-driven test covers
// both the project dir mount and the optional M2 home mount.
func TestBuildJavaProject_MountArgsUseForwardSlashes(t *testing.T) {
	tests := []struct {
		name       string
		m2Home     string
		wantMounts int
	}{
		{"with M2Home two mounts", filepath.Join("some", "users", "test", ".m2"), 2},
		{"without M2Home one mount", "", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installArgCapturingRunner()
			defer cleanup()

			err := BuildJavaProject(JavaBuildOptions{
				ProjectDir:  tmp,
				ProjectName: "myapp",
				IsCI:        true,
				Semver:      "1.0.0",
				BuildImage:  "test-image:latest",
				M2Home:      tt.m2Home,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(fake.CmdArgs) == 0 {
				t.Fatal("expected at least one command to be recorded")
			}

			args := fake.CmdArgs[0]
			mountCount := 0
			for i, arg := range args {
				if arg == "--mount" && i+1 < len(args) {
					mountCount++
					mountVal := args[i+1]
					if strings.Contains(mountVal, `\`) {
						t.Errorf("mount[%d]: arg contains backslash, want forward slashes only: %q", mountCount, mountVal)
					}
					if !strings.HasPrefix(mountVal, "type=bind,src=") {
						t.Errorf("mount[%d]: arg has unexpected format: %q", mountCount, mountVal)
					}
				}
			}
			if mountCount != tt.wantMounts {
				t.Errorf("expected %d --mount flag(s), got %d (args: %v)", tt.wantMounts, mountCount, args)
			}
		})
	}
}

func TestJavaBuildOptions_QualifiesUnqualifiedBuildImage(t *testing.T) {
	setPullRegistry(t, testPullRegistry)
	opts := JavaBuildOptions{
		ProjectDir:  "/some/project",
		ProjectName: "myapp",
		BuildImage:  "team/secure/maven:2-latest-dev",
	}
	opts.resolveJavaDefaults()

	want := "registry.example.com/team/secure/maven:2-latest-dev"
	if opts.BuildImage != want {
		t.Errorf("expected BuildImage %q, got %q", want, opts.BuildImage)
	}
}

func TestJavaBuildOptions_PreservesQualifiedBuildImage(t *testing.T) {
	opts := JavaBuildOptions{
		ProjectDir:  "/some/project",
		ProjectName: "myapp",
		BuildImage:  "registry.example.com/team/secure/maven:2-latest-dev",
	}
	opts.resolveJavaDefaults()

	want := "registry.example.com/team/secure/maven:2-latest-dev"
	if opts.BuildImage != want {
		t.Errorf("expected BuildImage %q, got %q", want, opts.BuildImage)
	}
}

func TestJavaBuildOptions_PullPolicyDefaultsToAlways(t *testing.T) {
	opts := JavaBuildOptions{ProjectDir: "/some/project", ProjectName: "myapp"}
	opts.resolveJavaDefaults()

	if opts.PullPolicy != DefaultPullPolicy {
		t.Errorf("expected PullPolicy %q, got %q", DefaultPullPolicy, opts.PullPolicy)
	}
}

func TestJavaBuildOptions_PreservesExplicitPullPolicy(t *testing.T) {
	opts := JavaBuildOptions{ProjectDir: "/some/project", ProjectName: "myapp", PullPolicy: "never"}
	opts.resolveJavaDefaults()

	if opts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy %q, got %q", "never", opts.PullPolicy)
	}
}

func TestBuildJavaProject_PullPolicyInDockerArgs(t *testing.T) {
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
			if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildJavaProject(JavaBuildOptions{
				ProjectDir:     tmp,
				ProjectName:    "myapp",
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

// TestBuildJavaProject_DockerArgs_BaselineUnchanged is the critical
// regression test: with no ExtraArgs and no ExtraEnv, the generated docker
// run argument slice must be byte-identical to the pre-pass-through
// behaviour (no stray -e flags, no extra trailing args).
func TestBuildJavaProject_DockerArgs_BaselineUnchanged(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		BuildImage:  "test-image:latest",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{
		"docker", "run", "--rm", "--pull", DefaultPullPolicy,
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=%s", filepath.ToSlash(tmp), DefaultJavaContainerMountDir),
		qualifyBuildImage("test-image:latest"),
		"package", "--version", "1.0.0", "--name", "myapp",
	}

	got := fake.CmdArgs[0]
	if len(got) != len(want) {
		t.Fatalf("expected %d args, got %d: %v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("arg[%d]: expected %q, got %q (full args: %v)", i, want[i], got[i], got)
		}
	}
}

// assertContainsAllArgPairs verifies that args contains, for each entry in
// want, at least one occurrence of flag followed immediately by that value.
// Unlike assertContainsArgPair, this checks every occurrence of flag rather
// than stopping at the first one, which matters for repeated flags like -e.
func assertContainsAllArgPairs(t *testing.T, args []string, flag string, want ...string) {
	t.Helper()
	for _, w := range want {
		found := false
		for i, a := range args {
			if a == flag && i+1 < len(args) && args[i+1] == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected %q %q in args: %v", flag, w, args)
		}
	}
}

// TestBuildJavaProject_DockerArgs_EnvOrdering verifies caller --env entries
// are rendered as -e flags after golem's own flags (the m2 mount) and
// before the project mount/image, and that extra args land after
// --build-args in containerArgs.
func TestBuildJavaProject_DockerArgs_EnvOrdering(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installArgCapturingRunner()
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
		M2Home:      "/home/user/.m2",
		BuildArgs:   "-Pprofile",
		ExtraArgs:   []string{"-DskipITs"},
		ExtraEnv:    []string{"MAVEN_OPTS=-Xmx2g", "OTHER=1,2"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.CmdArgs[0]

	// -e flags must appear after the m2 --mount and before the project --mount.
	m2MountIdx := lastIndexOfArgPair(args, "--mount", "/home/user/.m2")
	firstEnvIdx := indexOfArg(args, "-e")
	projectMountIdx := lastIndexOfArgPair(args, "--mount", tmp)
	if m2MountIdx == -1 || firstEnvIdx == -1 || projectMountIdx == -1 {
		t.Fatalf("expected to find m2 mount, -e flag and project mount in args: %v", args)
	}
	if !(m2MountIdx < firstEnvIdx && firstEnvIdx < projectMountIdx) {
		t.Errorf("expected order m2-mount(%d) < -e(%d) < project-mount(%d), args: %v", m2MountIdx, firstEnvIdx, projectMountIdx, args)
	}
	assertContainsAllArgPairs(t, args, "-e", "MAVEN_OPTS=-Xmx2g", "OTHER=1,2")

	// extra args must be last in containerArgs (after -Pprofile).
	profileIdx := indexOfArg(args, "-Pprofile")
	extraIdx := indexOfArg(args, "-DskipITs")
	if profileIdx == -1 || extraIdx == -1 || extraIdx <= profileIdx {
		t.Errorf("expected -DskipITs to appear after -Pprofile, args: %v", args)
	}
	if args[len(args)-1] != "-DskipITs" {
		t.Errorf("expected -DskipITs to be the last arg, args: %v", args)
	}
}

func TestBuildJavaProject_ExtraEnv(t *testing.T) {
	tests := []struct {
		name    string
		env     []string
		wantErr string
		want    [][2]string // flag/value pairs expected as -e entries
	}{
		{
			name: "single-env",
			env:  []string{"FOO=bar"},
			want: [][2]string{{"-e", "FOO=bar"}},
		},
		{
			name: "multiple-env",
			env:  []string{"FOO=bar", "BAZ=qux"},
			want: [][2]string{{"-e", "FOO=bar"}, {"-e", "BAZ=qux"}},
		},
		{
			name: "env-value-with-comma",
			env:  []string{"FLAGS=-mod=mod,-x"},
			want: [][2]string{{"-e", "FLAGS=-mod=mod,-x"}},
		},
		{
			name:    "invalid-env-rejected",
			env:     []string{"1BAD=oops"},
			wantErr: "invalid environment variable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installArgCapturingRunner()
			defer cleanup()

			err := BuildJavaProject(JavaBuildOptions{
				ProjectDir:  tmp,
				ProjectName: "myapp",
				IsCI:        true,
				Semver:      "1.0.0",
				ExtraEnv:    tt.env,
			})

			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			args := fake.CmdArgs[0]
			wantValues := make([]string, len(tt.want))
			for i, pair := range tt.want {
				wantValues[i] = pair[1]
			}
			assertContainsAllArgPairs(t, args, "-e", wantValues...)
		})
	}
}

func TestBuildJavaProject_ExtraArgs(t *testing.T) {
	tests := []struct {
		name        string
		buildArgs   string
		extraArgs   []string
		wantLastArg string
	}{
		{
			name:        "passthrough-args-present",
			extraArgs:   []string{"-DskipITs", "-q"},
			wantLastArg: "-q",
		},
		{
			name:        "dash-dash-with-nothing-after",
			extraArgs:   nil,
			wantLastArg: "myapp", // last arg from --name when no extras given
		},
		{
			name:        "build-args-and-extra-args-together",
			buildArgs:   "-Pprofile",
			extraArgs:   []string{"-DskipITs"},
			wantLastArg: "-DskipITs",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project/>"), 0644); err != nil {
				t.Fatal(err)
			}

			fake, cleanup := installArgCapturingRunner()
			defer cleanup()

			err := BuildJavaProject(JavaBuildOptions{
				ProjectDir:  tmp,
				ProjectName: "myapp",
				IsCI:        true,
				Semver:      "1.0.0",
				BuildArgs:   tt.buildArgs,
				ExtraArgs:   tt.extraArgs,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			args := fake.CmdArgs[0]
			if got := args[len(args)-1]; got != tt.wantLastArg {
				t.Errorf("expected last arg %q, got %q (args: %v)", tt.wantLastArg, got, args)
			}
			if tt.buildArgs != "" && len(tt.extraArgs) > 0 {
				profileIdx := indexOfArg(args, "-Pprofile")
				extraIdx := indexOfArg(args, tt.extraArgs[0])
				if profileIdx == -1 || extraIdx == -1 || extraIdx <= profileIdx {
					t.Errorf("expected build-args to precede extra args, args: %v", args)
				}
			}
		})
	}
}

// indexOfArg returns the index of the first occurrence of want in args, or -1.
func indexOfArg(args []string, want string) int {
	for i, a := range args {
		if a == want {
			return i
		}
	}
	return -1
}

// lastIndexOfArgPair returns the index of the last occurrence of flag whose
// following value contains substr, or -1.
func lastIndexOfArgPair(args []string, flag, substr string) int {
	last := -1
	for i, a := range args {
		if a == flag && i+1 < len(args) && strings.Contains(args[i+1], substr) {
			last = i
		}
	}
	return last
}
