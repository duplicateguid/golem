package preflight

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

func TestRun_CreatesTheConfigDirOnlyForToolchainWork(t *testing.T) {
	toolchain := Scope{Operations: []toolreq.Operation{toolreq.OpBuild}}
	tests := []struct {
		name     string
		scope    Scope
		readOnly bool
		exists   bool
		want     bool
	}{
		{name: "toolchain command", scope: toolchain, want: true},
		{name: "preview", scope: toolchain, readOnly: true},
		{name: "no tools", scope: Scope{}},
		{name: "preview, existing dir", scope: toolchain, readOnly: true, exists: true, want: true},
		{name: "no tools, existing dir", scope: Scope{}, exists: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(SkipEnvVar, "")
			dir := filepath.Join(t.TempDir(), "golem")
			if tt.exists {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}

			err := Run(Options{ConfigDir: dir, Scope: tt.scope, ReadOnly: tt.readOnly, Stderr: io.Discard})
			if err != nil {
				t.Fatalf("Run() = %v", err)
			}
			_, statErr := os.Stat(StampPath(dir))
			if got := statErr == nil; got != tt.want {
				t.Errorf("stamped = %v, want %v", got, tt.want)
			}
			if _, err := os.Stat(dir); !tt.want && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Stat(dir) = %v, want it left absent", err)
			}
		})
	}
}
