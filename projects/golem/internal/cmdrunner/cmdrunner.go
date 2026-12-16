// Package cmdrunner centralises the construction and wiring of the
// *taskrunner.TaskRunner used by the cobra command packages (cmd/build,
// cmd/deploy, cmd/validate, cmd/test). It exists to remove the near-identical
// runner-wiring helpers that were previously copied across those packages.
package cmdrunner

import (
	"io"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/validate"
)

// New builds the command TaskRunner from w, or returns nil when w is nil.
// A nil writer corresponds to the cleanup call cmdlog.WrapRunE makes after the
// command body returns; returning nil lets callers clear runner state so it
// does not leak across command executions in the same process.
func New(w io.Writer) *taskrunner.TaskRunner {
	if w == nil {
		return nil
	}
	return taskrunner.NewTaskRunner(
		taskrunner.WithOutputSink(w),
		taskrunner.WithShowTaskOutput(config.ShowTaskOutput()),
	)
}

// WireBuilderValidate assigns the command TaskRunner to the builder and validate
// package runners and returns it so the caller can also store it on its Deps.
//
// When w is nil it clears both package runners to literal nil WITHOUT invoking
// newFn and returns nil. Using a literal nil (rather than assigning a nil
// *taskrunner.TaskRunner) avoids the typed-nil interface pitfall, and skipping
// newFn preserves the leak-prevention semantics even when newFn is a test stub
// that ignores its writer.
//
// Otherwise it builds the runner via newFn(w) — the caller's test seam. If newFn
// returns nil it clears both package runners to literal nil and returns nil;
// otherwise it assigns the runner to both package runners and returns it.
func WireBuilderValidate(w io.Writer, newFn func(io.Writer) *taskrunner.TaskRunner) *taskrunner.TaskRunner {
	if w == nil {
		builder.Runner = nil
		validate.Runner = nil
		return nil
	}
	tr := newFn(w)
	if tr == nil {
		builder.Runner = nil
		validate.Runner = nil
		return nil
	}
	builder.Runner = tr
	validate.Runner = tr
	return tr
}
