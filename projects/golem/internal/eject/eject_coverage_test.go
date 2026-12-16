package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestWriteFileAtomic_Success verifies the happy path writes the exact bytes and
// leaves no temp file behind in the directory.
func TestWriteFileAtomic_Success(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "out.yaml")
	want := []byte("version: \"3\"\n")

	if err := writeFileAtomic(target, want); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("contents = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".golem-eject-") {
			t.Errorf("temp file leaked: %s", e.Name())
		}
	}
	if len(entries) != 1 {
		t.Errorf("dir has %d entries, want exactly 1 (the target)", len(entries))
	}
}

// TestWriteFileAtomic_Errors covers the CreateTemp failure (parent is a regular
// file → ENOTDIR) and both Rename failures (target is an empty directory, and
// target is a non-empty directory), asserting the temp file is never leaked.
func TestWriteFileAtomic_Errors(t *testing.T) {
	tests := []struct {
		name    string
		build   func(t *testing.T, dir string) string
		wantSub string
	}{
		{
			name: "create temp fails under a regular file",
			build: func(t *testing.T, dir string) string {
				writeFile(t, dir, "blocker", "x")
				return filepath.Join(dir, "blocker", "out.yaml")
			},
			wantSub: "creating temp file",
		},
		{
			name: "rename fails onto an empty directory",
			build: func(t *testing.T, dir string) string {
				target := filepath.Join(dir, "adir")
				mkdirs(t, dir, "adir")
				return target
			},
			wantSub: "renaming temp file",
		},
		{
			name: "rename fails onto a non-empty directory",
			build: func(t *testing.T, dir string) string {
				target := filepath.Join(dir, "adir")
				mkdirs(t, target, "child")
				return target
			},
			wantSub: "renaming temp file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			target := tt.build(t, dir)

			err := writeFileAtomic(target, []byte("data"))
			if err == nil {
				t.Fatal("expected writeFileAtomic to fail")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q missing %q", err.Error(), tt.wantSub)
			}
			// The deferred Remove must clean the temp file up on every failure.
			entries, rerr := os.ReadDir(dir)
			if rerr != nil {
				t.Fatalf("readdir: %v", rerr)
			}
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".golem-eject-") {
					t.Errorf("temp file leaked after failure: %s", e.Name())
				}
			}
		})
	}
}

// TestRemoveMappingEntry covers the nil-mapping guard, the absent-key path and a
// successful removal, asserting the surviving keys afterwards.
func TestRemoveMappingEntry(t *testing.T) {
	twoKeys := func() *yaml.Node {
		return mapping(scalar("a"), scalar("1"), scalar("b"), scalar("2"))
	}
	tests := []struct {
		name     string
		node     func() *yaml.Node
		key      string
		wantOK   bool
		wantKeys string
	}{
		{name: "nil mapping", node: func() *yaml.Node { return nil }, key: "a"},
		{name: "absent key", node: twoKeys, key: "missing", wantKeys: "a,b"},
		{name: "present key", node: twoKeys, key: "a", wantOK: true, wantKeys: "b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := tt.node()
			if got := removeMappingEntry(node, tt.key); got != tt.wantOK {
				t.Fatalf("removeMappingEntry = %v, want %v", got, tt.wantOK)
			}
			if node == nil {
				return
			}
			if got := keysOf(node); strings.Join(got, ",") != tt.wantKeys {
				t.Errorf("keys after remove = %v, want %v", got, tt.wantKeys)
			}
		})
	}
}
