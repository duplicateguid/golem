package build

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// This file covers a defect where `gol build images` refused repositories that
// `gol build` builds, because the two entry points applied opposite fatality
// rules to one condition — the state of the repository's stage-artifacts task.

// errNoTaskfile is the error a TaskRunner produces when the repository has no
// taskfile at all; errNoSuchTask is the error when a taskfile exists but does
// not define the task. Both are absence and both carry
// taskrunner.ErrTaskUnavailable. The rendered text differs because that is what
// the user sees, and the issue notes the two were previously indistinguishable.
func errNoTaskfile(task string) error {
	return fmt.Errorf("✗ No taskfile found in the current directory (wanted %s): %w",
		task, taskrunner.ErrTaskUnavailable)
}

func errNoSuchTask(task string) error {
	return fmt.Errorf("✗ Task '%s' not found in taskfile: %w", task, taskrunner.ErrTaskUnavailable)
}

// errTaskAbsent is the absence error used by tests that do not care which
// flavour of absence they are describing.
func errTaskAbsent(task string) error { return errNoTaskfile(task) }

// stagingRunner returns a TaskRunner whose stage-artifacts family fails with
// stageErr and whose every other task succeeds.
func stagingRunner(stageErr error) *taskrunner.TaskRunner {
	return taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		if len(cmd.Args) > 1 && strings.HasPrefix(cmd.Args[1], "stage-artifacts") {
			return stageErr
		}
		return nil
	})
}

// stagingCase is one cell of the fatality matrix: a state the repository's
// stage-artifacts task can be in, and the verdict both entry points owe it.
type stagingCase struct {
	name     string
	stageErr error
	wantErr  bool
	// wantErrContains is asserted on the error text so a fatal cell cannot be
	// satisfied by some unrelated failure of the build.
	wantErrContains string
}

// stagingMatrix enumerates the states a stage-artifacts task can be in:
// absent × two on-disk shapes, and present × succeeds/fails.
//
// The matrix is the point. This is an agreement bug, so what is asserted is that
// the two entry points return the same verdict in every cell — not merely that
// the new fatality rule fires.
func stagingMatrix() []stagingCase {
	return []stagingCase{
		{
			name:     "absent: repository has no taskfile",
			stageErr: errNoTaskfile("stage-artifacts"),
			wantErr:  false,
		},
		{
			name:     "absent: taskfile defines no stage-artifacts task",
			stageErr: errNoSuchTask("stage-artifacts"),
			wantErr:  false,
		},
		{
			name:     "present and succeeds",
			stageErr: nil,
			wantErr:  false,
		},
		{
			name:            "present and fails",
			stageErr:        errors.New("cp: cannot stat 'dist/app': No such file or directory"),
			wantErr:         true,
			wantErrContains: "cannot stat 'dist/app'",
		},
	}
}

// TestStageArtifactsFatality is the agreement test.
//
// Each cell runs through both entry points — the `gol build` pipeline step
// and the `gol build images` sub-command — and both must reach the same
// verdict. That equality is the property that was broken: a repository with
// containers and no stage-artifacts task built through the pipeline and was
// refused by the sub-command.
//
// The two conditions are pinned apart deliberately. Absence is tolerated,
// because staging is optional by design. A task that exists, runs and fails is
// fatal — including in the pipeline, which previously discarded it and went on
// to emit an incomplete image set.
func TestStageArtifactsFatality(t *testing.T) {
	for _, tt := range stagingMatrix() {
		t.Run(tt.name, func(t *testing.T) {
			pipelineErr := runPipelineImagesStep(t, tt.stageErr)
			subcommandErr := runImagesSubcommand(t, tt.stageErr)

			if (pipelineErr != nil) != (subcommandErr != nil) {
				t.Fatalf("entry points disagree on %q: `gol build` err = %v, `gol build images` err = %v",
					tt.name, pipelineErr, subcommandErr)
			}
			assertStagingVerdict(t, "gol build", pipelineErr, tt)
			assertStagingVerdict(t, "gol build images", subcommandErr, tt)
		})
	}
}

// assertStagingVerdict checks one entry point's outcome against the expected
// cell, asserting the specific failure rather than merely that something failed.
//
// The fatal cell additionally asserts the error is NOT an ErrTaskUnavailable.
// Were the sentinel logic inverted, "an error came back" would still hold and a
// non-nil check would pass while the behaviour was exactly backwards.
func assertStagingVerdict(t *testing.T, entry string, err error, tc stagingCase) {
	t.Helper()
	if !tc.wantErr {
		if err != nil {
			t.Errorf("%s [%s]: unexpected error: %v", entry, tc.name, err)
		}
		return
	}
	if err == nil {
		t.Errorf("%s [%s]: expected an error, got nil", entry, tc.name)
		return
	}
	if errors.Is(err, taskrunner.ErrTaskUnavailable) {
		t.Errorf("%s [%s]: a task that ran and failed was reported as unavailable: %v", entry, tc.name, err)
	}
	if !strings.Contains(err.Error(), tc.wantErrContains) {
		t.Errorf("%s [%s]: error = %v, want it to mention %q", entry, tc.name, err, tc.wantErrContains)
	}
}

// runPipelineImagesStep drives the build-images step of the `gol build`
// pipeline against a repository whose staging task is in the given state.
func runPipelineImagesStep(t *testing.T, stageErr error) error {
	t.Helper()
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0"}, nil
	}
	buildAllFn = func(string, string, string, string, bool, builder.ImageLabels) error { return nil }
	runner := stagingRunner(stageErr)
	deps.TaskRunner = runner
	return runBuildImagesStep(runner, mustGetwd(t), "1.0.0", "1.0", "latest-dev", false, true)
}

// runImagesSubcommand drives `gol build images` against the same repository.
func runImagesSubcommand(t *testing.T, stageErr error) error {
	t.Helper()
	initTestDeps(t)
	buildAllFn = func(string, string, string, string, bool, builder.ImageLabels) error { return nil }
	deps.TaskRunner = stagingRunner(stageErr)
	return buildAllImages(mustGetwd(t), "1.0.0", "1.0", "latest-dev")
}

// mustGetwd returns the stubbed working directory the test deps installed.
func mustGetwd(t *testing.T) string {
	t.Helper()
	dir, err := getwdFn()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return dir
}

// TestStageArtifactsNamedImageFatality covers the per-image staging path
// (`stage-artifacts-<name>`), which had the identical shape and therefore the
// identical defect.
func TestStageArtifactsNamedImageFatality(t *testing.T) {
	for _, tt := range stagingMatrix() {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			findOneFn = func(string, string) (*builder.DockerImage, error) {
				return &builder.DockerImage{Name: "svc-a"}, nil
			}
			buildOneFn = func(string, string, string, string, string, bool, builder.ImageLabels) error { return nil }
			deps.TaskRunner = stagingRunner(tt.stageErr)

			err := buildNamedImages(mustGetwd(t), "1.0.0", "1.0", "latest-dev", []string{"svc-a"})
			assertStagingVerdict(t, "gol build images svc-a", err, tt)
		})
	}
}
