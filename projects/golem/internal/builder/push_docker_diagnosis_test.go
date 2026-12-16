package builder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// TestRunDockerCaptured_DiagnosesDockerFailures asserts the captured docker
// path reports a missing CLI and a dead daemon through the shared errors.
func TestRunDockerCaptured_DiagnosesDockerFailures(t *testing.T) {
	tests := []struct {
		name   string
		script string // empty means no docker on PATH
		check  func(error) bool
	}{
		{name: "docker is missing", check: func(err error) bool {
			var notFound *toolexec.NotFoundError
			return errors.As(err, &notFound)
		}},
		{name: "daemon is unreachable", script: "exit 1", check: func(err error) bool {
			var down *toolexec.DaemonError
			return errors.As(err, &down)
		}},
		{name: "docker succeeds", script: "exit 0", check: func(err error) bool { return err == nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.script != "" {
				fake := filepath.Join(dir, toolexec.Docker)
				if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir)

			if _, err := runDockerCaptured("rmi", "-f", "app:1"); !tt.check(err) {
				t.Errorf("runDockerCaptured() error = %v", err)
			}
		})
	}
}
