package builder

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubRunPluginBuildTask replaces runPluginBuildTaskFn for the test duration.
func stubRunPluginBuildTask(t *testing.T, fn func(string, bool) error) {
	t.Helper()
	orig := runPluginBuildTaskFn
	runPluginBuildTaskFn = fn
	t.Cleanup(func() { runPluginBuildTaskFn = orig })
}

// stubReadVersionYAML replaces readVersionYAMLFn for the test duration.
func stubReadVersionYAML(t *testing.T, fn func(string) (string, error)) {
	t.Helper()
	orig := readVersionYAMLFn
	readVersionYAMLFn = fn
	t.Cleanup(func() { readVersionYAMLFn = orig })
}

func TestBuildPlugin(t *testing.T) {
	t.Run("successful_build", func(t *testing.T) {
		dir := t.TempDir()
		projectDir := filepath.Join(dir, "project")
		artifactDir := filepath.Join(dir, "artifacts")

		setupTestPluginProject(t, projectDir)

		stubReadVersionYAML(t, func(_ string) (string, error) {
			return "1.2.3", nil
		})
		stubRunPluginBuildTask(t, func(_ string, _ bool) error {
			return nil
		})

		opts := PluginBuildOptions{
			ProjectDir:  projectDir,
			PluginName:  "test-plugin",
			ArtifactDir: artifactDir,
		}

		err := BuildPlugin(opts)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Verify tar.gz exists in artifact dir
		entries, err := os.ReadDir(artifactDir)
		if err != nil {
			t.Fatalf("reading artifact dir: %v", err)
		}

		var foundTar bool
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "golem-plugin-test-plugin-") && strings.HasSuffix(e.Name(), ".tar.gz") {
				foundTar = true
			}
		}
		if !foundTar {
			t.Error("expected tar.gz file in artifact dir")
		}
	})

	t.Run("missing_project_dir", func(t *testing.T) {
		err := BuildPlugin(PluginBuildOptions{
			PluginName:  "test",
			ArtifactDir: t.TempDir(),
		})
		if err == nil {
			t.Fatal("expected error for missing project dir")
		}
	})

	t.Run("missing_plugin_name", func(t *testing.T) {
		err := BuildPlugin(PluginBuildOptions{
			ProjectDir:  t.TempDir(),
			ArtifactDir: t.TempDir(),
		})
		if err == nil {
			t.Fatal("expected error for missing plugin name")
		}
	})

	t.Run("missing_artifact_dir", func(t *testing.T) {
		err := BuildPlugin(PluginBuildOptions{
			ProjectDir: t.TempDir(),
			PluginName: "test",
		})
		if err == nil {
			t.Fatal("expected error for missing artifact dir")
		}
	})

	t.Run("version_read_failure", func(t *testing.T) {
		dir := t.TempDir()
		setupTestPluginProject(t, dir)

		stubReadVersionYAML(t, func(_ string) (string, error) {
			return "", os.ErrNotExist
		})

		err := BuildPlugin(PluginBuildOptions{
			ProjectDir:  dir,
			PluginName:  "test",
			ArtifactDir: filepath.Join(t.TempDir(), "out"),
		})
		if err == nil {
			t.Fatal("expected error for version read failure")
		}
	})

	t.Run("build_task_failure", func(t *testing.T) {
		dir := t.TempDir()
		setupTestPluginProject(t, dir)

		stubReadVersionYAML(t, func(_ string) (string, error) {
			return "1.0.0", nil
		})
		stubRunPluginBuildTask(t, func(_ string, _ bool) error {
			return os.ErrPermission
		})

		err := BuildPlugin(PluginBuildOptions{
			ProjectDir:  dir,
			PluginName:  "test",
			ArtifactDir: filepath.Join(t.TempDir(), "out"),
		})
		if err == nil {
			t.Fatal("expected error for build task failure")
		}
	})

	t.Run("skip_build", func(t *testing.T) {
		dir := t.TempDir()
		projectDir := filepath.Join(dir, "project")
		artifactDir := filepath.Join(dir, "artifacts")

		setupTestPluginProject(t, projectDir)

		stubReadVersionYAML(t, func(_ string) (string, error) {
			return "2.0.0", nil
		})

		buildCalled := false
		stubRunPluginBuildTask(t, func(_ string, _ bool) error {
			buildCalled = true
			return nil
		})

		err := BuildPlugin(PluginBuildOptions{
			ProjectDir:  projectDir,
			PluginName:  "test-plugin",
			ArtifactDir: artifactDir,
			SkipBuild:   true,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if buildCalled {
			t.Error("build task should not have been called when SkipBuild=true")
		}
	})

	t.Run("stamps_version_into_manifest", func(t *testing.T) {
		dir := t.TempDir()
		projectDir := filepath.Join(dir, "project")
		artifactDir := filepath.Join(dir, "artifacts")

		setupTestPluginProject(t, projectDir)

		stubReadVersionYAML(t, func(_ string) (string, error) {
			return "3.4.5", nil
		})
		stubRunPluginBuildTask(t, func(_ string, _ bool) error {
			return nil
		})

		err := BuildPlugin(PluginBuildOptions{
			ProjectDir:  projectDir,
			PluginName:  "test-plugin",
			ArtifactDir: artifactDir,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Read back the manifest and check version was stamped
		data, err := os.ReadFile(filepath.Join(projectDir, "plugin.yaml"))
		if err != nil {
			t.Fatalf("reading manifest: %v", err)
		}
		if !strings.Contains(string(data), "3.4.5") {
			t.Errorf("manifest should contain stamped version 3.4.5, got:\n%s", string(data))
		}
	})

	t.Run("copies_test_results", func(t *testing.T) {
		dir := t.TempDir()
		projectDir := filepath.Join(dir, "project")
		artifactDir := filepath.Join(dir, "artifacts")

		setupTestPluginProject(t, projectDir)

		// Create test-results in project dir
		trDir := filepath.Join(projectDir, "test-results")
		if err := os.MkdirAll(trDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(trDir, "coverage.out"), []byte("coverage data"), 0644); err != nil {
			t.Fatal(err)
		}

		stubReadVersionYAML(t, func(_ string) (string, error) {
			return "1.0.0", nil
		})
		stubRunPluginBuildTask(t, func(_ string, _ bool) error {
			return nil
		})

		err := BuildPlugin(PluginBuildOptions{
			ProjectDir:  projectDir,
			PluginName:  "test-plugin",
			ArtifactDir: artifactDir,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Check test-results were copied
		covPath := filepath.Join(artifactDir, "test-results", "coverage.out")
		if _, err := os.Stat(covPath); err != nil {
			t.Errorf("expected test-results/coverage.out in artifact dir")
		}
	})
}

func TestReadVersionYAML(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "version.yaml"), []byte("major: 2\nminor: 3\npatch: 4\n"), 0644); err != nil {
			t.Fatal(err)
		}
		v, err := readVersionYAML(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if v != "2.3.4" {
			t.Errorf("got %q, want %q", v, "2.3.4")
		}
	})

	t.Run("missing_file", func(t *testing.T) {
		_, err := readVersionYAML(t.TempDir())
		if err == nil {
			t.Fatal("expected error for missing version.yaml")
		}
	})

	t.Run("invalid_yaml", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "version.yaml"), []byte("{{invalid"), 0644); err != nil {
			t.Fatal(err)
		}
		_, err := readVersionYAML(dir)
		if err == nil {
			t.Fatal("expected error for invalid yaml")
		}
	})
}

