package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// installTestPlugin installs a valid plugin name at version, whose command is
// name, as the active version in the store of pluginDir, and returns its
// directory.
func installTestPlugin(t *testing.T, pluginDir, name, version string) string {
	t.Helper()
	return installTestManifest(t, pluginDir, validManifestYAML(name, version, name), name)
}

// installTestManifest installs manifest (YAML), with an executable command
// file, as the active version in the store of pluginDir, and returns its
// directory.
func installTestManifest(t *testing.T, pluginDir, manifest, command string) string {
	t.Helper()
	files := map[string]string{}
	if command != "" {
		files[command] = "#!/bin/sh\n"
	}
	if err := store.InstallForTest(StoreDirFor(pluginDir), manifest, files); err != nil {
		t.Fatalf("installing test plugin: %v", err)
	}
	m, err := parseManifestFile(writeTemp(t, manifest))
	if err != nil {
		t.Fatalf("reading test manifest: %v", err)
	}
	return filepath.Join(StoreDirFor(pluginDir), m.Name, m.Version)
}

// writeTemp writes manifest to a file of its own and returns its path.
func writeTemp(t *testing.T, manifest string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ManifestFileName)
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// setTestSource records src as the source of the active version of name.
func setTestSource(t *testing.T, pluginDir, name string, src *SourceInfo) {
	t.Helper()
	updateTestState(t, pluginDir, func(st *store.State) {
		p := st.Plugin(name)
		p.Versions[p.Active].Source = toStoreSource(src)
		p.Repo = stateRepo(src)
	})
}

// setTestRepo records that name was installed from repo.
func setTestRepo(t *testing.T, pluginDir, name, repo string) {
	t.Helper()
	updateTestState(t, pluginDir, func(st *store.State) { st.Plugin(name).Repo = repo })
}

// updateTestState changes the state of pluginDir's store.
func updateTestState(t *testing.T, pluginDir string, fn func(*store.State)) {
	t.Helper()
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *store.State) error { fn(st); return nil }); err != nil {
		t.Fatalf("updating the test state: %v", err)
	}
}

// installedManifestOf reads the manifest of the active version of name in
// pluginDir's store, with what the state records of it.
func installedManifestOf(pluginDir, name string) (*PluginManifest, error) {
	s, st, err := readStore(pluginDir)
	if err != nil {
		return nil, err
	}
	p := st.Plugin(name)
	if p == nil {
		return nil, fs.ErrNotExist
	}
	return ParseManifest(filepath.Join(s.VersionDir(name, p.Active), ManifestFileName))
}

// failFill makes filling a staging directory fail, by copy and by move.
func failFill(t *testing.T) {
	t.Helper()
	origCopy, origMove := copyDirFn, moveDirFn
	fail := func(string, string) error { return errors.New("simulated fill failure") }
	copyDirFn, moveDirFn = fail, fail
	t.Cleanup(func() { copyDirFn, moveDirFn = origCopy, origMove })
}

// activeVersionOf is the active version of name in pluginDir's store, or ""
// when it is not installed.
func activeVersionOf(t *testing.T, pluginDir, name string) string {
	t.Helper()
	if p := testState(t, pluginDir).Plugin(name); p != nil {
		return p.Active
	}
	return ""
}

// installHookedPlugin installs name at version with an install and update
// hook, as the active version in the store of pluginDir.
func installHookedPlugin(t *testing.T, pluginDir, name, version string) string {
	t.Helper()
	return installTestManifest(t, pluginDir, fmt.Sprintf(hookedManifest, name, version, name, name), name)
}

// testState reads the state of pluginDir's store.
func testState(t *testing.T, pluginDir string) *store.State {
	t.Helper()
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	return st
}
