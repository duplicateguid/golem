package generators

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file holds the table-driven tests that pin section-marker EMISSION per
// template family: every section-bearing generated file wraps its managed
// region in golem:generated markers of the correct style, RenderedFile.Units is
// populated (Managed=true), the parse→re-emit round-trip is byte-stable and
// re-running generate is idempotent.

// renderOne renders the given generator against root and returns the single
// RenderedFile whose Path matches want, failing when it is absent.
func renderOne(t *testing.T, r Renderer, root, want string) RenderedFile {
	t.Helper()
	files, err := r.Render(root)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for i := range files {
		if files[i].Path == want {
			return files[i]
		}
	}
	t.Fatalf("no rendered file %q in %v", want, files)
	return RenderedFile{}
}

// TestStripWrapMarkerInverse proves stripSectionMarkerLines and the block/task
// wrappers are exact inverses, which is what keeps generation byte-stable and
// idempotent regardless of the file family.
func TestStripWrapMarkerInverse(t *testing.T) {
	tests := []struct {
		name    string
		wrapped string
		// taskName, when set, names the managed task to re-wrap so the test can
		// assert wrap(strip(x)) == x for the taskfile transform.
		taskName string
	}{
		{
			name: "task body section",
			wrapped: "tasks:\n" +
				"  build-api:\n" +
				"    # golem:generated build-api 5\n" +
				"    desc: Build api\n" +
				"    # golem:generated-end build-api\n",
			taskName: "build-api",
		},
		{
			name: "task key with inline comment",
			wrapped: "tasks:\n" +
				"  build-projects: # fan out\n" +
				"    # golem:generated build-projects 5\n" +
				"    desc: Build all\n" +
				"    # golem:generated-end build-projects\n",
			taskName: "build-projects",
		},
		{
			name: "block section",
			wrapped: "artifacts/\n" +
				"# golem:generated gitignore-entries 5\n" +
				"logs/\n" +
				"# golem:generated-end gitignore-entries\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clean := stripSectionMarkerLines(tt.wrapped, MarkerStyleHash)
			if strings.Contains(clean, sectionBeginKeyword) {
				t.Fatalf("strip left a marker: %q", clean)
			}
			// Re-wrapping the stripped task section reproduces the original.
			if tt.taskName != "" {
				got := string(wrapTaskfileSections([]byte(clean), map[string]bool{tt.taskName: true}, "5", nil))
				if got != tt.wrapped {
					t.Errorf("wrap(strip(x)) = %q, want %q", got, tt.wrapped)
				}
			}
		})
	}
}

// TestTaskfileSectionEmission covers the taskfile family: every managed task
// body is wrapped in a hash-style golem:generated section named for the task,
// Units are populated Managed=true, and a second render is byte-identical.
func TestTaskfileSectionEmission(t *testing.T) {
	root := t.TempDir()
	writeProjectGoMod(t, root, "api")
	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	g := NewTaskfileGenerator(ctx)

	tf := renderOne(t, g, root, "taskfile.yml")
	if len(tf.Units) == 0 {
		t.Fatal("taskfile Units is nil; markers not emitted")
	}

	wantNames := []string{"default", "build-api", "build-projects", "clean-project", "clean-projects"}
	got := unitNames(tf.Units)
	for _, name := range wantNames {
		if !containsStr(got, name) {
			t.Errorf("Units missing %q; got %v", name, got)
		}
	}
	for _, u := range tf.Units {
		if !u.Managed {
			t.Errorf("unit %q Managed=false, want true", u.Name)
		}
		// Section body is the task value; it must parse as a task body node.
		if _, err := buildTaskNodeForTest(string(u.Content)); err != nil {
			t.Errorf("unit %q body does not parse as a task value: %v", u.Name, err)
		}
	}
	assertContainsStr(t, string(tf.Content), "# golem:generated build-api 5")
	assertContainsStr(t, string(tf.Content), "# golem:generated-end build-api")

	// Round-trip: writing the rendered output to disk and re-rendering yields
	// byte-identical content (idempotent, no duplicated markers).
	writeFileT(t, filepath.Join(root, "taskfile.yml"), tf.Content)
	tf2 := renderOne(t, g, root, "taskfile.yml")
	if string(tf2.Content) != string(tf.Content) {
		t.Errorf("re-render not idempotent:\n--- first ---\n%s\n--- second ---\n%s", tf.Content, tf2.Content)
	}
}

