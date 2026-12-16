package build

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// runStep invokes a pipeline step's Run closure with a throwaway context/sink.
func runStep(t *testing.T, p *pipeline.Pipeline, idx int) error {
	t.Helper()
	return p.Steps[idx].Run(context.Background(), io.Discard)
}

// mustBuildPipeline builds the pipeline with deps.TaskRunner and fails the test
// on a construction error.
func mustBuildPipeline(t *testing.T, skipValidation, genSBOM bool) *pipeline.Pipeline {
	t.Helper()
	return mustBuildPipelineRunner(t, deps.TaskRunner, skipValidation, genSBOM)
}

func mustBuildPipelineRunner(t *testing.T, runner *taskrunner.TaskRunner, skipValidation, genSBOM bool) *pipeline.Pipeline {
	t.Helper()
	p, err := buildPipeline(runner, skipValidation, genSBOM)
	if err != nil {
		t.Fatalf("buildPipeline error: %v", err)
	}
	return p
}

// TestBuildPipeline_EarlyErrors covers the three guard clauses that return
// before any step is constructed.
func TestBuildPipeline_EarlyErrors(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T)
		wantMsg string
	}{
		{
			name: "getwd-error",
			setup: func(t *testing.T) {
				getwdFn = func() (string, error) { return "", errors.New("no cwd") }
			},
			wantMsg: "failed to get working directory",
		},
		{
			name: "not-a-golem-repo",
			setup: func(t *testing.T) {
				bare := t.TempDir()
				getwdFn = func() (string, error) { return bare, nil }
			},
			wantMsg: "Not a golem-managed repository",
		},
		{
			name: "resolve-version-error",
			setup: func(t *testing.T) {
				deps.ResolveVersion = func(string) (*version.VersionResult, error) {
					return nil, errors.New("bad version.yaml")
				}
			},
			wantMsg: "failed to compute version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			tt.setup(t)

			p, err := buildPipeline(deps.TaskRunner, false, false)
			if err == nil {
				t.Fatalf("expected error, got pipeline %v", p)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error = %q, want substring %q", err.Error(), tt.wantMsg)
			}
		})
	}
}

// TestBuildPipeline_StepConditions evaluates every step's Condition under both
// present and absent repository layouts, plus the skip-validation toggle.
func TestBuildPipeline_StepConditions(t *testing.T) {
	t.Run("all-present", func(t *testing.T) {
		initTestDeps(t)
		hasSubdirsFn = func(string) bool { return true }

		p := mustBuildPipeline(t, false, true)
		for i, step := range p.Steps {
			if !step.Condition() {
				t.Errorf("step %d (%s) condition = false, want true", i, step.Name)
			}
		}
	})

	t.Run("all-absent", func(t *testing.T) {
		initTestDeps(t)
		hasSubdirsFn = func(string) bool { return false }

		p := mustBuildPipeline(t, false, false)
		for i, step := range p.Steps {
			if step.Condition() {
				t.Errorf("step %d (%s) condition = true, want false", i, step.Name)
			}
		}
	})

	t.Run("skip-validation-disables-validate-step", func(t *testing.T) {
		initTestDeps(t)
		hasSubdirsFn = func(string) bool { return true }

		p := mustBuildPipeline(t, true, false)
		if p.Steps[0].Condition() {
			t.Error("validate step condition = true with skipValidation, want false")
		}
	})
}

// TestBuildPipelineStep_Validate invokes the "Validate Helm charts" step Run
// closure for both success and an injected RunHelmValidation failure.
func TestBuildPipelineStep_Validate(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		initTestDeps(t)
		called := false
		deps.RunHelmValidation = func(string, string, string, string) error {
			called = true
			return nil
		}
		p := mustBuildPipeline(t, false, false)
		if err := runStep(t, p, 0); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !called {
			t.Error("RunHelmValidation was not invoked by the validate step")
		}
	})

	t.Run("failure", func(t *testing.T) {
		initTestDeps(t)
		sentinel := errors.New("helm lint failed")
		deps.RunHelmValidation = func(string, string, string, string) error { return sentinel }
		p := mustBuildPipeline(t, false, false)
		if err := runStep(t, p, 0); !errors.Is(err, sentinel) {
			t.Fatalf("error = %v, want wrapping %v", err, sentinel)
		}
	})
}

// TestBuildPipelineStep_BuildProjects drives the "Build projects" step through
// the stub task runner (the stub taskfile defines build-projects, so the step
// resolves to the runner path).
func TestBuildPipelineStep_BuildProjects(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		initTestDeps(t)
		ran := false
		runner := taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
			if len(cmd.Args) > 1 && cmd.Args[1] == "build-projects" {
				ran = true
			}
			return nil
		})
		p := mustBuildPipelineRunner(t, runner, false, false)
		if err := runStep(t, p, 1); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !ran {
			t.Error("build-projects task was not invoked")
		}
	})

	t.Run("failure-wrapped", func(t *testing.T) {
		initTestDeps(t)
		runner := taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
			if len(cmd.Args) > 1 && cmd.Args[1] == "build-projects" {
				return errors.New("task boom")
			}
			return nil
		})
		p := mustBuildPipelineRunner(t, runner, false, false)
		err := runStep(t, p, 1)
		if err == nil || !strings.Contains(err.Error(), "failed to build projects") {
			t.Fatalf("error = %v, want to contain 'failed to build projects'", err)
		}
	})
}

