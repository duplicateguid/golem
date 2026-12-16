package deploy

import (
	"bytes"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/validate"
)

// TestWireRunners verifies that wireRunners wires the TaskRunner to
// deps.TaskRunner and the builder/validate runners and clears them on the nil
// cleanup call.
func TestWireRunners(t *testing.T) {
	saveRunnerState(t)

	tests := []struct {
		name      string
		nilWriter bool
		wantSet   bool
	}{
		{name: "non-nil writer wires runners", nilWriter: false, wantSet: true},
		{name: "nil writer clears runners", nilWriter: true, wantSet: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.nilWriter {
				wireRunners(nil)
			} else {
				wireRunners(&bytes.Buffer{})
			}

			assertRunners(t, tt.wantSet)
		})
	}
}

func saveRunnerState(t *testing.T) {
	t.Helper()
	origDeps := deps.TaskRunner
	origBuilder := builder.Runner
	origValidate := validate.Runner
	t.Cleanup(func() {
		deps.TaskRunner = origDeps
		builder.Runner = origBuilder
		validate.Runner = origValidate
	})
}

func assertRunners(t *testing.T, wantSet bool) {
	t.Helper()
	if wantSet {
		if deps.TaskRunner == nil {
			t.Fatal("expected deps.TaskRunner to be set")
		}
		if builder.Runner != deps.TaskRunner {
			t.Error("expected builder.Runner to equal deps.TaskRunner")
		}
		if validate.Runner != deps.TaskRunner {
			t.Error("expected validate.Runner to equal deps.TaskRunner")
		}
		return
	}
	if deps.TaskRunner != nil {
		t.Error("expected deps.TaskRunner to be nil")
	}
	if builder.Runner != nil {
		t.Error("expected builder.Runner to be nil")
	}
	if validate.Runner != nil {
		t.Error("expected validate.Runner to be nil")
	}
}
