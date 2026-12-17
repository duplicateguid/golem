package builder

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The plugin manager's index is only of use in its package: gol reads it from
// the installed plugin (plugin spec §1.3).
func TestBuildPluginPackagesThePluginManagerIndex(t *testing.T) {
	const (
		name      = "plugin-manager"
		indexFile = "golem-plugin-index.yaml"
	)
	source := filepath.Join("..", "..", "..", "golem-"+name)
	want, err := os.ReadFile(filepath.Join(source, indexFile))
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(t.TempDir(), "golem-"+name)
	if err := os.CopyFS(project, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	artifacts := t.TempDir()

	if err := BuildPlugin(PluginBuildOptions{
		ProjectDir: project, PluginName: name, ArtifactDir: artifacts, SkipBuild: true, NoDescriptor: true,
	}); err != nil {
		t.Fatal(err)
	}

	tarball := filepath.Join(artifacts, "golem-plugin-"+name+"-"+runtime.GOOS+"-"+runtime.GOARCH+".tar.gz")
	if got := tarEntry(t, tarball, indexFile); string(got) != string(want) {
		t.Errorf("packaged %s = %q, want the module's file", indexFile, got)
	}
}

// tarEntry is the content of the entry called name in the tarball at path.
func tarEntry(t *testing.T, path, name string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			t.Fatalf("%s holds no %s", path, name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Clean(h.Name) == name {
			data, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
	}
}
