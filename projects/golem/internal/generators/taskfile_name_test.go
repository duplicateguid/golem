package generators

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeRepoFiles creates each repo-relative file of files under a new
// temporary directory and returns it.
func writeRepoFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// rootNames returns the names of the entries of dir.
func rootNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestTaskfileName(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{name: "none", want: taskfileFile},
		{name: "capital yml", files: map[string]string{"Taskfile.yml": ""}, want: "Taskfile.yml"},
		{name: "lower yml", files: map[string]string{"taskfile.yml": ""}, want: "taskfile.yml"},
		{name: "capital yaml", files: map[string]string{"Taskfile.yaml": ""}, want: "Taskfile.yaml"},
		{name: "lower yaml", files: map[string]string{"taskfile.yaml": ""}, want: "taskfile.yaml"},
		{name: "yml before yaml", files: map[string]string{"Taskfile.yaml": "", "taskfile.yml": ""}, want: "taskfile.yml"},
		{name: "directory is not a taskfile", files: map[string]string{"Taskfile.yml/x": ""}, want: taskfileFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := taskfileName(writeRepoFiles(t, tt.files)); got != tt.want {
				t.Errorf("taskfileName() = %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("missing root", func(t *testing.T) {
		if got := taskfileName(filepath.Join(t.TempDir(), "absent")); got != taskfileFile {
			t.Errorf("taskfileName() = %q, want %q", got, taskfileFile)
		}
	})
}

func TestTaskfileGenerator_UsesExistingName(t *testing.T) {
	const own = "version: \"3\"\n\ntasks:\n  mine:\n    cmds:\n      - echo mine\n"
	for _, name := range taskfileNames {
		t.Run(name, func(t *testing.T) {
			root := writeRepoFiles(t, map[string]string{name: own, "projects/app/main.go": "package main\n"})
			g := NewTaskfileGenerator(NewWizardContext(root))

			files, err := g.Render(root)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || files[0].Path != name || files[0].Mode != WriteModeMerge {
				t.Fatalf("Render() planned %+v, want a merge into %s", files, name)
			}

			before := rootNames(t, root)
			g.SetConfirmed(true)
			if err := g.Generate(root); err != nil {
				t.Fatal(err)
			}
			if after := rootNames(t, root); !slices.Equal(before, after) {
				t.Errorf("root entries changed from %v to %v", before, after)
			}
			data, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != string(files[0].Content) {
				t.Errorf("%s differs from the rendered content:\n%s", name, data)
			}
			if !NewWizardContext(root).Existing[g.Name()] {
				t.Errorf("%s is not detected as existing", name)
			}
		})
	}
}

func TestUnreconciledSectionResolutions_AnyTaskfileName(t *testing.T) {
	for _, name := range taskfileNames {
		u := UnreconciledSection{Path: name, Name: "build"}
		if got := u.resolutions(); !strings.Contains(got, "gol eject task build") {
			t.Errorf("%s: resolutions() = %q", name, got)
		}
		if err := unionConflict(name, []byte("a: 1\na: 2\n"), sectionUnion{}); err == nil {
			t.Errorf("%s: unionConflict() accepted a duplicate key", name)
		}
	}
}
