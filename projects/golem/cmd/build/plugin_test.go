package build

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// stubBuildPluginFn replaces buildPluginFn for the duration of the test,
// restoring the original on cleanup.
func stubBuildPluginFn(t *testing.T, fn func(builder.PluginBuildOptions) error) {
	t.Helper()
	orig := buildPluginFn
	buildPluginFn = fn
	t.Cleanup(func() { buildPluginFn = orig })
}

func TestExecutePluginBuild_DefaultPaths(t *testing.T) {
	var captured builder.PluginBuildOptions
	stubBuildPluginFn(t, func(opts builder.PluginBuildOptions) error {
		captured = opts
		return nil
	})

	// Save and restore skipBuildValidation
	origSkip := skipBuildValidation
	skipBuildValidation = true
	t.Cleanup(func() { skipBuildValidation = origSkip })

	err := executePluginBuild("setup-dev", "", "", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantProject := filepath.Join("projects", "golem-setup-dev")
	if captured.ProjectDir != wantProject {
		t.Errorf("expected ProjectDir %q, got %q", wantProject, captured.ProjectDir)
	}

	wantArtifact := filepath.Join("artifacts", "projects", "golem-setup-dev")
	if captured.ArtifactDir != wantArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", wantArtifact, captured.ArtifactDir)
	}

	if captured.PluginName != "setup-dev" {
		t.Errorf("expected PluginName %q, got %q", "setup-dev", captured.PluginName)
	}

	if !captured.SkipValidation {
		t.Error("expected SkipValidation to be true")
	}
}

func TestExecutePluginBuild_CustomPaths(t *testing.T) {
	tmpDir := t.TempDir()
	customProject := filepath.Join(tmpDir, "my-project")
	customArtifact := filepath.Join(tmpDir, "my-artifacts")

	var captured builder.PluginBuildOptions
	stubBuildPluginFn(t, func(opts builder.PluginBuildOptions) error {
		captured = opts
		return nil
	})

	origSkip := skipBuildValidation
	skipBuildValidation = false
	t.Cleanup(func() { skipBuildValidation = origSkip })

	err := executePluginBuild("repo-health", customProject, customArtifact, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if captured.ProjectDir != customProject {
		t.Errorf("expected ProjectDir %q, got %q", customProject, captured.ProjectDir)
	}

	if captured.ArtifactDir != customArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", customArtifact, captured.ArtifactDir)
	}

	if captured.PluginName != "repo-health" {
		t.Errorf("expected PluginName %q, got %q", "repo-health", captured.PluginName)
	}

	if captured.SkipValidation {
		t.Error("expected SkipValidation to be false")
	}
}

func TestExecutePluginBuild_Error(t *testing.T) {
	buildErr := errors.New("compile failed")
	stubBuildPluginFn(t, func(_ builder.PluginBuildOptions) error {
		return buildErr
	})

	err := executePluginBuild("bad-plugin", "", "", false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !strings.Contains(err.Error(), "failed to build plugin") {
		t.Errorf("expected error to contain %q, got %q", "failed to build plugin", err.Error())
	}

	if !errors.Is(err, buildErr) {
		t.Errorf("expected wrapped error to be unwrappable to original, got %v", err)
	}
}

func TestNewPluginCmd(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "plugin")

	t.Run("Use", func(t *testing.T) {
		if cmd.Use != "plugin <name>" {
			t.Errorf("expected Use %q, got %q", "plugin <name>", cmd.Use)
		}
	})

	t.Run("Short", func(t *testing.T) {
		if cmd.Short == "" {
			t.Error("Short should not be empty")
		}
	})

	t.Run("Long", func(t *testing.T) {
		if cmd.Long == "" {
			t.Error("Long should not be empty")
		}
	})

	t.Run("Args_ExactlyOne", func(t *testing.T) {
		if err := cmd.Args(cmd, []string{"setup-dev"}); err != nil {
			t.Errorf("expected 1 arg to be valid: %v", err)
		}
		if err := cmd.Args(cmd, nil); err == nil {
			t.Error("expected 0 args to be rejected")
		}
		if err := cmd.Args(cmd, []string{"a", "b"}); err == nil {
			t.Error("expected 2 args to be rejected")
		}
	})

	t.Run("HasProjectDirFlag", func(t *testing.T) {
		flag := cmd.Flags().Lookup("project-dir")
		if flag == nil {
			t.Fatal("should have --project-dir flag")
		}
		if flag.Value.Type() != "string" {
			t.Errorf("expected string type, got %q", flag.Value.Type())
		}
		if flag.DefValue != "" {
			t.Errorf("expected empty default, got %q", flag.DefValue)
		}
	})

	t.Run("HasArtifactDirFlag", func(t *testing.T) {
		flag := cmd.Flags().Lookup("artifact-dir")
		if flag == nil {
			t.Fatal("should have --artifact-dir flag")
		}
		if flag.Value.Type() != "string" {
			t.Errorf("expected string type, got %q", flag.Value.Type())
		}
		if flag.DefValue != "" {
			t.Errorf("expected empty default, got %q", flag.DefValue)
		}
	})

	t.Run("InheritsSkipValidation", func(t *testing.T) {
		flag := cmd.InheritedFlags().Lookup("skip-validation")
		if flag == nil {
			t.Error("should inherit --skip-validation from build")
		}
	})
}
