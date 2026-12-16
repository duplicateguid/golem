package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setActive(t *testing.T, dir string) *File {
	t.Helper()
	f := load(t, dir)
	if err := f.SetActive("a"); err != nil {
		t.Fatal(err)
	}
	return f
}

const oneCluster = "clusters:\n  a:\n    kube-context: x\n"

func TestSaveMode(t *testing.T) {
	tests := []struct {
		name    string
		content string
		mode    fs.FileMode
		want    fs.FileMode
	}{
		{name: "shared", content: oneCluster, mode: 0o644, want: 0o644},
		{name: "group", content: oneCluster, mode: 0o640, want: 0o640},
		{name: "private", content: oneCluster, mode: 0o600, want: 0o600},
		{name: "s3 keys", content: oneCluster + "    s3:\n      secret-key: s\n", mode: 0o644, want: 0o600},
		{name: "nested credential", content: oneCluster + "credentials:\n  - value: v\n", mode: 0o664, want: 0o600},
		{name: "secret under non-string keys", content: oneCluster + "other:\n  1:\n    token: t\n", mode: 0o644, want: 0o600},
		{name: "secret map", content: oneCluster + "token:\n  1: [v]\n", mode: 0o644, want: 0o600},
		{name: "metadata only", content: oneCluster + "password-required: true\ntoken: ''\nsecret: {}\n", mode: 0o644, want: 0o644},
		{name: "numeric password", content: oneCluster + "password: 1234\n", mode: 0o644, want: 0o600},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeConfig(t, tt.content)
			path := filepath.Join(dir, FileName)
			if err := os.Chmod(path, tt.mode); err != nil {
				t.Fatal(err)
			}
			save(t, setActive(t, dir))
			assertMode(t, path, tt.want)
		})
	}
}

func assertMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("mode = %o, want %o", got, want)
	}
}

func TestSaveNewFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made")
	f := load(t, dir)
	if err := f.Add("a", Cluster{KubeContext: "x"}); err != nil {
		t.Fatal(err)
	}
	save(t, f)
	assertMode(t, f.Path(), 0o644)
}

func TestSaveKeepsSymlink(t *testing.T) {
	realPath := filepath.Join(writeConfig(t, oneCluster), FileName)
	dir := t.TempDir()
	link := filepath.Join(dir, FileName)
	rel, err := filepath.Rel(dir, realPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}
	save(t, setActive(t, dir))
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("link was replaced: %v", err)
	}
	assertContains(t, read(t, realPath), "active-cluster: a")
}

func TestSaveFailures(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name    string
		damage  func(t *testing.T, path string)
		wantErr string
	}{
		{name: "read-only file", wantErr: "read-only", damage: func(t *testing.T, path string) {
			if err := os.Chmod(path, 0o444); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "symlink loop", wantErr: "symbolic links", damage: func(t *testing.T, path string) {
			if err := errors.Join(os.Remove(path), os.Symlink(FileName, path)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "stat fails", wantErr: "not a directory", damage: func(t *testing.T, path string) {
			file := filepath.Join(t.TempDir(), "f")
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(os.Remove(path), os.Symlink(filepath.Join(file, "below"), path)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "temporary file cannot be made", wantErr: "not a directory", damage: func(*testing.T, string) {
			renameFn = func(string, string) error { return boom }
			createTempFn = func(string, string) (*os.File, error) { return nil, errors.New("not a directory") }
		}},
		{name: "short write", wantErr: "boom", damage: func(*testing.T, string) {
			tempFileWriteAll = func(*os.File, []byte) (int, error) { return 0, boom }
		}},
		{name: "rename", wantErr: "boom", damage: func(*testing.T, string) {
			renameFn = func(string, string) error { return boom }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreSeams(t)
			dir := writeConfig(t, oneCluster)
			f := setActive(t, dir)
			tt.damage(t, f.Path())
			err := f.Save()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Save() error = %v, want %q", err, tt.wantErr)
			}
			assertNoTempFiles(t, dir)
		})
	}
}

func restoreSeams(t *testing.T) {
	t.Helper()
	create, rename, write := createTempFn, renameFn, tempFileWriteAll
	t.Cleanup(func() { createTempFn, renameFn, tempFileWriteAll = create, rename, write })
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %v, want only %s", entries, FileName)
	}
}

func TestWriteAtomicCannotMakeParent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(filepath.Join(file, "sub", FileName), nil, 0o600, nil); err == nil {
		t.Error("writeAtomic() error = nil")
	}
}