func TestStampPluginVersion(t *testing.T) {
	t.Run("stamps_version", func(t *testing.T) {
		dir := t.TempDir()
		manifest := filepath.Join(dir, "plugin.yaml")
		content := "apiVersion: golem.udit.ca/v2\nname: test\nversion: 0.0.0\nshortDescription: test\n"
		if err := os.WriteFile(manifest, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		if err := stampPluginVersion(manifest, "1.2.3"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		data, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "1.2.3") {
			t.Errorf("expected version 1.2.3 in manifest, got:\n%s", string(data))
		}
		if strings.Contains(string(data), "0.0.0") {
			t.Errorf("old version 0.0.0 should have been replaced")
		}
	})

	t.Run("missing_file", func(t *testing.T) {
		err := stampPluginVersion(filepath.Join(t.TempDir(), "nope.yaml"), "1.0.0")
		if err == nil {
			t.Fatal("expected error for missing file")
		}
	})

	t.Run("no_version_field", func(t *testing.T) {
		dir := t.TempDir()
		manifest := filepath.Join(dir, "plugin.yaml")
		if err := os.WriteFile(manifest, []byte("name: test\n"), 0644); err != nil {
			t.Fatal(err)
		}

		err := stampPluginVersion(manifest, "1.0.0")
		if err == nil {
			t.Fatal("expected error when version field missing")
		}
	})
}

func TestCreatePluginTarGz(t *testing.T) {
	dir := t.TempDir()
	projectDir := filepath.Join(dir, "project")
	setupTestPluginProject(t, projectDir)

	// Add files that should be excluded
	if err := os.WriteFile(filepath.Join(projectDir, "main.go"), []byte("package main"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "go.mod"), []byte("module test"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, "version.yaml"), []byte("major: 1"), 0644); err != nil {
		t.Fatal(err)
	}
	trDir := filepath.Join(projectDir, "test-results")
	if err := os.MkdirAll(trDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(trDir, "coverage.out"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	outputPath := filepath.Join(dir, "test.tar.gz")
	if err := createPackageTarGz(projectDir, outputPath, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Read the tar.gz and check contents
	names := listTarGzEntries(t, outputPath)

	// Should include
	assertContains(t, names, "plugin.yaml")
	assertContains(t, names, "bin")
	assertContains(t, names, "bin/test-plugin")

	// Should exclude
	assertNotContains(t, names, "main.go")
	assertNotContains(t, names, "go.mod")
	assertNotContains(t, names, "version.yaml")
	assertNotContains(t, names, "test-results/coverage.out")
}

func TestShouldExclude(t *testing.T) {
	tests := []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"plugin.yaml", false, false},
		{"bin", true, false},
		{"bin/my-plugin", false, false},
		{"README.md", false, false},
		{"Taskfile.yml", false, false},
		{"main.go", false, true},
		{"cmd/root.go", false, true},
		{"go.mod", false, true},
		{"go.sum", false, true},
		{"version.yaml", false, true},
		{"test-results", true, true},
		{"artifacts", true, true},
		{".git", true, true},
		{"output.tar.gz", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			got := shouldExclude(tc.path, tc.isDir)
			if got != tc.want {
				t.Errorf("shouldExclude(%q, %v) = %v, want %v", tc.path, tc.isDir, got, tc.want)
			}
		})
	}
}

// setupTestPluginProject creates a minimal plugin project for testing.
func setupTestPluginProject(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0755); err != nil {
		t.Fatal(err)
	}

	manifest := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: test-plugin
version: 0.0.0
shortDescription: A test plugin
command: ./bin/test-plugin
examples:
  - "gol test-plugin"
`
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "test-plugin"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
}

func listTarGzEntries(t *testing.T, path string) []string {
	t.Helper()

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening tar.gz: %v", err)
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("creating gzip reader: %v", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	var names []string
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("reading tar entry: %v", err)
		}
		names = append(names, header.Name)
	}
	return names
}

func TestCleanArtifactBinaries(t *testing.T) {
	t.Run("removes_binaries_keeps_test_results", func(t *testing.T) {
		dir := t.TempDir()
		// Create binary files that should be cleaned
		if err := os.WriteFile(filepath.Join(dir, "golem-my-plugin"), []byte("binary"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "golem-my-plugin.exe"), []byte("binary"), 0755); err != nil {
			t.Fatal(err)
		}
		// Create test-results dir that should be kept
		trDir := filepath.Join(dir, "test-results")
		if err := os.MkdirAll(trDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(trDir, "coverage.out"), []byte("data"), 0644); err != nil {
			t.Fatal(err)
		}
		// The preceding go build records what it placed here; only those
		// entries are golem's to remove.
		if err := writeArtifactManifest(dir, []string{"golem-my-plugin", "golem-my-plugin.exe", "test-results"}); err != nil {
			t.Fatal(err)
		}

		if err := cleanArtifactBinaries(dir); err != nil {
			t.Fatalf("cleanArtifactBinaries() error = %v", err)
		}

		// test-results should still exist
		if _, err := os.Stat(trDir); err != nil {
			t.Error("test-results dir should have been preserved")
		}
		// binaries should be gone
		if _, err := os.Stat(filepath.Join(dir, "golem-my-plugin")); err == nil {
			t.Error("binary should have been removed")
		}
		if _, err := os.Stat(filepath.Join(dir, "golem-my-plugin.exe")); err == nil {
			t.Error("exe binary should have been removed")
		}
	})

	t.Run("nonexistent_dir", func(t *testing.T) {
		// Should not panic on nonexistent dir
		if err := cleanArtifactBinaries(filepath.Join(t.TempDir(), "nonexistent")); err != nil {
			t.Errorf("cleanArtifactBinaries() error = %v, want nil", err)
		}
	})
}

func TestCopyTestResults(t *testing.T) {
	t.Run("no_test_results_dir", func(t *testing.T) {
		// Should not panic when test-results doesn't exist
		copyTestResults(t.TempDir(), t.TempDir())
	})

	t.Run("skips_subdirectories", func(t *testing.T) {
		projectDir := t.TempDir()
		artifactDir := t.TempDir()

		trDir := filepath.Join(projectDir, "test-results")
		if err := os.MkdirAll(filepath.Join(trDir, "subdir"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(trDir, "report.xml"), []byte("xml"), 0644); err != nil {
			t.Fatal(err)
		}

		copyTestResults(projectDir, artifactDir)

		// File should be copied
		if _, err := os.Stat(filepath.Join(artifactDir, "test-results", "report.xml")); err != nil {
			t.Error("report.xml should have been copied")
		}
		// Subdir should NOT be copied
		if _, err := os.Stat(filepath.Join(artifactDir, "test-results", "subdir")); err == nil {
			t.Error("subdirectories should not be copied")
		}
	})
}

func assertContains(t *testing.T, items []string, want string) {
	t.Helper()
	for _, item := range items {
		if item == want {
			return
		}
	}
	t.Errorf("expected %v to contain %q", items, want)
}

func assertNotContains(t *testing.T, items []string, unwanted string) {
	t.Helper()
	for _, item := range items {
		if item == unwanted {
			t.Errorf("expected %v to NOT contain %q", items, unwanted)
			return
		}
	}
}
