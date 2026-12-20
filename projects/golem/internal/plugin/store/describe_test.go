package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSetDescribe(t *testing.T) {
	s := openTestStore(t)
	if err := InstallForTest(s.Dir(), testManifest, nil); err != nil {
		t.Fatal(err)
	}
	path, err := s.DescribePath(pluginA, version1)
	if err != nil {
		t.Fatal(err)
	}
	status := func() string {
		st, err := s.State()
		if err != nil {
			t.Fatal(err)
		}
		return st.Plugin(pluginA).Versions[version1].Describe
	}

	if err := s.SetDescribe(pluginA, version1, DescribeOK, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{}" || status() != DescribeOK {
		t.Fatalf("after ok: %q, %v, status %q", data, err, status())
	}
	if err := s.SetDescribe(pluginA, version1, DescribeFailed, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) || status() != DescribeFailed {
		t.Fatalf("after failed: %v, status %q", err, status())
	}
	if err := s.SetDescribe(pluginA, version1, DescribeFailed, nil); err != nil {
		t.Errorf("removing a missing cache: %v", err)
	}
	if err := s.SetDescribe(pluginA, version2, DescribeOK, []byte("{}")); !errors.Is(err, ErrNotInStore) {
		t.Errorf("another version: %v, want ErrNotInStore", err)
	}
	if err := s.SetDescribe("../x", version1, DescribeOK, nil); !errors.Is(err, ErrInvalidName) {
		t.Errorf("a bad name: %v, want ErrInvalidName", err)
	}
}

func TestPrune_RemovesStaleDescribeCaches(t *testing.T) {
	s := openTestStore(t)
	if err := InstallForTest(s.Dir(), testManifest, nil); err != nil {
		t.Fatal(err)
	}
	listed, _ := s.DescribePath(pluginA, version1)
	stale, _ := s.DescribePath(pluginA, version2)
	pdir, _ := s.PluginDir(pluginA)
	other := filepath.Join(pdir, "notes.json")
	for _, p := range []string{listed, stale, other} {
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Prune(pluginA); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{listed: true, stale: false, other: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", p, err == nil, want)
		}
	}
	if isStaleDescribe("..describe.json", &Plugin{}) {
		t.Error("a file that names no version is stale")
	}
}
