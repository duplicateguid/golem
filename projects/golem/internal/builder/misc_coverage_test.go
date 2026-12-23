package builder

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── dotnet.go ──────────────────────────────────────────────────────────────

// TestParseDotnetBuildConfig_ReadError covers the non-ErrNotExist read failure
// by making the config path a directory (EISDIR).
func TestParseDotnetBuildConfig_ReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "project-build-config.yaml"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	_, err := ParseDotnetBuildConfig(dir)
	if err == nil {
		t.Fatal("ParseDotnetBuildConfig() error = nil, want a read failure")
	}
	if !strings.Contains(err.Error(), "reading project-build-config.yaml") {
		t.Errorf("ParseDotnetBuildConfig() error = %v, want it to mention reading the config", err)
	}
}

// TestBuildDotnetProject_InvalidPullPolicy covers the ValidatePullPolicy error
// branch.
func TestBuildDotnetProject_InvalidPullPolicy(t *testing.T) {
	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir: t.TempDir(),
		PullPolicy: "bogus-policy",
	})
	if err == nil {
		t.Fatal("BuildDotnetProject() error = nil, want an invalid pull policy error")
	}
}

// TestBuildDotnetProject_GlobError covers the filepath.Glob failure branch,
// reached when the project directory path contains an unterminated character
// class ("[").
func TestBuildDotnetProject_GlobError(t *testing.T) {
	base := t.TempDir()
	weird := filepath.Join(base, "weird[")
	if err := os.MkdirAll(weird, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir: weird,
		Semver:     "1.0.0",
	})
	if err == nil {
		t.Fatal("BuildDotnetProject() error = nil, want a glob failure")
	}
	if !strings.Contains(err.Error(), "searching for .sln files") {
		t.Errorf("BuildDotnetProject() error = %v, want it to mention searching for .sln files", err)
	}
}

// TestBuildDotnetProject_ConfigReadError covers the branch that returns a
// ParseDotnetBuildConfig error that is not ErrBuildConfigNotFound. A .sln
// exists but the config path is a directory.
func TestBuildDotnetProject_ConfigReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "App.sln"), []byte("solution"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "project-build-config.yaml"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir: dir,
		Semver:     "1.0.0",
	})
	if err == nil {
		t.Fatal("BuildDotnetProject() error = nil, want a config read failure")
	}
	if !strings.Contains(err.Error(), "reading project-build-config.yaml") {
		t.Errorf("BuildDotnetProject() error = %v, want it to mention reading the config", err)
	}
}

// TestBuildDotnetProject_CopyArtifactsError covers the copyBuildArtifacts
// failure branch after a successful (faked) build.
func TestBuildDotnetProject_CopyArtifactsError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "App.sln"), []byte("solution"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "project-build-config.yaml"),
		[]byte("publish:\n  - project: App/App.csproj\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	base := &fakeRunner{}
	fcr := &fileCreatingRunner{
		fakeRunner: base,
		files: map[string]string{
			filepath.Join(dir, "artifacts", "App.dll"): "binary",
		},
	}
	orig := Runner
	Runner = fcr
	t.Cleanup(func() { Runner = orig })

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     dir,
		ProjectName:    "app",
		ArtifactDir:    blockedPath(t, "out"),
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err == nil {
		t.Fatal("BuildDotnetProject() error = nil, want a copyBuildArtifacts failure")
	}
	if !strings.Contains(err.Error(), "artifact directory") {
		t.Errorf("BuildDotnetProject() error = %v, want it to mention the artifact directory", err)
	}
}

// ── project_type.go ────────────────────────────────────────────────────────

func TestHasPackageMain_Coverage(t *testing.T) {
	t.Run("open error returns false", func(t *testing.T) {
		if hasPackageMain(filepath.Join(t.TempDir(), "absent.go")) {
			t.Error("hasPackageMain() = true, want false when the file cannot be opened")
		}
	})

	t.Run("no package clause returns false", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "x.go")
		if err := os.WriteFile(path, []byte("// only comments\n\n/* block */\n"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		if hasPackageMain(path) {
			t.Error("hasPackageMain() = true, want false when no package clause is present")
		}
	})
}

