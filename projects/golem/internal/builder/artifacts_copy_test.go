package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCopyBuildArtifacts_DestinationFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T) (src, dst string)
		wantErr string
	}{
		{
			name: "artifact directory cannot be created",
			setup: func(t *testing.T) (string, string) {
				src := t.TempDir()
				if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("x"), 0600); err != nil {
					t.Fatalf("setup: %v", err)
				}
				// A dangling symlink as the parent lets safeRemoveAll
				// succeed (nothing to remove) while MkdirAll fails.
				base := t.TempDir()
				dangling := filepath.Join(base, "dangling")
				if err := os.Symlink(filepath.Join(base, "absent"), dangling); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				return src, filepath.Join(dangling, "artifacts")
			},
			wantErr: "creating artifact directory",
		},
		{
			name: "nested directories are copied recursively",
			setup: func(t *testing.T) (string, string) {
				src := t.TempDir()
				if err := os.MkdirAll(filepath.Join(src, "sub"), 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				if err := os.WriteFile(filepath.Join(src, "sub", "f.txt"), []byte("x"), 0600); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return src, filepath.Join(t.TempDir(), "artifacts")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, dst := tt.setup(t)

			err := copyBuildArtifacts(src, dst)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("copyBuildArtifacts() error = %v, want nil", err)
				}
				if _, statErr := os.Stat(filepath.Join(dst, "sub", "f.txt")); statErr != nil {
					t.Errorf("nested file was not copied: %v", statErr)
				}
				return
			}
			if err == nil {
				t.Fatalf("copyBuildArtifacts() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("copyBuildArtifacts() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestCopyDir_NestedFailurePropagates(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "f.txt"), []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	dst := t.TempDir()
	// Occupy the nested destination file path with a directory so the
	// recursive copyDir call fails on the inner copyFile.
	if err := os.MkdirAll(filepath.Join(dst, "sub", "f.txt"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := copyDir(src, dst); err == nil {
		t.Error("copyDir() error = nil, want the nested copy failure to propagate")
	}
}
