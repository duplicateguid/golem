package build

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// withFakeBuildBinDir points PATH at a fresh directory containing only the
// supplied executable scripts, so exec.Command lookups resolve to test doubles
// instead of real system binaries.
func withFakeBuildBinDir(t *testing.T, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatalf("writing fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// TestDockerImageExists exercises the three outcomes of the docker inspect
// probe via a PATH-stubbed docker binary.
func TestDockerImageExists(t *testing.T) {
	t.Run("image-present", func(t *testing.T) {
		withFakeBuildBinDir(t, map[string]string{"docker": "exit 0"})
		exists, err := dockerImageExists("myapp", "1.0.0")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !exists {
			t.Error("exists = false, want true when docker inspect exits 0")
		}
	})

	t.Run("image-absent", func(t *testing.T) {
		// The daemon answers `version`; only the inspect fails.
		withFakeBuildBinDir(t, map[string]string{"docker": `[ "$1" = version ]`})
		exists, err := dockerImageExists("myapp", "1.0.0")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if exists {
			t.Error("exists = true, want false when docker inspect exits non-zero")
		}
	})

	t.Run("daemon-unreachable", func(t *testing.T) {
		withFakeBuildBinDir(t, map[string]string{"docker": "exit 1"})
		exists, err := dockerImageExists("myapp", "1.0.0")
		var down *toolexec.DaemonError
		if !errors.As(err, &down) || exists {
			t.Fatalf("dockerImageExists = %v, %v, want false and a DaemonError", exists, err)
		}
	})

	t.Run("docker-not-installed", func(t *testing.T) {
		// Empty bin dir → docker cannot be resolved on PATH.
		t.Setenv("PATH", t.TempDir())
		exists, err := dockerImageExists("myapp", "1.0.0")
		if err == nil {
			t.Fatal("expected error when docker is not installed, got nil")
		}
		if !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("error = %v, want wrapping exec.ErrNotFound", err)
		}
		if exists {
			t.Error("exists = true, want false when docker is unavailable")
		}
	})
}

// TestNewSbomCmd_RunE drives the sbom command's RunE closure through its getwd
// guard, --plan short-circuit, and a normal repo-mode execution.
func TestNewSbomCmd_RunE(t *testing.T) {
	t.Run("getwd-error", func(t *testing.T) {
		initTestDeps(t)
		getwdFn = func() (string, error) { return "", errors.New("no cwd") }

		cmd := newTestCmd()
		cmd.SetArgs([]string{"sbom"})
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "failed to get working directory") {
			t.Fatalf("error = %v, want getwd failure", err)
		}
	})

	t.Run("plan-short-circuits", func(t *testing.T) {
		initTestDeps(t)
		generated := false
		generateRepoSBOMFn = func(string, string, string, string) error {
			generated = true
			return nil
		}

		cmd := newTestCmd()
		cmd.SetArgs([]string{"sbom", "--plan"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error from --plan run: %v", err)
		}
		if generated {
			t.Error("repo SBOM generated despite --plan short-circuit")
		}
	})

	t.Run("repo-mode-executes", func(t *testing.T) {
		initTestDeps(t)
		var gotSemver string
		generateRepoSBOMFn = func(_, _, semver, _ string) error {
			gotSemver = semver
			return nil
		}

		cmd := newTestCmd()
		// deps is reset by NewBuildCmd, so override ResolveVersion afterwards.
		deps.ResolveVersion = func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.2.3"}, nil
		}
		cmd.SetArgs([]string{"sbom", "--repo", "--output-dir", filepath.Join(t.TempDir(), "sboms")})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotSemver != "1.2.3" {
			t.Errorf("repo SBOM semver = %q, want 1.2.3", gotSemver)
		}
	})
}

// TestExecuteSbomGeneration_CleanError covers the removeAllFn failure branch of
// the clean step.
func TestExecuteSbomGeneration_CleanError(t *testing.T) {
	initTestDeps(t)
	removeAllFn = func(string) error { return errors.New("permission denied") }

	err := executeSbomGeneration(filepath.Join(t.TempDir(), "out"), "./containers", true, true, false)
	if err == nil || !strings.Contains(err.Error(), "failed to clean SBOM output directory") {
		t.Fatalf("error = %v, want clean-directory failure", err)
	}
}
