package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFixtureFile creates path with the given content, creating parents.
func writeFixtureFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
}

// TestCopyBuildArtifacts_RefusesUnsafeDestinations covers the first fix site of the unsafe-destination defect:
// copyBuildArtifacts absolutised the destination before handing it to
// safeRemoveAll, so the "." and ".." clauses of the guard could never fire and
// "--artifact-dir ." removed the working directory, .git included.
//
// Each case runs from a disposable working directory. Never point a
// --artifact-dir reproducer at a real checkout.
func TestCopyBuildArtifacts_RefusesUnsafeDestinations(t *testing.T) {
	tests := []struct {
		name string
		dest func(t *testing.T, workDir string) string
	}{
		{
			name: "dot is the working directory",
			dest: func(*testing.T, string) string { return "." },
		},
		{
			name: "dot with a trailing separator",
			dest: func(*testing.T, string) string { return "./" },
		},
		{
			name: "dotdot escapes the working directory",
			dest: func(*testing.T, string) string { return ".." },
		},
		{
			name: "the working directory named absolutely",
			dest: func(_ *testing.T, workDir string) string { return workDir },
		},
		{
			name: "a symlink pointing at the working directory",
			dest: func(t *testing.T, workDir string) string {
				return mustSymlink(t, workDir, filepath.Join(t.TempDir(), "cwd-link"))
			},
		},
		{
			name: "a repository root",
			dest: func(t *testing.T, _ string) string { return repositoryRootFixture(t) },
		},
		{
			name: "the home directory",
			dest: func(t *testing.T, _ string) string { return fakeHomeDir(t) },
		},
		{
			name: "an existing regular file",
			dest: func(t *testing.T, _ string) string {
				file := filepath.Join(t.TempDir(), "not-a-dir")
				writeFixtureFile(t, file, "precious")
				return file
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := t.TempDir()
			sentinel := filepath.Join(workDir, "important.txt")
			writeFixtureFile(t, sentinel, "irreplaceable")
			t.Chdir(workDir)

			src := t.TempDir()
			writeFixtureFile(t, filepath.Join(src, "app"), "binary")

			dest := tt.dest(t, workDir)
			assertDisposableTarget(t, dest)

			err := copyBuildArtifacts(src, dest)

			if err == nil {
				t.Fatalf("copyBuildArtifacts(%q) error = nil, want a refusal", tt.name)
			}
			if _, statErr := os.Stat(sentinel); statErr != nil {
				t.Fatalf("the working directory was destroyed: %v", statErr)
			}
		})
	}
}

// TestCopyBuildArtifacts_PreservesUnownedContent covers the silent, exit-0 half
// of it: a successful build wiped the destination wholesale, taking files
// golem never produced with it.
func TestCopyBuildArtifacts_PreservesUnownedContent(t *testing.T) {
	src := t.TempDir()
	writeFixtureFile(t, filepath.Join(src, "app"), "binary")

	dst := filepath.Join(t.TempDir(), "precious")
	writeFixtureFile(t, filepath.Join(dst, "important.txt"), "irreplaceable")
	writeFixtureFile(t, filepath.Join(dst, "notes", "todo.md"), "keep me")

	if err := copyBuildArtifacts(src, dst); err != nil {
		t.Fatalf("copyBuildArtifacts() error = %v", err)
	}

	for _, kept := range []string{"important.txt", filepath.Join("notes", "todo.md")} {
		if _, err := os.Stat(filepath.Join(dst, kept)); err != nil {
			t.Errorf("%s was destroyed: %v", kept, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "app")); err != nil {
		t.Errorf("the build output was not copied: %v", err)
	}
}

// TestCopyBuildArtifacts_RemovesOwnedStaleOutput covers stale output on the copy path:
// output a previous gol build recorded must not survive into this one.
func TestCopyBuildArtifacts_RemovesOwnedStaleOutput(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")

	firstSrc := t.TempDir()
	writeFixtureFile(t, filepath.Join(firstSrc, "app"), "version-one")
	writeFixtureFile(t, filepath.Join(firstSrc, "app.exe"), "version-one-windows")
	if err := copyBuildArtifacts(firstSrc, dst); err != nil {
		t.Fatalf("first copyBuildArtifacts() error = %v", err)
	}

	secondSrc := t.TempDir()
	writeFixtureFile(t, filepath.Join(secondSrc, "app"), "version-two")
	if err := copyBuildArtifacts(secondSrc, dst); err != nil {
		t.Fatalf("second copyBuildArtifacts() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(dst, "app.exe")); !os.IsNotExist(err) {
		t.Error("app.exe from the previous build survived, mixing source revisions")
	}
	data, err := os.ReadFile(filepath.Join(dst, "app"))
	if err != nil {
		t.Fatalf("current output missing: %v", err)
	}
	if string(data) != "version-two" {
		t.Errorf("app content = %q, want the current build's output", string(data))
	}
}

// TestCopyBuildArtifacts_RecordsOwnership pins the mechanism the other tests
// rely on: a successful copy records exactly what it placed.
func TestCopyBuildArtifacts_RecordsOwnership(t *testing.T) {
	src := t.TempDir()
	writeFixtureFile(t, filepath.Join(src, "app"), "binary")
	writeFixtureFile(t, filepath.Join(src, dirTestResults, "coverage.out"), "mode: set")

	dst := filepath.Join(t.TempDir(), "out")
	if err := copyBuildArtifacts(src, dst); err != nil {
		t.Fatalf("copyBuildArtifacts() error = %v", err)
	}

	recorded := readArtifactManifest(dst)
	if len(recorded) != 2 {
		t.Fatalf("manifest = %v, want the two copied entries", recorded)
	}
	joined := strings.Join(recorded, ",")
	if !strings.Contains(joined, "app") || !strings.Contains(joined, dirTestResults) {
		t.Errorf("manifest = %v, want it to name app and %s", recorded, dirTestResults)
	}
}
