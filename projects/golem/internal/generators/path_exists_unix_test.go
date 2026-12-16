//go:build unix

package generators

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestPathExistsClassifiesStatErrors pins the three-way classification behind
// PathExists: only ENOENT is "absent", success is "exists", and every other stat
// failure is an error rather than being collapsed into either. FileExists is
// asserted on the same table because it must report true only for a path that
// was actually observed. The error cases are built from path shapes (a regular
// file used as a directory, a symlink cycle), not chmod, so they hold under
// uid 0 in CI.
func TestPathExistsClassifiesStatErrors(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, dir string) string
		wantExists bool
		wantErr    error
	}{
		{
			name: "regular file exists",
			setup: func(t *testing.T, dir string) string {
				return writeTestFile(t, dir, "file.txt")
			},
			wantExists: true,
		},
		{
			name:       "directory exists",
			setup:      func(_ *testing.T, dir string) string { return dir },
			wantExists: true,
		},
		{
			name:  "ENOENT is absent",
			setup: func(_ *testing.T, dir string) string { return filepath.Join(dir, "missing.txt") },
		},
		{
			name: "ENOTDIR is an error",
			setup: func(t *testing.T, dir string) string {
				return filepath.Join(writeTestFile(t, dir, "layouts"), "index.html")
			},
			wantErr: syscall.ENOTDIR,
		},
		{
			name: "ELOOP is an error",
			setup: func(t *testing.T, dir string) string {
				loop := filepath.Join(dir, "loop")
				if err := os.Symlink(loop, loop); err != nil {
					t.Fatal(err)
				}
				return loop
			},
			wantErr: syscall.ELOOP,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.setup(t, t.TempDir())
			exists, err := PathExists(path)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("PathExists(%s) error = %v, want %v", path, err, tt.wantErr)
			}
			if exists != tt.wantExists {
				t.Errorf("PathExists(%s) = %v, want %v", path, exists, tt.wantExists)
			}
			if tt.wantErr != nil && !strings.Contains(err.Error(), path) {
				t.Errorf("PathExists error %q does not name the path %s", err, path)
			}
			if got := FileExists(path); got != tt.wantExists {
				t.Errorf("FileExists(%s) = %v, want %v", path, got, tt.wantExists)
			}
		})
	}
}

// writeTestFile creates dir/name with placeholder content and returns its path.
func writeTestFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