// TestBuildPipelineStep_GenerateSBOM covers the SBOM step's clean-failure and
// generator-failure branches, and asserts the repoName/semver arguments.
func TestBuildPipelineStep_GenerateSBOM(t *testing.T) {
	t.Run("clean-failure", func(t *testing.T) {
		initTestDeps(t)
		removeAllFn = func(string) error { return errors.New("permission denied") }
		p := mustBuildPipeline(t, false, true)
		err := runStep(t, p, 2)
		if err == nil || !strings.Contains(err.Error(), "failed to clean SBOM output directory") {
			t.Fatalf("error = %v, want clean-directory failure", err)
		}
	})

	t.Run("generator-failure-and-args", func(t *testing.T) {
		initTestDeps(t)
		workDir, _ := getwdFn()
		deps.ResolveVersion = func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "9.9.9"}, nil
		}
		var gotRepo, gotSemver string
		sentinel := errors.New("syft exploded")
		generateRepoSBOMFn = func(_, repoName, semver, _ string) error {
			gotRepo = repoName
			gotSemver = semver
			return sentinel
		}
		p := mustBuildPipeline(t, false, true)
		if err := runStep(t, p, 2); !errors.Is(err, sentinel) {
			t.Fatalf("error = %v, want wrapping %v", err, sentinel)
		}
		if want := filepath.Base(workDir); gotRepo != want {
			t.Errorf("repoName = %q, want %q", gotRepo, want)
		}
		if gotSemver != "9.9.9" {
			t.Errorf("semver = %q, want 9.9.9", gotSemver)
		}
	})
}

// TestBuildPipelineStep_BuildCharts invokes the "Build Helm charts" step Run
// closure for success and an injected buildChartsFn failure.
func TestBuildPipelineStep_BuildCharts(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		initTestDeps(t)
		called := false
		buildChartsFn = func(string, string, string, string) error {
			called = true
			return nil
		}
		p := mustBuildPipeline(t, false, false)
		if err := runStep(t, p, 3); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !called {
			t.Error("buildChartsFn was not invoked by the build-charts step")
		}
	})

	t.Run("failure", func(t *testing.T) {
		initTestDeps(t)
		sentinel := errors.New("chart packaging failed")
		buildChartsFn = func(string, string, string, string) error { return sentinel }
		p := mustBuildPipeline(t, false, false)
		if err := runStep(t, p, 3); !errors.Is(err, sentinel) {
			t.Fatalf("error = %v, want wrapping %v", err, sentinel)
		}
	})
}

// TestBuildPipelineStep_BuildImages asserts that a repository defining no
// stage-artifacts task still builds its images, that buildAllFn runs with the
// threaded labels, and that the release tag reflects result.IsRelease.
//
// The staging stub returns an ErrTaskUnavailable, which is the condition this
// test has always meant: staging is optional and its *absence* must not stop the
// build. It previously returned a bare error, which also asserted that a
// stage-artifacts task that exists and fails is ignored — see
// TestStageArtifactsFatality, which now pins both halves apart.
func TestBuildPipelineStep_BuildImages(t *testing.T) {
	tests := []struct {
		name           string
		isRelease      bool
		wantReleaseTag string
	}{
		{name: "dev-build", isRelease: false, wantReleaseTag: "latest-dev"},
		{name: "release-build", isRelease: true, wantReleaseTag: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			deps.ResolveVersion = func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0", IsRelease: tt.isRelease}, nil
			}

			sentinelLabels := builder.ImageLabels{Version: "sentinel-version"}
			buildImageLabelsFn = func(string, string) builder.ImageLabels { return sentinelLabels }

			var buildAllCalled bool
			var gotReleaseTag string
			var gotLabels builder.ImageLabels
			buildAllFn = func(_, _, _, releaseTag string, _ bool, labels builder.ImageLabels) error {
				buildAllCalled = true
				gotReleaseTag = releaseTag
				gotLabels = labels
				return nil
			}

			// This repository defines no stage-artifacts task at all.
			runner := taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
				if len(cmd.Args) > 1 && cmd.Args[1] == "stage-artifacts" {
					return errTaskAbsent("stage-artifacts")
				}
				return nil
			})

			p := mustBuildPipelineRunner(t, runner, false, false)
			if err := runStep(t, p, 4); err != nil {
				t.Fatalf("an absent stage-artifacts task should be non-fatal, got: %v", err)
			}
			if !buildAllCalled {
				t.Fatal("buildAllFn was not called after an absent stage-artifacts task")
			}
			if gotReleaseTag != tt.wantReleaseTag {
				t.Errorf("releaseTag = %q, want %q", gotReleaseTag, tt.wantReleaseTag)
			}
			if gotLabels.Version != sentinelLabels.Version {
				t.Errorf("labels not threaded into buildAllFn: got %+v", gotLabels)
			}
		})
	}
}
