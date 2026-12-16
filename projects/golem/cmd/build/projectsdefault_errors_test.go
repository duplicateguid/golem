package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// TestDefaultBuildProjectByLang_ExecutesLanguageSubCmd covers the tail of
// defaultBuildProjectByLang: with a recognized language it silences the
// sub-command's usage/errors, threads the project name as the sole arg, and
// runs sub.Execute().
func TestDefaultBuildProjectByLang_ExecutesLanguageSubCmd(t *testing.T) {
	// Keep `go env` lookups offline and deterministic.
	t.Setenv("GOCACHE", t.TempDir())
	t.Setenv("GOMODCACHE", t.TempDir())

	t.Run("go-project-success", func(t *testing.T) {
		initTestDeps(t)
		workDir, _ := getwdFn()
		apiDir := filepath.Join(workDir, "projects", "api")
		if err := os.MkdirAll(apiDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(apiDir, "go.mod"), []byte("module api\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var gotBinary string
		var calls int
		buildGoProjectFn = func(opts builder.GoBuildOptions) error {
			gotBinary = opts.BinaryName
			calls++
			return nil
		}

		if err := defaultBuildProjectByLang(workDir, "api"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 1 {
			t.Fatalf("buildGoProjectFn called %d times, want 1", calls)
		}
		if gotBinary != "api" {
			t.Errorf("project name threaded as binary = %q, want api", gotBinary)
		}
	})

	t.Run("go-project-build-error-propagates", func(t *testing.T) {
		initTestDeps(t)
		workDir, _ := getwdFn()
		apiDir := filepath.Join(workDir, "projects", "api")
		if err := os.MkdirAll(apiDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(apiDir, "go.mod"), []byte("module api\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		buildGoProjectFn = func(builder.GoBuildOptions) error { return os.ErrPermission }

		err := defaultBuildProjectByLang(workDir, "api")
		if err == nil || !strings.Contains(err.Error(), "failed to build Go project") {
			t.Fatalf("error = %v, want propagated Go build failure", err)
		}
	})
}

// TestLanguageBuildCmd_UnsupportedDefault covers the switch default arm for an
// out-of-vocabulary language value.
func TestLanguageBuildCmd_UnsupportedDefault(t *testing.T) {
	cmd, err := languageBuildCmd(builder.BuildLanguage("cobol"))
	if err == nil {
		t.Fatal("expected error for unsupported language, got nil")
	}
	if cmd != nil {
		t.Errorf("expected nil command, got %v", cmd)
	}
	if !strings.Contains(err.Error(), "unsupported build language") || !strings.Contains(err.Error(), "cobol") {
		t.Errorf("error = %q, want unsupported-language message naming cobol", err.Error())
	}
}

// TestListProjectDirs_NonNotExistError covers the error return when os.ReadDir
// fails with something other than IsNotExist (here: projects/ is a file).
func TestListProjectDirs_NonNotExistError(t *testing.T) {
	workDir := t.TempDir()
	// Create a regular file where the projects/ directory is expected.
	if err := os.WriteFile(filepath.Join(workDir, projectsDirName), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	names, err := listProjectDirs(workDir)
	if err == nil {
		t.Fatal("expected error when projects/ is a file, got nil")
	}
	if names != nil {
		t.Errorf("expected nil names on error, got %v", names)
	}
}

// TestBuildProjectsDefault_EnumerateError covers the wrapped error when the
// project enumeration fails.
func TestBuildProjectsDefault_EnumerateError(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, projectsDirName), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := buildProjectsDefault(workDir)
	if err == nil || !strings.Contains(err.Error(), "failed to enumerate projects") {
		t.Fatalf("error = %v, want enumerate failure", err)
	}
}
