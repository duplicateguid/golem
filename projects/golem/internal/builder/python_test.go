package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePythonMarker creates a project marker file (e.g. pyproject.toml) in dir.
func writePythonMarker(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPythonBuildOptions_ResolveDefaults(t *testing.T) {
	opts := PythonBuildOptions{ProjectDir: filepath.Join("some", "myapp")}
	opts.resolvePythonDefaults()

	if opts.ProjectName != "myapp" {
		t.Errorf("expected ProjectName 'myapp', got %q", opts.ProjectName)
	}
	expectedArtifact := filepath.Join("artifacts", "projects", "myapp")
	if opts.ArtifactDir != expectedArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", expectedArtifact, opts.ArtifactDir)
	}
	if opts.BuildImage != DefaultPythonBuildImage {
		t.Errorf("expected BuildImage %q, got %q", DefaultPythonBuildImage, opts.BuildImage)
	}
	if opts.BuildSystem != PythonBuildAuto {
		t.Errorf("expected BuildSystem 'auto', got %q", opts.BuildSystem)
	}
	if opts.PullPolicy != DefaultPullPolicy {
		t.Errorf("expected PullPolicy %q, got %q", DefaultPullPolicy, opts.PullPolicy)
	}
}

func TestResolvePythonDefaults_DerivesNameAndArtifactDir(t *testing.T) {
	tests := []struct {
		name       string
		projectDir string
	}{
		{name: "relative dir", projectDir: "myproj"},
		{name: "nested relative dir", projectDir: filepath.Join("some", "web-app")},
		{name: "current dir", projectDir: "."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := PythonBuildOptions{ProjectDir: tt.projectDir}
			opts.resolvePythonDefaults()

			if opts.ProjectName == "" || opts.ProjectName == "." {
				t.Errorf("expected non-empty ProjectName other than '.', got %q", opts.ProjectName)
			}
			wantArtifactDir := filepath.Join("artifacts", "projects", opts.ProjectName)
			if opts.ArtifactDir != wantArtifactDir {
				t.Errorf("expected ArtifactDir %q, got %q", wantArtifactDir, opts.ArtifactDir)
			}
		})
	}
}

func TestPythonBuildOptions_PreservesExplicitValues(t *testing.T) {
	opts := PythonBuildOptions{
		ProjectDir:  "/some/project",
		ProjectName: "myapp",
		ArtifactDir: "/custom/artifacts",
		BuildImage:  "custom-python:v1",
		BuildSystem: PythonBuildPoetry,
		PullPolicy:  "never",
	}
	opts.resolvePythonDefaults()

	if opts.ArtifactDir != "/custom/artifacts" {
		t.Errorf("expected ArtifactDir preserved, got %q", opts.ArtifactDir)
	}
	if opts.BuildImage != "custom-python:v1" {
		t.Errorf("expected BuildImage preserved, got %q", opts.BuildImage)
	}
	if opts.BuildSystem != PythonBuildPoetry {
		t.Errorf("expected BuildSystem preserved, got %q", opts.BuildSystem)
	}
	if opts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy preserved, got %q", opts.PullPolicy)
	}
}

func TestPythonBuildOptions_BareImageIsQualified(t *testing.T) {
	setPullRegistry(t, testPullRegistry)
	opts := PythonBuildOptions{ProjectDir: "/some/myapp", BuildImage: "team/secure/python:2-latest"}
	opts.resolvePythonDefaults()

	want := "registry.example.com/team/secure/python:2-latest"
	if opts.BuildImage != want {
		t.Errorf("expected qualified image %q, got %q", want, opts.BuildImage)
	}
}

