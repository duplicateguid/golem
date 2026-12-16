package globalcfg

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionWriteFile(t *testing.T) {
	const old, data = "a: 0\n", "a: 1\n"
	tests := []struct {
		name        string
		existing    string // "" = no file
		mode        os.FileMode
		dryRun      bool
		want        FileResult // Path, Target and Backup are filled in
		wantBackup  bool
		wantContent string
	}{
		{"new file gets 0644", "", 0o644, false, FileResult{Changed: true, Wrote: true}, false, data},
		{"existing mode preserved and backed up", old, 0o600, false, FileResult{Existed: true, Changed: true, Wrote: true}, true, data},
		{"identical bytes: no write, no backup", data, 0o640, false, FileResult{Existed: true}, false, data},
		{"dry run reports without writing", old, 0o644, true, FileResult{Existed: true, Changed: true}, false, old},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nested", "dir", "aqua.yaml")
			if tc.existing != "" {
				writeFile(t, path, tc.existing, tc.mode)
			}
			res, err := NewSession().WriteFile(path, []byte(data), tc.dryRun)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.want
			want.Path, want.Target = path, path
			if tc.wantBackup {
				want.Backup = path + backupSuffix
				assertFile(t, want.Backup, tc.existing, tc.mode)
			}
			if res != want {
				t.Errorf("got %+v, want %+v", res, want)
			}
			assertFile(t, path, tc.wantContent, tc.mode)
		})
	}
}

func assertSymlink(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s was replaced instead of its target", path)
	}
}

func assertFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if got := readFile(t, path); got != content {
		t.Errorf("%s content = %q, want %q", path, got, content)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != mode {
		t.Errorf("%s mode = %v, want %v", path, fi.Mode().Perm(), mode)
	}
}

// symlinkChain links sub/link0 -> target, sub/link1 -> link0, ... and returns
// the outermost link.
func symlinkChain(t *testing.T, sub, target string, n int) string {
	t.Helper()
	link := target
	for i := range n {
		next := filepath.Join(sub, fmt.Sprintf("link%d", i))
		rel, err := filepath.Rel(sub, link)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(rel, next); err != nil {
			t.Fatal(err)
		}
		link = next
	}
	return link
}

func TestBackupNamingAndOncePerSession(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aqua.yaml")
	writeFile(t, path, "v0\n", 0o644)
	writeFile(t, path+".bak", "older\n", 0o644)

	s := NewSession()
	r1, err := s.WriteFile(path, []byte("v1\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if r1.Backup != path+".bak.1" {
		t.Fatalf("backup = %q, want .bak.1", r1.Backup)
	}
	r2, err := s.WriteFile(path, []byte("v2\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Backup != "" || !r2.Wrote {
		t.Fatalf("second write in a session: %+v", r2)
	}
	r3, err := NewSession().WriteFile(path, []byte("v3\n"), false)
	if err != nil {
		t.Fatal(err)
	}
	if r3.Backup != path+".bak.2" {
		t.Fatalf("new session backup = %q, want .bak.2", r3.Backup)
	}
	for p, want := range map[string]string{path + ".bak": "older\n", path + ".bak.1": "v0\n", path + ".bak.2": "v2\n", path: "v3\n"} {
		if got := readFile(t, p); got != want {
			t.Errorf("%s = %q, want %q", p, got, want)
		}
	}
}

func TestWriteFileThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name     string
		existing bool
		chain    int
	}{
		{"existing target", true, 1},
		{"dangling target", false, 1},
		{"dangling chain", false, 2},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sub := filepath.Join(dir, fmt.Sprint(i))
			target := filepath.Join(sub, "real", "aqua.yaml")
			writeFile(t, target, "old\n", 0o600)
			want := FileResult{Target: target, Existed: true, Changed: true, Wrote: true, Backup: target + backupSuffix}
			if !tc.existing {
				_ = os.Remove(target)
				want.Existed, want.Backup = false, ""
			}
			want.Path = symlinkChain(t, sub, target, tc.chain)
			res, err := NewSession().WriteFile(want.Path, []byte("new\n"), false)
			if err != nil {
				t.Fatal(err)
			}
			if res != want {
				t.Errorf("got %+v, want %+v", res, want)
			}
			assertSymlink(t, want.Path)
			if got := readFile(t, target); got != "new\n" {
				t.Errorf("target = %q", got)
			}
		})
	}
}

func TestWriteFileErrors(t *testing.T) {
	dir := t.TempDir()
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink("loop", loop); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "file")
	writeFile(t, blocker, "x", 0o644)
	isDir := filepath.Join(dir, "adir")
	if err := os.MkdirAll(isDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"symlink loop":     loop,
		"parent is a file": filepath.Join(blocker, "aqua.yaml"),
		"target is a dir":  isDir,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewSession().WriteFile(path, []byte("a"), false); err == nil {
				t.Fatal("want error")
			}
		})
	}
}