func TestDetectJavaProjectType_Coverage(t *testing.T) {
	t.Run("unparseable pom defaults to executable", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("<project><<<not xml"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		pt, reason := DetectJavaProjectType(dir)
		if pt != ProjectTypeExecutable {
			t.Errorf("DetectJavaProjectType() = %v, want executable for an unparseable pom", pt)
		}
		if !strings.Contains(reason, "failed to parse") {
			t.Errorf("reason = %q, want it to mention a parse failure", reason)
		}
	})

	t.Run("unknown packaging defaults to executable", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pom.xml"),
			[]byte("<project><packaging>custom-kind</packaging></project>"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		pt, reason := DetectJavaProjectType(dir)
		if pt != ProjectTypeExecutable {
			t.Errorf("DetectJavaProjectType() = %v, want executable for unknown packaging", pt)
		}
		if !strings.Contains(reason, "custom-kind") {
			t.Errorf("reason = %q, want it to mention the packaging value", reason)
		}
	})
}

// TestDetectDotnetProjectType_CsprojReadError covers the ReadFile-continue
// branch: a *.csproj entry that is a directory cannot be read and is skipped.
func TestDetectDotnetProjectType_CsprojReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "App.csproj"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	pt, _ := DetectDotnetProjectType(dir)
	// With no readable csproj, detection falls back to library.
	if pt != ProjectTypeLibrary {
		t.Errorf("DetectDotnetProjectType() = %v, want library when the only csproj is unreadable", pt)
	}
}

// TestStreamContains_ShortFinalChunk covers the branch where a read returns
// fewer bytes than the carry window (validLen < overlapLen).
func TestStreamContains_ShortFinalChunk(t *testing.T) {
	// needle is longer than the input, so the single short read (3 bytes) is
	// smaller than overlapLen (len(needle)-1) and never matches.
	if streamContains(bytes.NewReader([]byte("abc")), []byte("abcdefghij")) {
		t.Error("streamContains() = true, want false when the needle is longer than the input")
	}
}

// ── helm.go ────────────────────────────────────────────────────────────────

// TestBuildCharts_ArtifactsMkdirError covers the MkdirAll failure for the
// artifacts/charts directory. A charts dir exists (so the flow proceeds) while
// artifacts is a regular file (ENOTDIR on the nested path).
func TestBuildCharts_ArtifactsMkdirError(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "helm-charts"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "artifacts"), []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	err := BuildCharts(root, "1.0.0", "example/helm-build:latest", "always")
	if err == nil {
		t.Fatal("BuildCharts() error = nil, want an artifacts MkdirAll failure")
	}
	if !strings.Contains(err.Error(), "creating artifacts directory") {
		t.Errorf("BuildCharts() error = %v, want it to mention creating the artifacts directory", err)
	}
}

// ── java.go ────────────────────────────────────────────────────────────────

func TestBuildJavaProject_InvalidPullPolicy(t *testing.T) {
	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir: t.TempDir(),
		PullPolicy: "bogus-policy",
	})
	if err == nil {
		t.Fatal("BuildJavaProject() error = nil, want an invalid pull policy error")
	}
}

func TestBuildJavaProject_MavenBuildFailure(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte("<project></project>"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	want := errors.New("docker refused")
	_, cleanup := installFakeRunner(want)
	defer cleanup()

	err := BuildJavaProject(JavaBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		IsCI:        true,
		Semver:      "1.0.0",
	})
	if err == nil {
		t.Fatal("BuildJavaProject() error = nil, want a maven build failure")
	}
	if !strings.Contains(err.Error(), "maven build failed") {
		t.Errorf("BuildJavaProject() error = %v, want it to mention maven build failed", err)
	}
}

// ── python.go ──────────────────────────────────────────────────────────────

func TestHasDistributableArtifact_Coverage(t *testing.T) {
	t.Run("read error returns false", func(t *testing.T) {
		if hasDistributableArtifact(filepath.Join(t.TempDir(), "absent"), PythonOutputWheel) {
			t.Error("hasDistributableArtifact() = true, want false when the dir cannot be read")
		}
	})

	t.Run("none output returns false", func(t *testing.T) {
		// A readable directory with output None reaches the None switch arm.
		if hasDistributableArtifact(t.TempDir(), PythonOutputNone) {
			t.Error("hasDistributableArtifact() = true, want false for validation-only builds")
		}
	})

	t.Run("unknown output returns false", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pkg.whl"), []byte("x"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		// An unrecognized PythonOutput exercises the default switch arm.
		if hasDistributableArtifact(dir, PythonOutput("bogus")) {
			t.Error("hasDistributableArtifact() = true, want false for an unknown output kind")
		}
	})
}
