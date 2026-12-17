package harness

import (
	"os"
	"path/filepath"
	"testing"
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
}
