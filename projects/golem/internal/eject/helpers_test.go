package eject

import (
	"os"
	"path/filepath"
	"testing"
)

// writeFile writes content to <dir>/<name>, failing the test on error.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", name, err)
	}
}

// readFile reads <dir>/<name>, failing the test on error.
func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(data)
}

// fileExists reports whether <dir>/<name> exists.
func fileExists(t *testing.T, dir, name string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// mkdirs creates each relative directory path under root.
func mkdirs(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		if err := os.MkdirAll(filepath.Join(root, rel), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
	}
}

// testCommand is a small synthetic command used to exercise the engine in
// isolation from the real (provisional) ownership descriptors.
func testCommand(steps ...Step) Command {
	return Command{
		Name:        "build",
		SiblingFile: "golem-build-tasks.yaml",
		IncludeKey:  "golem-build",
		Steps:       steps,
	}
}

func step(name, seed string) Step {
	return Step{Name: name, TaskName: name, Seed: seed, BuiltinDesc: name + " built-in"}
}
