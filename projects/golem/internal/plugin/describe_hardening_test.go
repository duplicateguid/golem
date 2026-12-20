package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// loadedBy runs LoadDescribed in a goroutine and fails the test when it does
// not return: a FIFO in the cache's place must not hang start-up.
func loadedBy(t *testing.T, s *store.Store, binary string) *DescribeDoc {
	t.Helper()
	done := make(chan *DescribeDoc, 1)
	go func() { done <- LoadDescribed(s, descName, descVersion, binary, descManifest()) }()
	select {
	case doc := <-done:
		return doc
	case <-time.After(5 * time.Second):
		t.Fatal("LoadDescribed did not return")
		return nil
	}
}

func openDescStore(t *testing.T, pluginDir string) (*store.Store, string) {
	t.Helper()
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.DescribePath(descName, descVersion)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestLoadDescribed_RefusesALinkInPlaceOfTheCache(t *testing.T) {
	skipWithoutShell(t)
	pluginDir, _ := installDescPlugin(t, true, answerDoc, mustJSON(t, descDoc()))
	s, path := openDescStore(t, pluginDir)
	binary := filepath.Join(s.VersionDir(descName, descVersion), descCommand)
	if loadedBy(t, s, binary) == nil {
		t.Fatal("the cache is not read")
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.Rename(path, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if loadedBy(t, s, binary) != nil {
		t.Error("a link in place of the cache is trusted")
	}
}

func TestReadCapped_OnlyARegularFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := readCapped(dir, 10); err == nil {
		t.Error("a directory is read")
	}
	if _, err := readCapped(filepath.Join(dir, "missing"), 10); err == nil {
		t.Error("a missing file is read")
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readCapped(file, 10); err != nil || string(got) != "0123456789" {
		t.Errorf("readCapped = %q, %v", got, err)
	}
	if _, err := readCapped(file, 9); err == nil {
		t.Error("a file over the limit is read")
	}
}

func TestEncodeDescribeCache_IsCompactAndBounded(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(binary, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := descDoc()
	doc.Commands[0].Description = "a <b> & c"
	data, err := encodeDescribeCache(&doc, binary)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "a <b> & c") || bytes.Contains(data, []byte(`\u003c`)) {
		t.Errorf("the cache escapes HTML: %s", data)
	}
	if bytes.Contains(data, []byte("\n  ")) {
		t.Errorf("the cache is indented: %s", data)
	}

	doc.Commands[0].Description = strings.Repeat("a", describeCacheMax)
	if _, err := encodeDescribeCache(&doc, binary); err == nil || !strings.Contains(err.Error(), "over") {
		t.Errorf("an oversized cache is written: %v", err)
	}
	if _, err := encodeDescribeCache(&doc, filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("a cache of a missing binary is written")
	}
}

func TestRunPluginCompletion_OverflowIsAnError(t *testing.T) {
	skipWithoutShell(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "plugin")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nhead -c 2000000 /dev/zero\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runPluginCompletionFn(script, dir, nil, os.Environ()); err == nil || !strings.Contains(err.Error(), "over") {
		t.Errorf("an overflowing completion is used: %v", err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho a\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := runPluginCompletionFn(script, dir, nil, os.Environ()); err != nil || string(out) != "a\n" {
		t.Errorf("completion = %q, %v", out, err)
	}
}
