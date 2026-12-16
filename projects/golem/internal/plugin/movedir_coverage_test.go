package plugin

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// sameFilesystem reports whether two paths live on the same device, which
// decides whether os.Rename between them can produce EXDEV.
func sameFilesystem(t *testing.T, a, b string) bool {
	t.Helper()
	var sa, sb syscall.Stat_t
	if err := syscall.Stat(a, &sa); err != nil {
		t.Fatalf("stat %s: %v", a, err)
	}
	if err := syscall.Stat(b, &sb); err != nil {
		t.Fatalf("stat %s: %v", b, err)
	}
	return sa.Dev == sb.Dev
}

// TestMoveDir_CrossDeviceFallback covers the EXDEV branch of moveDir, where
// os.Rename cannot work because source and destination are on different
// filesystems and the copy-then-remove fallback has to take over.
func TestMoveDir_CrossDeviceFallback(t *testing.T) {
	const shm = "/dev/shm"
	if _, err := os.Stat(shm); err != nil {
		t.Skipf("%s is unavailable, so a cross-device rename cannot be staged: %v", shm, err)
	}
	tmp := t.TempDir()
	if sameFilesystem(t, tmp, shm) {
		t.Skipf("%s and %s are on the same filesystem, so EXDEV cannot be produced", tmp, shm)
	}

	src, err := os.MkdirTemp(shm, "golem-movedir-*")
	if err != nil {
		t.Skipf("cannot create a directory on %s: %v", shm, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(src) })

	if err := os.MkdirAll(filepath.Join(src, "nested"), 0700); err != nil {
		t.Fatalf("seeding nested directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, "nested", "file.txt"), []byte("payload"), 0600); err != nil {
		t.Fatalf("seeding nested file: %v", err)
	}

	// Confirm the EXDEV precondition rather than assuming it, so this test
	// cannot quietly pass through the plain-rename path instead.
	dst := filepath.Join(tmp, "moved")
	if renameErr := os.Rename(src, dst); renameErr == nil {
		t.Fatal("expected a cross-device rename to fail with EXDEV")
	}

	if err := moveDir(src, dst); err != nil {
		t.Fatalf("moveDir() error = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dst, "nested", "file.txt"))
	if err != nil {
		t.Fatalf("reading moved file: %v", err)
	}
	if string(got) != "payload" {
		t.Errorf("moved file content = %q, want %q", got, "payload")
	}
	// A move, not a copy: the source must be gone.
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Errorf("source still exists after moveDir (stat err = %v)", err)
	}
}
