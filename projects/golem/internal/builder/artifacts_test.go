package builder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ── copyDir tests ──────────────────────────────────────────────────────────

func TestCopyDir(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, src string)
		check func(t *testing.T, dst string)
	}{
		{
			name:  "empty directory",
			setup: func(t *testing.T, src string) {},
			check: func(t *testing.T, dst string) {
				entries, err := os.ReadDir(dst)
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 0 {
					t.Errorf("expected empty dst, got %d entries", len(entries))
				}
			},
		},
		{
			name: "files and subdirectories",
			setup: func(t *testing.T, src string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(src, "file1.txt"), []byte("hello"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(src, "file2.txt"), []byte("world"), 0644); err != nil {
					t.Fatal(err)
				}
				sub := filepath.Join(src, "subdir")
				if err := os.MkdirAll(sub, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(sub, "nested.txt"), []byte("nested"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, dst string) {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(dst, "file1.txt"))
				if err != nil {
					t.Fatalf("file1.txt not copied: %v", err)
				}
				if string(data) != "hello" {
					t.Errorf("expected 'hello', got %q", string(data))
				}
				data, err = os.ReadFile(filepath.Join(dst, "file2.txt"))
				if err != nil {
					t.Fatalf("file2.txt not copied: %v", err)
				}
				if string(data) != "world" {
					t.Errorf("expected 'world', got %q", string(data))
				}
				data, err = os.ReadFile(filepath.Join(dst, "subdir", "nested.txt"))
				if err != nil {
					t.Fatalf("nested.txt not copied: %v", err)
				}
				if string(data) != "nested" {
					t.Errorf("expected 'nested', got %q", string(data))
				}
			},
		},
		{
			name: "deeply nested structure",
			setup: func(t *testing.T, src string) {
				t.Helper()
				deep := filepath.Join(src, "a", "b", "c")
				if err := os.MkdirAll(deep, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(deep, "deep.txt"), []byte("deep"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			check: func(t *testing.T, dst string) {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(dst, "a", "b", "c", "deep.txt"))
				if err != nil {
					t.Fatalf("deep.txt not copied: %v", err)
				}
				if string(data) != "deep" {
					t.Errorf("expected 'deep', got %q", string(data))
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := t.TempDir()
			dst := t.TempDir()

			tt.setup(t, src)

			if err := copyDir(src, dst); err != nil {
				t.Fatalf("copyDir failed: %v", err)
			}

			tt.check(t, dst)
		})
	}
}

func TestCopyDir_NonexistentSource(t *testing.T) {
	dst := t.TempDir()
	err := copyDir("/nonexistent/source/dir", dst)
	if err == nil {
		t.Fatal("expected error for non-existent source, got nil")
	}
}

func TestCopyDir_UnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "secret.txt"), []byte("data"), 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(src, "secret.txt"), 0644) })

	dst := t.TempDir()
	err := copyDir(src, dst)
	if err == nil {
		t.Fatal("expected error for unreadable file")
	}
}

func TestCopyDir_ReadOnlyDest(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "file.txt"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(dst, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dst, 0755) })

	err := copyDir(src, dst)
	if err == nil {
		t.Fatal("expected error for read-only destination")
	}
}

func TestCopyDir_MkdirAllSubdirError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	src := t.TempDir()
	sub := filepath.Join(src, "subdir")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(dst, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dst, 0755) })

	err := copyDir(src, dst)
	if err == nil {
		t.Fatal("expected error for MkdirAll in read-only dest")
	}
}

// ── safeRemoveAll / isDangerousRemovalTarget tests ─────────────────────────

