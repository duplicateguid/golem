package build

import (
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/spf13/cobra"
)

// TestRunBuildE covers the branches of the top-level build RunE:
// the getwd guard, the --plan eject short-circuit, and the sequential
// RunFullBuild path (both success and failure).
func TestRunBuildE(t *testing.T) {
	t.Run("getwd-error", func(t *testing.T) {
		initTestDeps(t)
		getwdFn = func() (string, error) { return "", errors.New("no cwd") }

		err := runBuildE(&cobra.Command{}, nil)
		if err == nil || !strings.Contains(err.Error(), "failed to get working directory") {
			t.Fatalf("error = %v, want getwd failure", err)
		}
	})

	t.Run("plan-short-circuits", func(t *testing.T) {
		initTestDeps(t)
		buildEjectFlags.Plan = true
		t.Cleanup(func() { buildEjectFlags.Plan = false })

		// The build must NOT run when the plan is handled.
		buildRan := false
		deps.ResolveVersion = func(string) (*version.VersionResult, error) {
			buildRan = true
			return &version.VersionResult{}, nil
		}

		if err := runBuildE(&cobra.Command{}, nil); err != nil {
			t.Fatalf("unexpected error from --plan run: %v", err)
		}
		if buildRan {
			t.Error("the build ran despite --plan short-circuit")
		}
	})

	t.Run("full-build-success", func(t *testing.T) {
		initTestDeps(t)
		deps.ResolveVersion = func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "3.2.1"}, nil
		}
		if err := runBuildE(&cobra.Command{}, nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("full-build-error", func(t *testing.T) {
		initTestDeps(t)
		deps.ResolveVersion = func(string) (*version.VersionResult, error) {
			return nil, errors.New("bad version")
		}
		err := runBuildE(&cobra.Command{}, nil)
		if err == nil || !strings.Contains(err.Error(), "failed to compute version") {
			t.Fatalf("error = %v, want compute-version failure", err)
		}
	})
}

// TestResolveWorkDir_NotGolemRepo covers resolveWorkDir's CheckGolemRepo
// failure branch.
func TestResolveWorkDir_NotGolemRepo(t *testing.T) {
	initTestDeps(t)
	bare := t.TempDir()
	getwdFn = func() (string, error) { return bare, nil }

	_, result, err := resolveWorkDir()
	if err == nil {
		t.Fatal("expected error for non-golem repo, got nil")
	}
	if result != nil {
		t.Errorf("expected nil result, got %+v", result)
	}
	if !strings.Contains(err.Error(), "Not a golem-managed repository") {
		t.Errorf("error = %q, want golem-repo guard", err.Error())
	}
}

// TestDefaultNewGitLabeler covers the default newGitLabelerFn closure, which
// constructs a real git client for the given working directory.
func TestDefaultNewGitLabeler(t *testing.T) {
	lbl := newGitLabelerFn(t.TempDir())
	if lbl == nil {
		t.Fatal("newGitLabelerFn returned nil labeler")
	}
}
