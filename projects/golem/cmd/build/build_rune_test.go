package build

import (
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/spf13/cobra"
)

// TestRunBuildE covers the non-timeline branches of the top-level build RunE:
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

		// buildPipelineFn / RunFullBuild must NOT run when the plan is handled.
		pipelineRan := false
		orig := buildPipelineFn
		t.Cleanup(func() { buildPipelineFn = orig })
		buildPipelineFn = func(_ *taskrunner.TaskRunner, _, _ bool) (*pipeline.Pipeline, error) {
			pipelineRan = true
			return nil, nil
		}

		if err := runBuildE(&cobra.Command{}, nil); err != nil {
			t.Fatalf("unexpected error from --plan run: %v", err)
		}
		if pipelineRan {
			t.Error("pipeline ran despite --plan short-circuit")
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

// TestHandlePipelineResult verifies the explain short-circuit unwraps to the
// inner error and that plain errors and nil pass through unchanged. PATH is
// pointed at an empty dir so AnalyzeFileWithSpinner is a deterministic no-op
// (the copilot binary is absent).
func TestHandlePipelineResult(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	t.Run("nil", func(t *testing.T) {
		if err := handlePipelineResult(nil); err != nil {
			t.Errorf("handlePipelineResult(nil) = %v, want nil", err)
		}
	})

	t.Run("plain-error-passes-through", func(t *testing.T) {
		sentinel := errors.New("plain failure")
		if err := handlePipelineResult(sentinel); !errors.Is(err, sentinel) {
			t.Errorf("handlePipelineResult = %v, want %v", err, sentinel)
		}
	})

	t.Run("explain-request-returns-inner-error", func(t *testing.T) {
		inner := errors.New("the real build failure")
		wrapper := &pipeline.ExplainRequestedError{
			StepName: "Build container images",
			LogFile:  "",
			Err:      inner,
		}
		got := handlePipelineResult(wrapper)
		if !errors.Is(got, inner) {
			t.Fatalf("handlePipelineResult = %v, want inner %v", got, inner)
		}
		// The wrapper itself must not be returned.
		var stillWrapped *pipeline.ExplainRequestedError
		if errors.As(got, &stillWrapped) {
			t.Error("handlePipelineResult returned the wrapper, want the unwrapped inner error")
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
