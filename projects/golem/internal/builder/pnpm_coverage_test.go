package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMiseUserBinPath_Resolves covers the success return of miseUserBinPath
// (the error branch is covered elsewhere). HOME is set explicitly so the
// result is deterministic.
func TestMiseUserBinPath_Resolves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	got := miseUserBinPath()
	want := filepath.Join(home, ".local", "bin", "mise")
	if got != want {
		t.Errorf("miseUserBinPath() = %q, want %q", got, want)
	}
}

// TestStagePnpmCoverage_ReadError covers the non-IsNotExist read failure: the
// coverage report path is a directory, so os.ReadFile fails with EISDIR.
func TestStagePnpmCoverage_ReadError(t *testing.T) {
	absDir := t.TempDir()
	// coverage/lcov.info as a directory triggers a read error that is not
	// os.ErrNotExist.
	if err := os.MkdirAll(filepath.Join(absDir, "coverage", "lcov.info"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	err := stagePnpmCoverage(absDir, t.TempDir())
	if err == nil {
		t.Fatal("stagePnpmCoverage() error = nil, want a coverage read failure")
	}
	if !strings.Contains(err.Error(), "reading coverage report") {
		t.Errorf("stagePnpmCoverage() error = %v, want it to mention reading the coverage report", err)
	}
}

// TestStagePnpmCoverage_WriteError covers the WriteFile failure: the output
// directory is creatable but the destination lcov.info path already exists as a
// directory, so the write fails.
func TestStagePnpmCoverage_WriteError(t *testing.T) {
	absDir := t.TempDir()
	covDir := filepath.Join(absDir, "coverage")
	if err := os.MkdirAll(covDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(covDir, "lcov.info"), []byte("SF:src/x.ts\nend_of_record\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	artifactDir := t.TempDir()
	// Pre-create the destination path as a directory so WriteFile fails.
	if err := os.MkdirAll(filepath.Join(artifactDir, "test-results", "lcov.info"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	err := stagePnpmCoverage(absDir, artifactDir)
	if err == nil {
		t.Fatal("stagePnpmCoverage() error = nil, want a coverage write failure")
	}
	if !strings.Contains(err.Error(), "writing coverage report") {
		t.Errorf("stagePnpmCoverage() error = %v, want it to mention writing the coverage report", err)
	}
}

// TestBuildPnpmProject_PackageJSONParseError covers the BuildPnpmProject branch
// that returns a loadPackageJSON error. validatePnpmProject passes (package.json
// exists) but the JSON is malformed.
func TestBuildPnpmProject_PackageJSONParseError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{ not valid json"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	err := BuildPnpmProject(PnpmBuildOptions{
		ProjectDir:  dir,
		ProjectName: "webapp",
		ArtifactDir: t.TempDir(),
	})
	if err == nil {
		t.Fatal("BuildPnpmProject() error = nil, want a package.json parse failure")
	}
	if !strings.Contains(err.Error(), "parsing package.json") {
		t.Errorf("BuildPnpmProject() error = %v, want it to mention parsing package.json", err)
	}
}

// TestBuildPnpmProject_CopyArtifactsError covers the branch that propagates a
// copyBuildArtifacts failure. A file-creating runner produces the artifacts
// dir so copy is attempted, and the destination is blocked (ENOTDIR).
func TestBuildPnpmProject_CopyArtifactsError(t *testing.T) {
	dir := t.TempDir()
	writePnpmProject(t, dir, fullScriptsPkg, true)

	base := &fakeRunner{}
	fcr := &fileCreatingRunner{
		fakeRunner: base,
		files: map[string]string{
			filepath.Join(dir, "artifacts", "bundle.js"): "console.log(1)",
		},
	}
	orig := Runner
	Runner = fcr
	t.Cleanup(func() { Runner = orig })

	err := BuildPnpmProject(PnpmBuildOptions{
		ProjectDir:     dir,
		ProjectName:    "webapp",
		ArtifactDir:    blockedPath(t, "out"),
		FrozenLockfile: true,
	})
	if err == nil {
		t.Fatal("BuildPnpmProject() error = nil, want a copyBuildArtifacts failure")
	}
	if !strings.Contains(err.Error(), "artifact directory") {
		t.Errorf("BuildPnpmProject() error = %v, want it to mention the artifact directory", err)
	}
}
