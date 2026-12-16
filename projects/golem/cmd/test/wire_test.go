package test

import (
	"bytes"
	"testing"
)

// TestWireRunners verifies that wireRunners assigns the TaskRunner to
// deps.TaskRunner for a non-nil writer and clears it back to nil for the
// cleanup (nil writer) call. Test sub-commands intentionally wire only
// deps.TaskRunner.
func TestWireRunners(t *testing.T) {
	orig := deps.TaskRunner
	t.Cleanup(func() { deps.TaskRunner = orig })

	tests := []struct {
		name      string
		nilWriter bool
		wantSet   bool
	}{
		{name: "non-nil writer wires runner", nilWriter: false, wantSet: true},
		{name: "nil writer clears runner", nilWriter: true, wantSet: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.nilWriter {
				wireRunners(nil)
			} else {
				wireRunners(&bytes.Buffer{})
			}

			if tt.wantSet && deps.TaskRunner == nil {
				t.Error("expected deps.TaskRunner to be set")
			}
			if !tt.wantSet && deps.TaskRunner != nil {
				t.Error("expected deps.TaskRunner to be nil")
			}
		})
	}
}
