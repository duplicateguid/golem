package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestReadKinds: a lock or declaration that is there but is a link, a FIFO, a
// directory or too large is invalid, not an unclassified failure; a missing
// one stays not-exist.
func TestReadKinds(t *testing.T) {
	reads := []struct {
		name    string
		path    func(Workspace) string
		read    func(Workspace) error
		invalid error
	}{
		{"lock", Workspace.LockPath, func(w Workspace) error { _, err := ReadLock(w); return err }, ErrInvalidLock},
		{"declaration", Workspace.DeclarationPath,
			func(w Workspace) error { _, err := ReadDeclaration(w); return err }, ErrInvalidDeclaration},
	}
	shapes := []struct {
		name  string
		make  func(t *testing.T, path string)
		extra string
	}{
		{"symlink", func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "target")
			writeFile(t, target, "x")
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}, ErrNotRegular.Error()},
		{"fifo", func(t *testing.T, path string) {
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Skip("no fifo here:", err)
			}
		}, ErrNotRegular.Error()},
		{"directory", func(t *testing.T, path string) { mkdir(t, path) }, ErrNotRegular.Error()},
		{"oversize", func(t *testing.T, path string) {
			writeFile(t, path, strings.Repeat("a", maxFileBytes+1))
		}, "larger than"},
	}
	for _, r := range reads {
		t.Run(r.name+"/missing", func(t *testing.T) {
			w := Workspace{Root: t.TempDir()}
			if err := r.read(w); !errors.Is(err, os.ErrNotExist) || errors.Is(err, r.invalid) {
				t.Errorf("missing = %v, want not-exist only", err)
			}
		})
		for _, s := range shapes {
			t.Run(r.name+"/"+s.name, func(t *testing.T) {
				w := Workspace{Root: t.TempDir()}
				mkdir(t, w.Root, DirName)
				s.make(t, r.path(w))
				err := r.read(w)
				if !errors.Is(err, r.invalid) || !strings.Contains(err.Error(), s.extra) {
					t.Errorf("%s = %v, want %v mentioning %q", s.name, err, r.invalid, s.extra)
				}
			})
		}
	}
}
