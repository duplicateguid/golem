package build

import (
	"bytes"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/validate"
)

// TestWireRunners verifies that wireRunners assigns the TaskRunner to
// deps.TaskRunner and the builder/validate package runners for a non-nil
// writer, and clears all of them back to nil for the cleanup (nil writer) call.
func TestWireRunners(t *testing.T) {
	origDeps := deps.TaskRunner
	origBuilder := builder.Runner
	origValidate := validate.Runner
	t.Cleanup(func() {
		deps.TaskRunner = origDeps
		builder.Runner = origBuilder
		validate.Runner = origValidate
	})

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

			if tt.wantSet {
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
		})
	}
}