func TestPythonBuildOptions_BuildCommands(t *testing.T) {
	tests := []struct {
		name           string
		skipValidation bool
		skipLint       bool
		output         PythonOutput
		want           string
	}{
		{name: "default validation", want: "test,lint"},
		{name: "skip lint", skipLint: true, want: "test"},
		{name: "skip all validation", skipValidation: true, want: ""},
		{name: "wheel with validation", output: PythonOutputWheel, want: "test,lint,wheel"},
		{name: "onefile skip lint", skipLint: true, output: PythonOutputOnefile, want: "test,onefile"},
		{name: "wheel only", skipValidation: true, output: PythonOutputWheel, want: "wheel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := PythonBuildOptions{
				SkipValidation: tt.skipValidation,
				SkipLint:       tt.skipLint,
				Output:         tt.output,
			}
			if got := opts.buildCommands(); got != tt.want {
				t.Errorf("buildCommands() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildPythonProject_EmptyProjectDir(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{})
	if err == nil {
		t.Fatal("expected error for empty project directory")
	}
	if !strings.Contains(err.Error(), "project directory is required") {
		t.Errorf("unexpected error message: %v", err)
	}
	if len(fake.Args) != 0 {
		t.Errorf("docker should not run when project directory is empty; got %v", fake.Args)
	}
}

func TestBuildPythonProject_SkipValidationNoOutput(t *testing.T) {
	t.Run("rejects no-op", func(t *testing.T) {
		fake, cleanup := installFakeRunner(nil)
		defer cleanup()

		err := BuildPythonProject(PythonBuildOptions{ProjectDir: t.TempDir(), SkipValidation: true})
		if err == nil {
			t.Fatal("expected error for skip validation without output")
		}
		if !strings.Contains(err.Error(), "nothing to do") {
			t.Errorf("unexpected error message: %v", err)
		}
		if len(fake.Args) != 0 {
			t.Errorf("docker should not run for no-op python build; got %v", fake.Args)
		}
	})

	t.Run("allows distributable without validation", func(t *testing.T) {
		tmp := t.TempDir()
		writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

		srcArtifacts := filepath.Join(tmp, "artifacts")
		runner := &fileCreatingRunner{
			fakeRunner: &fakeRunner{},
			files: map[string]string{
				filepath.Join(srcArtifacts, "myapp-1.0.0-py3-none-any.whl"): "wheel",
			},
		}
		orig := Runner
		Runner = runner
		defer func() { Runner = orig }()

		err := BuildPythonProject(PythonBuildOptions{
			ProjectDir:     tmp,
			ProjectName:    "myapp",
			ArtifactDir:    filepath.Join(t.TempDir(), "out"),
			SkipValidation: true,
			Output:         PythonOutputWheel,
			Semver:         "1.0.0",
		})
		if err != nil && strings.Contains(err.Error(), "nothing to do") {
			t.Fatalf("unexpected no-op guard error: %v", err)
		}
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(runner.Args) == 0 {
			t.Fatal("expected docker invocation for wheel build without validation")
		}
	})
}

func TestBuildPythonProject_UnknownOutput(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{ProjectDir: t.TempDir(), Output: PythonOutput("tarball")})
	if err == nil {
		t.Fatal("expected error for unknown Python output")
	}
	if !strings.Contains(err.Error(), "unknown output") {
		t.Errorf("unexpected error message: %v", err)
	}
	if len(fake.Args) != 0 {
		t.Errorf("docker should not run for unknown Python output; got %v", fake.Args)
	}
}

func TestValidatePythonOutput(t *testing.T) {
	tests := []struct {
		name    string
		output  PythonOutput
		wantErr string
	}{
		{name: "none", output: PythonOutputNone},
		{name: "wheel", output: PythonOutputWheel},
		{name: "onefile", output: PythonOutputOnefile},
		{name: "unknown", output: PythonOutput("tarball"), wantErr: "unknown output"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePythonOutput(tt.output)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("unexpected error message: %v", err)
			}
		})
	}
}

