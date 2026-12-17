package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

func readStub(t *testing.T, configDir string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(semverStubDir(configDir), "bin", "golem-semver"))
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestEnsureSemverStubKeepsAnInstalledOne(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureSemverStub(dir); err != nil {
		t.Fatal(err)
	}
	if got := readStub(t, dir); got != SemverRepoVersionStub {
		t.Errorf("stub = %q, want the default", got)
	}
	const own = "#!/bin/sh\nexit 3\n"
	if err := InstallSemverStub(dir, own); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSemverStub(dir); err != nil {
		t.Fatal(err)
	}
	if got := readStub(t, dir); got != own {
		t.Errorf("stub = %q, want the installed one kept", got)
	}
}

// The stand-in is installed in the plugin store, as an install puts it.
func TestSemverStubIsInTheStore(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureSemverStub(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins")); !os.IsNotExist(err) {
		t.Errorf("the stand-in made a flat plugin directory: %v", err)
	}
	l, err := plugin.LocateIn(filepath.Join(dir, "plugins"), semverName)
	if err != nil || l.Version != semverVersion || l.Dir != semverStubDir(dir) {
		t.Fatalf("LocateIn = %+v, %v", l, err)
	}
}

// A flat install, as gol made before the plugin store, still runs: start-up
// migrates it (§7.6), and its command resolves the version.
func TestFlatSemverStubRunsAfterMigration(t *testing.T) {
	dir := t.TempDir()
	if err := InstallFlatSemverStub(dir, SemverRepoVersionStub); err != nil {
		t.Fatal(err)
	}
	plugins, unloadable, err := plugin.DiscoverAll(filepath.Join(dir, "plugins"))
	if err != nil || len(unloadable) != 0 || len(plugins) != 1 {
		t.Fatalf("DiscoverAll = %v, %v, %v", plugins, unloadable, err)
	}
	if got := plugins[0].Dir; got != semverStubDir(dir) {
		t.Errorf("semver runs from %s, want the store's %s", got, semverStubDir(dir))
	}
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "version.yaml"), []byte("major: 2\nminor: 3\npatch: 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(plugins[0].BinaryPath, "repo-version", "--json")
	cmd.Dir = work
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("running the migrated stand-in: %v", err)
	}
	if want := `"base_version":"2.3.4"`; !strings.Contains(string(out), want) {
		t.Errorf("output = %s, want %s", out, want)
	}
}

func TestSemverStubFailsOnAnUnusableConfigDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureSemverStub(file); err == nil {
		t.Error("EnsureSemverStub succeeded under a file")
	}
	if err := InstallSemverStub(file, ""); err == nil {
		t.Error("InstallSemverStub succeeded under a file")
	}
	if err := InstallFlatSemverStub(file, ""); err == nil {
		t.Error("InstallFlatSemverStub succeeded under a file")
	}
}
