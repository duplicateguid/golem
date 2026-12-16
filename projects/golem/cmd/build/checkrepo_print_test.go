package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureBuildStderr redirects os.Stderr around fn and returns what was written.
func captureBuildStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w

	fn()

	_ = w.Close()
	os.Stderr = orig

	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, readErr := r.Read(buf)
		sb.Write(buf[:n])
		if readErr != nil {
			break
		}
	}
	return sb.String()
}

// TestCheckRepoReady_DoesNotPrintTheError covers the third copy of the duplicated error.
//
// `gol build go myapp` emitted the failure three times: once here, once in
// cmdlog.WrapRunE, and once from the CLI's error handler. The comment that
// justified this print — "Guard errors are printed to stderr because WrapRunE
// silences cobra's automatic error output" — was false on both counts: WrapRunE
// silences nothing, and fang already silences cobra on the root command.
//
// Both directions are asserted. The error must still be RETURNED, because a
// guard that neither prints nor returns would fail the build silently, which is
// far worse than printing it three times.
func TestCheckRepoReady_DoesNotPrintTheError(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, dir string)
		wantErr     bool
		wantErrText string
	}{
		{
			name:        "not a golem repository",
			setup:       func(*testing.T, string) {},
			wantErr:     true,
			wantErrText: "Not a golem-managed repository",
		},
		{
			name: "a golem repository with nothing to build",
			setup: func(t *testing.T, dir string) {
				writeVersionYAML(t, dir)
			},
			wantErr:     true,
			wantErrText: "Nothing to build",
		},
		{
			name: "a buildable golem repository passes",
			setup: func(t *testing.T, dir string) {
				writeVersionYAML(t, dir)
				if err := os.MkdirAll(filepath.Join(dir, "projects", "app"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.setup(t, dir)

			var err error
			stderr := captureBuildStderr(t, func() { err = checkRepoReady(dir) })

			if tt.wantErr {
				if err == nil {
					t.Fatal("checkRepoReady returned nil, want an error")
				}
				if !strings.Contains(err.Error(), tt.wantErrText) {
					t.Errorf("error = %v, want it to mention %q", err, tt.wantErrText)
				}
				if strings.Contains(stderr, tt.wantErrText) {
					t.Errorf("checkRepoReady printed the error itself, adding a third copy:\n%s", stderr)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkRepoReady = %v, want nil", err)
			}
			if stderr != "" {
				t.Errorf("a passing guard wrote to stderr: %q", stderr)
			}
		})
	}
}

// TestCheckRepoReady_PreservesTheRemediationLine asserts what the renderer is
// then responsible for keeping intact: the guard's error is genuinely
// two-part, so collapsing it has something real to destroy.
func TestCheckRepoReady_PreservesTheRemediationLine(t *testing.T) {
	err := checkRepoReady(t.TempDir())
	if err == nil {
		t.Fatal("checkRepoReady returned nil, want an error")
	}

	lines := strings.Split(err.Error(), "\n")
	if len(lines) < 3 {
		t.Fatalf("the guard error is %d line(s); it must carry a diagnosis, a blank line and a remediation:\n%s",
			len(lines), err.Error())
	}
	if !strings.Contains(lines[0], "Not a golem-managed repository") {
		t.Errorf("first line is not the diagnosis: %q", lines[0])
	}
	if strings.TrimSpace(lines[1]) != "" {
		t.Errorf("second line is not blank: %q", lines[1])
	}
	if !strings.Contains(err.Error(), "gol generate all") {
		t.Error("the remediation does not name the command that fixes the problem")
	}
}

// writeVersionYAML stamps dir as a golem-managed repository.
func writeVersionYAML(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "version.yaml"), []byte("major: 1\nminor: 0\npatch: 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