func TestSafeRemoveAll(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{name: "root", path: "/", wantErr: true},
		{name: "dot", path: ".", wantErr: true},
		{name: "dotdot", path: "..", wantErr: true},
		{name: "home dir", path: homeDir(), wantErr: true},
		{name: "valid deep path", path: "", wantErr: false}, // set dynamically below
	}

	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "artifacts")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "f.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	tests[len(tests)-1].path = targetDir

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := safeRemoveAll(tc.path)
			if tc.wantErr && err == nil {
				t.Errorf("expected error for path %q, got nil", tc.path)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error for path %q: %v", tc.path, err)
			}
		})
	}

	if _, err := os.Stat(targetDir); !os.IsNotExist(err) {
		t.Error("expected target dir to be removed")
	}
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func TestIsDangerousRemovalTarget(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		dangerous bool
	}{
		{name: "empty", path: "", dangerous: true},
		{name: "dot", path: ".", dangerous: true},
		{name: "dotdot", path: "..", dangerous: true},
		{name: "root", path: "/", dangerous: true},
		{name: "home", path: homeDir(), dangerous: true},
		{name: "normal path", path: "/tmp/artifacts", dangerous: false},
		{name: "relative path", path: "artifacts/projects/app", dangerous: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isDangerousRemovalTarget(filepath.Clean(tc.path))
			if got != tc.dangerous {
				t.Errorf("isDangerousRemovalTarget(%q) = %v, want %v", tc.path, got, tc.dangerous)
			}
		})
	}
}

// ── copyBuildArtifacts tests ───────────────────────────────────────────────

func TestCopyBuildArtifacts_EmptyArtifactDir(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}

	err := copyBuildArtifacts(src, "")
	if err == nil {
		t.Fatal("expected error for empty artifactDir")
	}
	if !strings.Contains(err.Error(), "must not be empty") {
		t.Errorf("expected 'must not be empty' error, got: %v", err)
	}
}

func TestCopyBuildArtifacts_NoSourceDir(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "nonexistent")
	dst := filepath.Join(tmp, "dst")

	err := copyBuildArtifacts(src, dst)
	if err != nil {
		t.Fatalf("expected nil error when source doesn't exist, got: %v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Error("expected dst to not exist")
	}
}

func TestCopyBuildArtifacts_DestInsideSource(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "app.jar"), []byte("jar"), 0644); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(src, "projects", "app")
	err := copyBuildArtifacts(src, dst)
	if err != nil {
		t.Fatalf("expected nil error for dest-inside-source, got: %v", err)
	}
}

func TestCopyBuildArtifacts_DestEqualsSource(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	err := copyBuildArtifacts(src, src)
	if err != nil {
		t.Fatalf("expected nil error for dest==source, got: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "f.txt")); err != nil {
		t.Error("expected file to still exist")
	}
}

// TestCopyBuildArtifacts_CleansDestination pins the ownership rule: the
// destination entries this build is about to write are removed first, and
// content golem did not produce is left alone. Wiping the destination
// wholesale is what destroyed user files on a successful, exit-0 build.
func TestCopyBuildArtifacts_CleansDestination(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src-artifacts")
	dst := filepath.Join(tmp, "dst", "artifacts")

	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "new.txt"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(dst, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "new.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "stale.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := writeArtifactManifest(dst, []string{"new.txt", "stale.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "unowned.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := copyBuildArtifacts(src, dst); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dst, "stale.txt")); !os.IsNotExist(err) {
		t.Error("expected the recorded stale.txt to be removed")
	}
	if _, err := os.Stat(filepath.Join(dst, "unowned.txt")); err != nil {
		t.Errorf("expected unowned.txt to be preserved: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "new.txt"))
	if err != nil {
		t.Fatalf("expected new.txt to exist: %v", err)
	}
	if string(data) != "new" {
		t.Errorf("expected 'new', got %q", string(data))
	}
}

func TestCopyBuildArtifacts_DangerousDestReturnsError(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	err := copyBuildArtifacts(src, "/")
	if err == nil {
		t.Fatal("expected error for dangerous destination path")
	}
	if !strings.Contains(err.Error(), "cleaning artifact directory") {
		t.Errorf("expected 'cleaning artifact directory' error, got: %v", err)
	}
	if !errors.Is(err, ErrUnsafeCleanTarget) {
		t.Errorf("expected the error to wrap ErrUnsafeCleanTarget, got: %v", err)
	}
}

func TestCopyBuildArtifacts_StatPermissionError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "artifacts")
	if err := os.MkdirAll(src, 0000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(src, 0755) }()

	inner := filepath.Join(src, "sub")
	dst := filepath.Join(tmp, "dst")

	err := copyBuildArtifacts(inner, dst)
	if err == nil {
		t.Fatal("expected error for stat permission failure")
	}
	if !strings.Contains(err.Error(), "checking artifacts directory") {
		t.Errorf("expected 'checking artifacts directory' error, got: %v", err)
	}
}