func TestBuildPythonProject_InvalidProjectName(t *testing.T) {
	t.Run("explicit name with space is rejected before docker", func(t *testing.T) {
		fake, cleanup := installFakeRunner(nil)
		defer cleanup()

		err := BuildPythonProject(PythonBuildOptions{ProjectDir: t.TempDir(), ProjectName: "bad name"})
		if err == nil {
			t.Fatal("expected error for invalid project name")
		}
		if !strings.Contains(err.Error(), "invalid project name") {
			t.Errorf("unexpected error message: %v", err)
		}
		if len(fake.Args) != 0 {
			t.Errorf("docker should not run for invalid project name; got %v", fake.Args)
		}
	})

	t.Run("name derived from a directory with a space is rejected", func(t *testing.T) {
		fake, cleanup := installFakeRunner(nil)
		defer cleanup()

		dir := filepath.Join(t.TempDir(), "my project")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}

		err := BuildPythonProject(PythonBuildOptions{ProjectDir: dir})
		if err == nil {
			t.Fatal("expected error for derived project name with a space")
		}
		if !strings.Contains(err.Error(), "invalid project name") {
			t.Errorf("unexpected error message: %v", err)
		}
		if len(fake.Args) != 0 {
			t.Errorf("docker should not run for invalid project name; got %v", fake.Args)
		}
	})
}

func TestValidatePythonProjectName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "simple", input: "demo"},
		{name: "pep503 chars", input: "my.pkg_1-2"},
		{name: "space", input: "bad name", wantErr: true},
		{name: "slash", input: "a/b", wantErr: true},
		{name: "parent traversal", input: "../evil", wantErr: true},
		{name: "empty", input: "", wantErr: true},
		{name: "single dot", input: ".", wantErr: true},
		{name: "double dot", input: "..", wantErr: true},
		{name: "triple dot", input: "...", wantErr: true},
		{name: "only hyphen", input: "-", wantErr: true},
		{name: "only underscore", input: "_", wantErr: true},
		{name: "only punctuation", input: "._-", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePythonProjectName(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tt.input)
				}
				if !strings.Contains(err.Error(), "invalid project name") {
					t.Errorf("unexpected error message: %v", err)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error for %q: %v", tt.input, err)
			}
		})
	}
}

func TestBuildPythonProject_DockerArgs(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		BuildSystem: PythonBuildUv,
		Output:      PythonOutputNone,
		Semver:      "1.2.3",
		BuildImage:  "test-image:latest",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Args) == 0 {
		t.Fatal("expected at least one docker invocation")
	}
	args := fake.Args[0]
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--pull always",
		"--commands test,lint",
		"--version 1.2.3",
		"--name myapp",
		"--build-system uv",
		"test-image:latest",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("docker args missing %q; got %v", want, args)
		}
	}
	if strings.Contains(joined, "--linter") {
		t.Errorf("expected no --linter when Linter is unset; got %v", args)
	}
}

