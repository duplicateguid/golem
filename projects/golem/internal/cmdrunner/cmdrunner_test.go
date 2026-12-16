package cmdrunner

import (
	"bytes"
	"io"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/validate"
)

func TestNew(t *testing.T) {
	tests := []struct {
		name      string
		nilWriter bool
		wantNil   bool
	}{
		{name: "nil writer returns nil", nilWriter: true, wantNil: true},
		{name: "non-nil writer returns runner", nilWriter: false, wantNil: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var w io.Writer
			if !tt.nilWriter {
				w = &bytes.Buffer{}
			}

			tr := New(w)

			if tt.wantNil {
				if tr != nil {
					t.Fatalf("New(nil) = %v, want nil", tr)
				}
				return
			}
			if tr == nil {
				t.Fatal("New(writer) = nil, want non-nil runner")
			}
			if tr.OutputSinkWriter() != w {
				t.Errorf("OutputSinkWriter() = %v, want %v", tr.OutputSinkWriter(), w)
			}
		})
	}
}

func TestWireBuilderValidate(t *testing.T) {
	origBuilder := builder.Runner
	origValidate := validate.Runner
	t.Cleanup(func() {
		builder.Runner = origBuilder
		validate.Runner = origValidate
	})

	t.Run("nil writer clears runners without calling newFn", func(t *testing.T) {
		builder.Runner = taskrunner.NewTaskRunner()
		validate.Runner = taskrunner.NewTaskRunner()

		called := false
		newFn := func(io.Writer) *taskrunner.TaskRunner {
			called = true
			return taskrunner.NewTaskRunner()
		}

		got := WireBuilderValidate(nil, newFn)

		if called {
			t.Error("expected newFn NOT to be called for nil writer")
		}
		if got != nil {
			t.Errorf("WireBuilderValidate(nil, …) = %v, want nil", got)
		}
		if builder.Runner != nil {
			t.Error("expected builder.Runner to be literal nil")
		}
		if validate.Runner != nil {
			t.Error("expected validate.Runner to be literal nil")
		}
	})

	t.Run("non-nil writer wires runners via newFn", func(t *testing.T) {
		builder.Runner = nil
		validate.Runner = nil

		want := taskrunner.NewTaskRunner()
		var gotWriter io.Writer
		buf := &bytes.Buffer{}
		newFn := func(w io.Writer) *taskrunner.TaskRunner {
			gotWriter = w
			return want
		}

		got := WireBuilderValidate(buf, newFn)

		if gotWriter != buf {
			t.Errorf("newFn called with %v, want %v", gotWriter, buf)
		}
		if got != want {
			t.Errorf("WireBuilderValidate returned %v, want %v", got, want)
		}
		if builder.Runner != want {
			t.Error("expected builder.Runner to equal the returned runner")
		}
		if validate.Runner != want {
			t.Error("expected validate.Runner to equal the returned runner")
		}
	})

	t.Run("newFn returning nil clears runners to literal nil", func(t *testing.T) {
		builder.Runner = taskrunner.NewTaskRunner()
		validate.Runner = taskrunner.NewTaskRunner()

		newFn := func(io.Writer) *taskrunner.TaskRunner { return nil }

		got := WireBuilderValidate(&bytes.Buffer{}, newFn)

		if got != nil {
			t.Errorf("WireBuilderValidate returned %v, want nil", got)
		}
		if builder.Runner != nil {
			t.Error("expected builder.Runner to be literal nil")
		}
		if validate.Runner != nil {
			t.Error("expected validate.Runner to be literal nil")
		}
	})
}
