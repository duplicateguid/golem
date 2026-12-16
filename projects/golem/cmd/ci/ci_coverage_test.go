package ci

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// errWriter always fails, to exercise the write-error branches.
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("write fail") }

// TestDetectCmd_GetwdError covers the getwd failure branch of the detect RunE.
func TestDetectCmd_GetwdError(t *testing.T) {
	origGetwd, origDetect := getwdFn, detectShapeFn
	t.Cleanup(func() { getwdFn, detectShapeFn = origGetwd, origDetect })

	getwdFn = func() (string, error) { return "", errors.New("no cwd") }
	detectShapeFn = func(string) generators.RepoShape {
		t.Fatal("detectShapeFn must not run when getwd fails")
		return generators.RepoShape{}
	}

	cmd := NewCICmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"detect"})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("Execute() expected an error when getwd fails")
	}
	if !strings.Contains(err.Error(), "failed to get working directory") {
		t.Errorf("error = %q, want substring %q", err.Error(), "failed to get working directory")
	}
}

// TestWriteShape_WriteErrors covers the write-error branches in both render
// modes by supplying a writer that always fails.
func TestWriteShape_WriteErrors(t *testing.T) {
	tests := []struct {
		name         string
		githubOutput bool
	}{
		{name: "json", githubOutput: false},
		{name: "github-output", githubOutput: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := writeShape(errWriter{}, generators.RepoShape{}, tt.githubOutput)
			if err == nil {
				t.Fatal("writeShape() expected a write error")
			}
			if !strings.Contains(err.Error(), "writing repo shape") {
				t.Errorf("error = %q, want substring %q", err.Error(), "writing repo shape")
			}
		})
	}
}