func TestBuildPythonProject_LinterArg(t *testing.T) {
	tests := []struct {
		name        string
		linter      PythonLinter
		skipLint    bool
		skipValid   bool
		wantLinter  string
		wantPresent bool
	}{
		{name: "default omits flag", linter: PythonLinterDefault, wantPresent: false},
		{name: "ruff forwarded", linter: PythonLinterRuff, wantLinter: "--linter ruff", wantPresent: true},
		{name: "pylint forwarded", linter: PythonLinterPylint, wantLinter: "--linter pylint", wantPresent: true},
		{name: "not forwarded when lint skipped", linter: PythonLinterPylint, skipLint: true, wantPresent: false},
		{name: "not forwarded when validation skipped", linter: PythonLinterPylint, skipValid: true, wantPresent: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

			orig := Runner
			fake := &fakeRunner{}
			Runner = fake
			defer func() { Runner = orig }()

			output := PythonOutputNone
			artifactDir := ""
			if tt.skipValid {
				srcArtifacts := filepath.Join(tmp, "artifacts")
				Runner = &fileCreatingRunner{
					fakeRunner: fake,
					files: map[string]string{
						filepath.Join(srcArtifacts, "myapp-1.0.0-py3-none-any.whl"): "wheel",
					},
				}
				output = PythonOutputWheel
				artifactDir = filepath.Join(t.TempDir(), "out")
			}

			err := BuildPythonProject(PythonBuildOptions{
				ProjectDir:     tmp,
				ProjectName:    "myapp",
				ArtifactDir:    artifactDir,
				BuildSystem:    PythonBuildUv,
				Output:         output,
				Linter:         tt.linter,
				SkipLint:       tt.skipLint,
				SkipValidation: tt.skipValid,
				Semver:         "1.0.0",
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			joined := strings.Join(fake.Args[0], " ")
			if tt.wantPresent {
				if !strings.Contains(joined, tt.wantLinter) {
					t.Errorf("expected %q in docker args; got %v", tt.wantLinter, fake.Args[0])
				}
			} else if strings.Contains(joined, "--linter") {
				t.Errorf("expected no --linter in docker args; got %v", fake.Args[0])
			}
		})
	}
}

func TestBuildPythonProject_PytestMarkerArg(t *testing.T) {
	tests := []struct {
		name        string
		marker      string
		skipLint    bool
		skipValid   bool
		wantArg     string
		wantPresent bool
	}{
		{name: "empty omits flag", marker: "", wantPresent: false},
		{name: "marker forwarded", marker: "smoke", wantArg: "--pytest-marker smoke", wantPresent: true},
		{name: "still forwarded when lint skipped", marker: "smoke", skipLint: true, wantArg: "--pytest-marker smoke", wantPresent: true},
		{name: "not forwarded when validation skipped", marker: "smoke", skipValid: true, wantPresent: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

			orig := Runner
			fake := &fakeRunner{}
			Runner = fake
			defer func() { Runner = orig }()

			output := PythonOutputNone
			artifactDir := ""
			if tt.skipValid {
				srcArtifacts := filepath.Join(tmp, "artifacts")
				Runner = &fileCreatingRunner{
					fakeRunner: fake,
					files: map[string]string{
						filepath.Join(srcArtifacts, "myapp-1.0.0-py3-none-any.whl"): "wheel",
					},
				}
				output = PythonOutputWheel
				artifactDir = filepath.Join(t.TempDir(), "out")
			}

			err := BuildPythonProject(PythonBuildOptions{
				ProjectDir:     tmp,
				ProjectName:    "myapp",
				ArtifactDir:    artifactDir,
				BuildSystem:    PythonBuildUv,
				Output:         output,
				PytestMarker:   tt.marker,
				SkipLint:       tt.skipLint,
				SkipValidation: tt.skipValid,
				Semver:         "1.0.0",
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			joined := strings.Join(fake.Args[0], " ")
			if tt.wantPresent {
				if !strings.Contains(joined, tt.wantArg) {
					t.Errorf("expected %q in docker args; got %v", tt.wantArg, fake.Args[0])
				}
			} else if strings.Contains(joined, "--pytest-marker") {
				t.Errorf("expected no --pytest-marker in docker args; got %v", fake.Args[0])
			}
		})
	}
}

func TestBuildPythonProject_MountUsesForwardSlashes(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "requirements.txt", "requests\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	if err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		Semver:      "1.0.0",
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	args := fake.Args[0]
	for i, arg := range args {
		if arg == "--mount" && i+1 < len(args) {
			if strings.Contains(args[i+1], `\`) {
				t.Errorf("mount arg contains backslash: %q", args[i+1])
			}
			if !strings.HasPrefix(args[i+1], "type=bind,src=") {
				t.Errorf("unexpected mount format: %q", args[i+1])
			}
			return
		}
	}
	t.Error("--mount not found in docker args")
}

func TestBuildPythonProject_MissingMarker(t *testing.T) {
	tmp := t.TempDir()

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		Semver:      "1.0.0",
	})
	if err == nil {
		t.Fatal("expected error for missing project marker")
	}
	if !strings.Contains(err.Error(), "pyproject.toml or requirements.txt") {
		t.Errorf("unexpected error message: %v", err)
	}
	if len(fake.Args) != 0 {
		t.Error("docker should not run when project markers are missing")
	}
}

func TestBuildPythonProject_WheelRequiresArtifact(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	// Runner records the call but produces no artifacts.
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: true,
		Output:         PythonOutputWheel,
		Semver:         "1.0.0",
	})
	if err == nil {
		t.Fatal("expected error when wheel build produces no artifact")
	}
	if !strings.Contains(err.Error(), "no artifact") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestBuildPythonProject_OnefileArtifactPresent(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	srcArtifacts := filepath.Join(tmp, "artifacts")
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(srcArtifacts, "myapp"): "binary",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	artifactDir := filepath.Join(t.TempDir(), "out")
	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		ArtifactDir:    artifactDir,
		SkipValidation: true,
		Output:         PythonOutputOnefile,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(artifactDir, "myapp")); err != nil {
		t.Errorf("expected artifact copied to output dir: %v", err)
	}
}

func TestBuildPythonProject_TestResultsNotADistributable(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	// Only test-results produced — must NOT satisfy a wheel build.
	srcArtifacts := filepath.Join(tmp, "artifacts")
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(srcArtifacts, "test-results", "junit.xml"): "<xml/>",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		Output:      PythonOutputWheel,
		Semver:      "1.0.0",
	})
	if err == nil {
		t.Fatal("expected error: test-results is not a distributable")
	}
}

func TestHasDistributableArtifact(t *testing.T) {
	tests := []struct {
		name   string
		output PythonOutput
		files  []string
		dirs   []string
		want   bool
	}{
		{
			name:   "wheel file",
			output: PythonOutputWheel,
			files:  []string{"demo-1.0.0-py3-none-any.whl"},
			want:   true,
		},
		{
			name:   "wheel test results only",
			output: PythonOutputWheel,
			dirs:   []string{dirTestResults},
		},
		{
			name:   "wheel runtime dir only",
			output: PythonOutputWheel,
			dirs:   []string{"runtime"},
		},
		{
			name:   "wheel ignores onefile binary",
			output: PythonOutputWheel,
			files:  []string{"demo"},
		},
		{
			name:   "onefile binary",
			output: PythonOutputOnefile,
			files:  []string{"demo"},
			want:   true,
		},
		{
			name:   "onefile dirs only",
			output: PythonOutputOnefile,
			dirs:   []string{"runtime", dirTestResults},
		},
		{
			name:   "onefile ignores wheel",
			output: PythonOutputOnefile,
			files:  []string{"demo-1.0.0-py3-none-any.whl"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeArtifactTree(t, dir, tt.dirs, tt.files)

			if got := hasDistributableArtifact(dir, tt.output); got != tt.want {
				t.Errorf("hasDistributableArtifact() = %v, want %v", got, tt.want)
			}
		})
	}
}

// writeArtifactTree creates the given subdirectories and (empty-content) files
// under dir, for exercising artifact-detection helpers.
func writeArtifactTree(t *testing.T, dir string, dirs, files []string) {
	t.Helper()
	for _, name := range dirs {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("artifact"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

func TestAssertDistributableProduced_UnknownOutput(t *testing.T) {
	err := assertDistributableProduced(t.TempDir(), PythonOutput("tarball"))
	if err == nil {
		t.Fatal("expected error for unknown Python output")
	}
	if !strings.Contains(err.Error(), "unknown output") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestBuildPythonProject_RunnerError(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	_, cleanup := installFakeRunner(os.ErrPermission)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: true,
		Output:         PythonOutputWheel,
		Semver:         "1.0.0",
	})
	if err == nil {
		t.Fatal("expected error when docker runner fails")
	}
	if !strings.Contains(err.Error(), "python build failed") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestBuildPythonProject_InvalidPullPolicy(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		Semver:      "1.0.0",
		PullPolicy:  "bogus",
	})
	if err == nil {
		t.Fatal("expected error for invalid pull policy")
	}
}

func TestPythonCacheEnvArgs(t *testing.T) {
	args := pythonCacheEnvArgs()
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-e HOME=/tmp",
		"-e UV_CACHE_DIR=/tmp/uvcache",
		"-e PIP_CACHE_DIR=/tmp/pipcache",
		"-e POETRY_CACHE_DIR=/tmp/pypoetrycache",
		"-e RUFF_CACHE_DIR=/tmp/ruff_cache",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("pythonCacheEnvArgs() missing %q; got %v", want, args)
		}
	}
}

// TestBuildPythonProject_RunsAsHostUserWithCacheEnv asserts the docker
// invocation runs the hardened image as the host user and redirects HOME plus
// the Python toolchain caches to writable locations, so the build works against
// a bind mount without hitting an unwritable ~/.cache.
func TestBuildPythonProject_RunsAsHostUserWithCacheEnv(t *testing.T) {
	defer stubGuard(&getUID, func() int { return 1000 })()
	defer stubGuard(&getGID, func() int { return 1000 })()

	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		BuildSystem: PythonBuildUv,
		Output:      PythonOutputNone,
		Semver:      "1.2.3",
		BuildImage:  "test-image:latest",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Args) == 0 {
		t.Fatal("expected at least one docker invocation")
	}
	args := fake.Args[0]
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-u 1000:1000",
		"-e HOME=/tmp",
		"-e UV_CACHE_DIR=/tmp/uvcache",
		"-e PIP_CACHE_DIR=/tmp/pipcache",
		"-e POETRY_CACHE_DIR=/tmp/pypoetrycache",
		"-e RUFF_CACHE_DIR=/tmp/ruff_cache",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("docker args missing %q; got %v", want, args)
		}
	}
	// The user/cache flags must precede the image name so they apply to the
	// `docker run`, not the container's own args.
	imgIdx := indexOf(args, "test-image:latest")
	if imgIdx < 0 {
		t.Fatalf("image not found in args: %v", args)
	}
	if uidx := indexOf(args, "-u"); uidx < 0 || uidx > imgIdx {
		t.Errorf("-u flag must appear before the image; got %v", args)
	}
	if eidx := indexOf(args, "HOME=/tmp"); eidx < 0 || eidx > imgIdx {
		t.Errorf("cache env must appear before the image; got %v", args)
	}
}

// TestBuildPythonProject_NoUserFlagOnWindows asserts that when getUID/getGID
// report -1 (Windows, where Docker rejects -u) no -u flag is emitted, while the
// cache env vars are still set so the Linux container builds cleanly.
func TestBuildPythonProject_NoUserFlagOnWindows(t *testing.T) {
	defer stubGuard(&getUID, func() int { return -1 })()
	defer stubGuard(&getGID, func() int { return -1 })()

	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		BuildSystem: PythonBuildUv,
		Output:      PythonOutputNone,
		Semver:      "1.2.3",
		BuildImage:  "test-image:latest",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	args := fake.Args[0]
	joined := strings.Join(args, " ")
	if strings.Contains(joined, " -u ") {
		t.Errorf("expected no -u flag on Windows; got %v", args)
	}
	if !strings.Contains(joined, "-e HOME=/tmp") {
		t.Errorf("expected cache env even on Windows; got %v", args)
	}
}

// indexOf returns the index of the first occurrence of s in args, or -1.
func indexOf(args []string, s string) int {
	for i, a := range args {
		if a == s {
			return i
		}
	}
	return -1
}

// runPythonBuildForArgs runs BuildPythonProject with the given ExtraEnv and
// ExtraArgs and returns the captured docker run argument slice for
// assertions.
func runPythonBuildForArgs(t *testing.T, extraEnv, extraArgs []string) []string {
	t.Helper()
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:   tmp,
		ProjectName:  "myapp",
		BuildSystem:  PythonBuildUv,
		Output:       PythonOutputNone,
		Semver:       "1.2.3",
		BuildImage:   "test-image:latest",
		PytestMarker: "smoke",
		Linter:       PythonLinterRuff,
		ExtraEnv:     extraEnv,
		ExtraArgs:    extraArgs,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return fake.Args[0]
}

// TestBuildPythonProject_NoPassthroughUnchanged asserts that with no ExtraEnv
// and no ExtraArgs, the generated docker run argument slice is unchanged from
// the pre-pass-through behaviour: no trailing pass-through args, and no extra
// -e flags beyond pythonCacheEnvArgs().
func TestBuildPythonProject_NoPassthroughUnchanged(t *testing.T) {
	args := runPythonBuildForArgs(t, nil, nil)

	wantTail := []string{"--linter", "ruff", "--pytest-marker", "smoke"}
	if len(args) < len(wantTail) {
		t.Fatalf("args too short: %v", args)
	}
	gotTail := args[len(args)-len(wantTail):]
	for i, want := range wantTail {
		if gotTail[i] != want {
			t.Errorf("expected args to end with %v (no pass-through appended); got tail %v", wantTail, gotTail)
			break
		}
	}

	eCount := 0
	for _, a := range args {
		if a == "-e" {
			eCount++
		}
	}
	// pythonCacheEnvArgs() sets exactly 5 -e flags; no extra -e should appear.
	if eCount != 5 {
		t.Errorf("expected exactly 5 -e flags from pythonCacheEnvArgs(), got %d in %v", eCount, args)
	}
}

// TestBuildPythonProject_ExtraEnvOrderedAfterCacheEnv asserts a caller-supplied
// ExtraEnv entry that collides with a pythonCacheEnvArgs() key lands AFTER it
// in the docker run argument list, so the caller's value wins (Docker's last
// -e for a given key wins).
func TestBuildPythonProject_ExtraEnvOrderedAfterCacheEnv(t *testing.T) {
	args := runPythonBuildForArgs(t, []string{"HOME=/somewhere"}, nil)

	cacheIdx := indexOf(args, "HOME=/tmp")
	if cacheIdx < 0 {
		t.Fatalf("expected pythonCacheEnvArgs() HOME=/tmp in args: %v", args)
	}
	callerIdx := indexOf(args, "HOME=/somewhere")
	if callerIdx < 0 {
		t.Fatalf("expected caller HOME=/somewhere in args: %v", args)
	}
	if callerIdx < cacheIdx {
		t.Errorf("expected caller -e HOME=/somewhere (idx %d) after cache env -e HOME=/tmp (idx %d); got %v", callerIdx, cacheIdx, args)
	}
}

// TestBuildPythonProject_ExtraEnvAndArgs covers single/multiple --env values
// (including a value containing a comma), and that ExtraArgs land after
// --linter and --pytest-marker.
func TestBuildPythonProject_ExtraEnvAndArgs(t *testing.T) {
	tests := []struct {
		name      string
		extraEnv  []string
		extraArgs []string
	}{
		{
			name:     "single env",
			extraEnv: []string{"FOO=bar"},
		},
		{
			name:     "multiple env",
			extraEnv: []string{"FOO=bar", "BAZ=qux"},
		},
		{
			name:     "env value with comma survives intact",
			extraEnv: []string{"GOFLAGS=-mod=mod,-x"},
		},
		{
			name:      "extra args after linter and pytest-marker",
			extraArgs: []string{"--pytest-arg", "-x"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := runPythonBuildForArgs(t, tt.extraEnv, tt.extraArgs)
			joined := strings.Join(args, " ")

			for _, e := range tt.extraEnv {
				want := "-e " + e
				if !strings.Contains(joined, want) {
					t.Errorf("expected %q in docker args; got %v", want, args)
				}
			}

			if len(tt.extraArgs) > 0 {
				linterIdx := indexOf(args, "--linter")
				markerIdx := indexOf(args, "--pytest-marker")
				firstExtraIdx := indexOf(args, tt.extraArgs[0])
				if firstExtraIdx < linterIdx || firstExtraIdx < markerIdx {
					t.Errorf("expected extra args after --linter/--pytest-marker; got %v", args)
				}
				tail := args[len(args)-len(tt.extraArgs):]
				for i, want := range tt.extraArgs {
					if tail[i] != want {
						t.Errorf("expected extra args %v at end of docker args; got tail %v", tt.extraArgs, tail)
						break
					}
				}
			}
		})
	}
}

// TestBuildPythonProject_InvalidExtraEnvRejected asserts a malformed ExtraEnv
// entry fails fast before any Docker work runs.
func TestBuildPythonProject_InvalidExtraEnvRejected(t *testing.T) {
	tmp := t.TempDir()
	writePythonMarker(t, tmp, "pyproject.toml", "[project]\nname = 'myapp'\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildPythonProject(PythonBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		BuildSystem: PythonBuildUv,
		Output:      PythonOutputNone,
		Semver:      "1.2.3",
		ExtraEnv:    []string{"1BAD=value"},
	})
	if err == nil {
		t.Fatal("expected error for invalid ExtraEnv entry")
	}
	if len(fake.Commands) != 0 {
		t.Errorf("expected no docker invocation for invalid ExtraEnv; got %v", fake.Commands)
	}
}
