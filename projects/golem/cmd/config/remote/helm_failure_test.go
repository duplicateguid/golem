package remote

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// TestHelmFailure asserts a best-effort helm failure reports what helm printed,
// or, when helm never ran, that it is missing and how to get it.
func TestHelmFailure(t *testing.T) {
	const output = "Error: repository not reachable"
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "helm ran and failed", err: errors.New("exit status 1"), want: output},
		{name: "helm is missing", err: &exec.Error{Name: toolexec.Helm, Err: exec.ErrNotFound},
			want: "gol tools install helm"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := helmFailure([]byte(output), tc.err); !strings.Contains(got, tc.want) {
				t.Errorf("helmFailure() = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}
