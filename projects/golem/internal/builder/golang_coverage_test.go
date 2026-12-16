package builder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// TestLocalReplaceMountArg_MissingTarget covers the branch where the local
// replace target escapes /app but does not exist on disk, so the mount is
// skipped (golang.go stat-missing branch).
func TestLocalReplaceMountArg_MissingTarget(t *testing.T) {
	absDir := t.TempDir()
	seen := map[string]bool{}
	// rel must escape /app (via "../") to get past the /app guard, and point
	// at a path that does not exist so os.Stat fails.
	arg, ok := localReplaceMountArg(absDir, absDir, "../definitely-absent-xyz", seen)
	if ok {
		t.Fatalf("localReplaceMountArg() ok = true, want false for a missing target (arg=%q)", arg)
	}
}

// TestIsWithinRoot_RelError covers the filepath.Rel error branch, reached when
// the base is absolute but the target is relative.
func TestIsWithinRoot_RelError(t *testing.T) {
	if isWithinRoot("/repo", "relative-target") {
		t.Error("isWithinRoot(/repo, relative-target) = true, want false when Rel fails")
	}
}

// TestPrepareBuildDir_CleanError covers the RemoveAll failure branch by
// pointing the build dir under a regular file (ENOTDIR), which makes the
// initial clean of the build directory fail.
func TestPrepareBuildDir_CleanError(t *testing.T) {
	err := prepareBuildDir(blockedPath(t, "buildroot"), false, false)
	if err == nil {
		t.Fatal("prepareBuildDir() error = nil, want a build-directory failure")
	}
	if !strings.Contains(err.Error(), "build directory") {
		t.Errorf("prepareBuildDir() error = %v, want it to mention the build directory", err)
	}
}

// TestBuildGoProject_RelocateFailurePropagates covers the buildGoExecutable
// branch that returns the relocateToFinalDir error. The build itself succeeds
// (faked runner) and validation is skipped so the flow reaches relocation.
func TestBuildGoProject_RelocateFailurePropagates(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module github.com/test/app\n\ngo 1.21\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     tmp,
		BinaryName:     "app",
		ArtifactDir:    blockedPath(t, "artifacts"),
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err == nil {
		t.Fatal("BuildGoProject() error = nil, want a relocation failure")
	}
	if !strings.Contains(err.Error(), "creating artifact directory") {
		t.Errorf("BuildGoProject() error = %v, want it to mention creating artifact directory", err)
	}
}

// TestRunGoTargetInDocker_DefaultCICommand covers the ciCmd == "" default
// branch in runGoTargetInDocker.
func TestRunGoTargetInDocker_DefaultCICommand(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	opts := GoBuildOptions{
		PullPolicy:   "always",
		BuildImage:   "example/go-build:latest",
		BuildPackage: ".",
		BinaryName:   "app",
	}
	target := goBuildTarget{
		platform:  GoPlatform{OS: "linux", Arch: "amd64"},
		ciCommand: "", // forces the default "build" command
	}

	if err := runGoTargetInDocker(t.TempDir(), opts, "", target, "linux/amd64", "app"); err != nil {
		t.Fatalf("runGoTargetInDocker() error = %v", err)
	}
	if len(fake.Args) != 1 {
		t.Fatalf("expected one docker invocation, got %d", len(fake.Args))
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, " build ") && !strings.Contains(joined, " build") {
		t.Errorf("expected the default 'build' command in args, got %q", joined)
	}
}

// TestRunGoTests_VerboseAddsVFlag covers the verbose branch of runGoTests.
func TestRunGoTests_VerboseAddsVFlag(t *testing.T) {
	orig := taskrunner.IsVerbose()
	t.Cleanup(func() { taskrunner.SetVerbose(orig) })
	taskrunner.SetVerbose(true)

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := runGoTests(goTestParams{dir: tmp, coverageDir: filepath.Join(tmp, "cov")}); err != nil {
		t.Fatalf("runGoTests() error = %v", err)
	}
	if len(fake.Args) != 1 {
		t.Fatalf("expected one go test invocation, got %d", len(fake.Args))
	}
	found := false
	for _, a := range fake.Args[0] {
		if a == "-v" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected go test args to contain -v in verbose mode, got %v", fake.Args[0])
	}
}

// TestBuildGoLibraryCI_TestResultsMkdirError covers the MkdirAll failure for
// the test-results directory in the CI library path.
func TestBuildGoLibraryCI_TestResultsMkdirError(t *testing.T) {
	err := buildGoLibraryCI(blockedPath(t, "proj"), t.TempDir(), GoBuildOptions{
		PullPolicy: "always",
		BuildImage: "example/go-build:latest",
		BinaryName: "lib",
	})
	if err == nil {
		t.Fatal("buildGoLibraryCI() error = nil, want a test-results MkdirAll failure")
	}
}

// TestBuildGoLibraryCI_DockerFailurePropagates covers the branch that wraps a
// failing container run as "CI library tests failed".
// TestBuildGoExecutable_PrepareBuildDirError covers the branch that propagates
// a prepareBuildDir failure. Nesting the project dir under a regular file makes
// the build dir cleanup (RemoveAll) fail with ENOTDIR before any platform work.
func TestBuildGoExecutable_PrepareBuildDirError(t *testing.T) {
	absDir := blockedPath(t, "proj")
	platforms := []GoPlatform{{OS: "linux", Arch: "amd64"}}

	err := buildGoExecutable(absDir, t.TempDir(), GoBuildOptions{
		BinaryName: "app",
		IsCI:       true,
	}, platforms)
	if err == nil {
		t.Fatal("buildGoExecutable() error = nil, want a prepareBuildDir failure")
	}
	if !strings.Contains(err.Error(), "cleaning build directory") {
		t.Errorf("buildGoExecutable() error = %v, want it to mention cleaning the build directory", err)
	}
}

func TestBuildGoLibraryCI_DockerFailurePropagates(t *testing.T) {
	want := errors.New("docker refused")
	_, cleanup := installFakeRunner(want)
	defer cleanup()

	err := buildGoLibraryCI(t.TempDir(), t.TempDir(), GoBuildOptions{
		PullPolicy: "always",
		BuildImage: "example/go-build:latest",
		BinaryName: "lib",
	})
	if err == nil {
		t.Fatal("buildGoLibraryCI() error = nil, want the docker failure to propagate")
	}
	if !strings.Contains(err.Error(), "CI library tests failed") {
		t.Errorf("buildGoLibraryCI() error = %v, want it to mention CI library tests failed", err)
	}
}

// TestBuildGoLibraryCI_CopyArtifactsFailure covers the branch that wraps a
// copyBuildArtifacts failure after a successful (faked) container test run. The
// container "succeeds" so the flow reaches the artifact copy, whose destination
// is blocked via ENOTDIR path-nesting.
func TestBuildGoLibraryCI_CopyArtifactsFailure(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := buildGoLibraryCI(t.TempDir(), blockedPath(t, "out"), GoBuildOptions{
		PullPolicy: "always",
		BuildImage: "example/go-build:latest",
		BinaryName: "lib",
	})
	if err == nil {
		t.Fatal("buildGoLibraryCI() error = nil, want a copyBuildArtifacts failure")
	}
	if !strings.Contains(err.Error(), "copying test artifacts") {
		t.Errorf("buildGoLibraryCI() error = %v, want it to mention copying test artifacts", err)
	}
}
