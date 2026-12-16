package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// writeManifestOnly writes just a plugin.yaml (no executable) into dir.
func writeManifestOnly(t *testing.T, dir, name, command string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("creating dir: %v", err)
	}
	content := validManifestYAML(name, "1.0.0", command)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte(content), 0644); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
}

// TestDiscover_EmptyDir covers the early return when pluginDir is "".
func TestDiscover_EmptyDir(t *testing.T) {
	plugins, err := Discover("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if plugins != nil {
		t.Errorf("expected nil plugins, got %v", plugins)
	}
}

// TestDiscover_SkipsInvalidEntries exercises the entry-filtering and
// discoverPlugin error branches: a non-directory entry, a directory missing a
// manifest, a directory whose manifest name mismatches, and a directory whose
// command cannot be resolved. All are skipped, leaving only the valid plugin.
func TestDiscover_SkipsInvalidEntries(t *testing.T) {
	root := t.TempDir()

	// A regular file (non-directory entry) — covers the !entry.IsDir() skip.
	if err := os.WriteFile(filepath.Join(root, "loose-file"), []byte("x"), 0644); err != nil {
		t.Fatalf("writing loose file: %v", err)
	}

	// A directory with no manifest — covers "manifest not found".
	if err := os.MkdirAll(filepath.Join(root, "no-manifest"), 0755); err != nil {
		t.Fatalf("creating dir: %v", err)
	}

	// Manifest name does not match directory name — covers the mismatch branch.
	writeManifestOnly(t, filepath.Join(root, "wrong-name"), "actual-name", "actual-name")

	// Valid manifest but the command binary is missing — covers ResolveCommand error.
	writeManifestOnly(t, filepath.Join(root, "no-binary"), "no-binary", "no-binary")

	// One genuinely valid plugin.
	writePluginFiles(t, filepath.Join(root, "good"), "good", "1.0.0", "good")

	plugins, err := Discover(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plugins) != 1 {
		t.Fatalf("expected exactly 1 valid plugin, got %d", len(plugins))
	}
	if plugins[0].Manifest.Name != "good" {
		t.Errorf("expected 'good' plugin, got %q", plugins[0].Manifest.Name)
	}
}

// TestBuildPluginCommand_NoSubcommands covers the desc fallback (empty
// LongDescription -> ShortDescription) and the pass-through RunE closure that
// delegates to Execute when a plugin declares no subcommands.
func TestBuildPluginCommand_NoSubcommands(t *testing.T) {
	var gotArgs []string
	stubExecCommand(t, func(_ string, args []string, _ []string) error {
		gotArgs = args
		return nil
	})

	p := &DiscoveredPlugin{
		Manifest: &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             "passthru",
			Version:          "1.2.3",
			ShortDescription: "short desc only",
			// LongDescription intentionally empty to hit the fallback.
			Command:  "passthru",
			Examples: []string{"golem passthru"},
		},
		Dir:        t.TempDir(),
		BinaryPath: filepath.Join(t.TempDir(), "passthru"),
	}

	cmd := buildPluginCommand(p, func() ExecutionEnv { return ExecutionEnv{} })
	if cmd.RunE == nil {
		t.Fatal("expected a RunE for a plugin with no subcommands")
	}

	if err := cmd.RunE(&cobra.Command{}, []string{"a", "b"}); err != nil {
		t.Fatalf("RunE returned error: %v", err)
	}
	if len(gotArgs) != 2 || gotArgs[0] != "a" || gotArgs[1] != "b" {
		t.Errorf("Execute received args %v, want [a b]", gotArgs)
	}
}