// buildTaskNodeForTest parses a task body string, exercising the same path
// `gol eject task` uses when it seeds an ejected section.
func buildTaskNodeForTest(body string) (any, error) {
	return buildTaskNode(body)
}

// TestSonarSectionEmission covers the sonar family: the managed keys are wrapped
// in a hash-style sonar-managed-keys section, Units are populated, and a merge
// over the already-wrapped file is byte-stable.
func TestSonarSectionEmission(t *testing.T) {
	root := t.TempDir()
	mkProject(t, root, "api", "go.mod", "module example.com/api\n")
	g := newSonarGen(t, root, []string{"api"})
	g.ctx.MajorVersion = "5"

	sonar := renderOne(t, g, root, sonarPropertiesFile)
	if len(sonar.Units) != 1 {
		t.Fatalf("sonar Units = %d, want 1 (%v)", len(sonar.Units), unitNames(sonar.Units))
	}
	if sonar.Units[0].Name != sonarSectionName || !sonar.Units[0].Managed {
		t.Errorf("sonar unit = %+v, want managed %q", sonar.Units[0], sonarSectionName)
	}
	assertContainsStr(t, string(sonar.Content), "# golem:generated "+sonarSectionName+" 5")
	assertContainsStr(t, string(sonar.Content), "sonar.sources=projects/api")

	// Merge over the already-wrapped on-disk file is a byte-stable no-op.
	writeFileT(t, filepath.Join(root, sonarPropertiesFile), sonar.Content)
	sonar2 := renderOne(t, g, root, sonarPropertiesFile)
	if string(sonar2.Content) != string(sonar.Content) {
		t.Errorf("sonar re-render not idempotent:\n%s\n---\n%s", sonar.Content, sonar2.Content)
	}
}

// TestGitignoreSectionEmission covers the gitignore family: the required entries
// are wrapped in a hash-style gitignore-entries section, Units are populated,
// and a re-render over the wrapped file adds nothing.
func TestGitignoreSectionEmission(t *testing.T) {
	root := t.TempDir()
	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	g := NewGitignoreGenerator(ctx)

	gi := renderOne(t, g, root, ".gitignore")
	if len(gi.Units) != 1 {
		t.Fatalf("gitignore Units = %d, want 1 (%v)", len(gi.Units), unitNames(gi.Units))
	}
	if gi.Units[0].Name != gitignoreSectionName || !gi.Units[0].Managed {
		t.Errorf("gitignore unit = %+v, want managed %q", gi.Units[0], gitignoreSectionName)
	}
	assertContainsStr(t, string(gi.Content), "# golem:generated "+gitignoreSectionName+" 5")
	assertContainsStr(t, string(gi.Content), "artifacts/")

	// Once every entry is present a re-render is a no-op, expressed as Content
	// byte-identical to the file on disk. The artifact is still rendered: its
	// presence in the plan must not depend on the state of the file, or drift
	// cannot see a clean .gitignore at all (see gitignore_generator.go).
	writeFileT(t, filepath.Join(root, ".gitignore"), gi.Content)
	files, err := g.Render(root)
	if err != nil {
		t.Fatalf("re-render: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("re-render over wrapped .gitignore returned %d files, want 1", len(files))
	}
	if !bytes.Equal(files[0].Content, gi.Content) {
		t.Errorf("re-render changed the content of an up-to-date .gitignore:\n%s", files[0].Content)
	}
}

// ---------- local helpers ----------

func writeProjectGoMod(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, "projects", name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFileT(t, filepath.Join(dir, "go.mod"), []byte("module example.com/"+name+"\n\ngo 1.25.3\n"))
}

func writeFileT(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func unitNames(units []RenderedUnit) []string {
	names := make([]string, 0, len(units))
	for _, u := range units {
		names = append(names, u.Name)
	}
	return names
}

func containsStr(haystack []string, want string) bool {
	for _, s := range haystack {
		if s == want {
			return true
		}
	}
	return false
}

func assertContainsStr(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Errorf("expected content to contain %q, got:\n%s", needle, haystack)
	}
}
