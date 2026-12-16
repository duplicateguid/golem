package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// createTestPlugin creates a plugin directory with a valid plugin.yaml and executable script.
// It returns the path to the plugin subdirectory.
func createTestPlugin(t *testing.T, dir, name, command string) string {
	t.Helper()

	pluginDir := filepath.Join(dir, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}

	manifest := &PluginManifest{
		APIVersion:       SupportedAPIVersion,
		GolemMajor:       5,
		Name:             name,
		Version:          "1.0.0",
		ShortDescription: name + " plugin",
		LongDescription:  "A test plugin named " + name,
		Command:          command,
		Author:           "Test Author",
		Examples:         []string{"gol " + name},
	}

	manifestPath := filepath.Join(pluginDir, ManifestFileName)
	if err := WriteManifest(manifestPath, manifest); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(pluginDir, command)
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	return pluginDir
}

// createTestPluginDisabled creates a plugin directory with enabled: false.
func createTestPluginDisabled(t *testing.T, dir, name, command string) string {
	t.Helper()

	pluginDir := filepath.Join(dir, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}

	disabled := false
	manifest := &PluginManifest{
		APIVersion:       SupportedAPIVersion,
		GolemMajor:       5,
		Name:             name,
		Version:          "1.0.0",
		ShortDescription: name + " plugin",
		Command:          command,
		Enabled:          &disabled,
		Examples:         []string{"gol " + name},
	}

	manifestPath := filepath.Join(pluginDir, ManifestFileName)
	if err := WriteManifest(manifestPath, manifest); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(pluginDir, command)
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	return pluginDir
}

// createTestPluginWithSubs creates a plugin directory with subcommands defined.
func createTestPluginWithSubs(t *testing.T, dir, name, command string, subs []Subcommand) string {
	t.Helper()

	pluginDir := filepath.Join(dir, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}

	manifest := &PluginManifest{
		APIVersion:       SupportedAPIVersion,
		GolemMajor:       5,
		Name:             name,
		Version:          "1.0.0",
		ShortDescription: name + " plugin",
		LongDescription:  "A test plugin named " + name,
		Command:          command,
		Author:           "Test Author",
		Subcommands:      subs,
		Examples:         []string{"gol " + name},
	}

	manifestPath := filepath.Join(pluginDir, ManifestFileName)
	if err := WriteManifest(manifestPath, manifest); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(pluginDir, command)
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	return pluginDir
}

// createTestPluginWithParent creates a plugin directory with a parent field set.
func createTestPluginWithParent(t *testing.T, dir, name, command, parent string) string {
	t.Helper()

	pluginDir := filepath.Join(dir, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}

	manifest := &PluginManifest{
		APIVersion:       SupportedAPIVersion,
		GolemMajor:       5,
		Name:             name,
		Version:          "1.0.0",
		ShortDescription: name + " plugin",
		LongDescription:  "A test plugin named " + name,
		Command:          command,
		Author:           "Test Author",
		Parent:           parent,
		Examples:         []string{"gol " + parent + " " + name},
	}

	manifestPath := filepath.Join(pluginDir, ManifestFileName)
	if err := WriteManifest(manifestPath, manifest); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(pluginDir, command)
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	return pluginDir
}

func TestDiscover(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T) string
		wantCount int
		wantNames []string
		wantErr   bool
	}{
		{
			name: "no_plugins_dir",
			setup: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "nonexistent")
			},
			wantCount: 0,
		},
		{
			name: "empty_dir",
			setup: func(t *testing.T) string {
				return t.TempDir()
			},
			wantCount: 0,
		},
		{
			name: "single_valid",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createTestPlugin(t, dir, "alpha", "alpha-bin")
				return dir
			},
			wantCount: 1,
			wantNames: []string{"alpha"},
		},
		{
			name: "multiple_valid",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createTestPlugin(t, dir, "zulu", "zulu-bin")
				createTestPlugin(t, dir, "alpha", "alpha-bin")
				return dir
			},
			wantCount: 2,
			wantNames: []string{"alpha", "zulu"},
		},
		{
			name: "skip_invalid_manifest",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				badDir := filepath.Join(dir, "bad")
				if err := os.MkdirAll(badDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					filepath.Join(badDir, ManifestFileName),
					[]byte("not: valid: yaml: {{"),
					0644,
				); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCount: 0,
		},
		{
			name: "skip_missing_executable",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				pluginDir := filepath.Join(dir, "nobin")
				if err := os.MkdirAll(pluginDir, 0755); err != nil {
					t.Fatal(err)
				}
				manifest := &PluginManifest{
					APIVersion:       SupportedAPIVersion,
					GolemMajor:       5,
					Name:             "nobin",
					Version:          "1.0.0",
					ShortDescription: "no binary",
					Command:          "missing-binary",
				}
				if err := WriteManifest(filepath.Join(pluginDir, ManifestFileName), manifest); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCount: 0,
		},
		{
			name: "skip_name_mismatch",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				pluginDir := filepath.Join(dir, "dirname")
				if err := os.MkdirAll(pluginDir, 0755); err != nil {
					t.Fatal(err)
				}
				manifest := &PluginManifest{
					APIVersion:       SupportedAPIVersion,
					GolemMajor:       5,
					Name:             "different-name",
					Version:          "1.0.0",
					ShortDescription: "mismatched",
					Command:          "run",
				}
				if err := WriteManifest(filepath.Join(pluginDir, ManifestFileName), manifest); err != nil {
					t.Fatal(err)
				}
				scriptPath := filepath.Join(pluginDir, "run")
				if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCount: 0,
		},
		{
			name: "mixed",
			setup: func(t *testing.T) string {
				dir := t.TempDir()
				createTestPlugin(t, dir, "good", "good-bin")

				// Create an invalid plugin (missing command field)
				badDir := filepath.Join(dir, "bad")
				if err := os.MkdirAll(badDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(
					filepath.Join(badDir, ManifestFileName),
					[]byte("name: bad\nversion: 1.0.0\nshortDescription: bad\n"),
					0644,
				); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCount: 1,
			wantNames: []string{"good"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pluginDir := tc.setup(t)
			plugins, err := Discover(pluginDir)

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(plugins) != tc.wantCount {
				t.Fatalf("expected %d plugins, got %d", tc.wantCount, len(plugins))
			}

			for i, wantName := range tc.wantNames {
				if plugins[i].Manifest.Name != wantName {
					t.Errorf("plugin[%d] name = %q, want %q", i, plugins[i].Manifest.Name, wantName)
				}
				if plugins[i].Dir == "" {
					t.Errorf("plugin[%d] Dir is empty", i)
				}
				if plugins[i].BinaryPath == "" {
					t.Errorf("plugin[%d] BinaryPath is empty", i)
				}
			}
		})
	}
}

func TestRegister(t *testing.T) {
	envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

	t.Run("adds_plugin_commands", func(t *testing.T) {
		dir := t.TempDir()
		createTestPlugin(t, dir, "myplugin", "myplugin-bin")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		cmd, _, err := root.Find([]string{"myplugin"})
		if err != nil {
			t.Fatalf("Find failed: %v", err)
		}
		if cmd.Name() != "myplugin" {
			t.Errorf("expected command name %q, got %q", "myplugin", cmd.Name())
		}
		if cmd.Annotations["type"] != "plugin" {
			t.Error("expected annotation type=plugin")
		}
	})

	t.Run("skips_conflicting_command", func(t *testing.T) {
		dir := t.TempDir()
		createTestPlugin(t, dir, "build", "build-bin")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		root.AddCommand(&cobra.Command{Use: "build", Short: "existing build command"})

		initialCount := len(root.Commands())
		Register(root, plugins, envFn)

		if len(root.Commands()) != initialCount {
			t.Errorf("expected command count to stay %d, got %d", initialCount, len(root.Commands()))
		}
	})

	t.Run("skips_disabled_plugin", func(t *testing.T) {
		dir := t.TempDir()
		createTestPlugin(t, dir, "enabled-plugin", "ep-bin")
		createTestPluginDisabled(t, dir, "disabled-plugin", "dp-bin")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		if len(plugins) != 2 {
			t.Fatalf("expected 2 discovered plugins (enabled+disabled), got %d", len(plugins))
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		// Only the enabled plugin should be registered
		if len(root.Commands()) != 1 {
			t.Fatalf("expected 1 registered command, got %d", len(root.Commands()))
		}
		if root.Commands()[0].Name() != "enabled-plugin" {
			t.Errorf("expected registered command %q, got %q", "enabled-plugin", root.Commands()[0].Name())
		}
	})
}

// TestRegisterIndexStaysConsistent guards the cached command index: a plugin
// added during this Register call must be visible to the conflict check of a
// plugin processed later in the same call. A stale index would silently let two
// plugins of the same name both register.
func TestRegisterIndexStaysConsistent(t *testing.T) {
	envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

	t.Run("second_plugin_with_same_name_is_rejected", func(t *testing.T) {
		dirA := t.TempDir()
		createTestPlugin(t, dirA, "dupe", "dupe-bin")
		dirB := t.TempDir()
		createTestPlugin(t, dirB, "dupe", "dupe-bin")

		pluginsA, err := Discover(dirA)
		if err != nil {
			t.Fatalf("discover A failed: %v", err)
		}
		pluginsB, err := Discover(dirB)
		if err != nil {
			t.Fatalf("discover B failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, append(pluginsA, pluginsB...), envFn)

		registered := 0
		for _, cmd := range root.Commands() {
			if cmd.Name() == "dupe" {
				registered++
			}
		}
		if registered != 1 {
			t.Errorf("registered %d commands named \"dupe\", want 1", registered)
		}
	})

	t.Run("conflict_with_pre_existing_command_is_rejected", func(t *testing.T) {
		dir := t.TempDir()
		createTestPlugin(t, dir, "version", "version-bin")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		root.AddCommand(&cobra.Command{Use: "version"})
		Register(root, plugins, envFn)

		cmd, _, err := root.Find([]string{"version"})
		if err != nil {
			t.Fatalf("Find failed: %v", err)
		}
		if cmd.Annotations["type"] == "plugin" {
			t.Error("plugin overwrote the pre-existing built-in command")
		}
	})
}

func TestDiscoverAndRegister(t *testing.T) {
	t.Run("smoke_test", func(t *testing.T) {
		dir := t.TempDir()
		createTestPlugin(t, dir, "hello", "hello-bin")

		root := &cobra.Command{Use: "gol"}
		envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

		DiscoverAndRegister(root, dir, envFn)

		cmd, _, err := root.Find([]string{"hello"})
		if err != nil {
			t.Fatalf("Find failed: %v", err)
		}
		if cmd.Name() != "hello" {
			t.Errorf("expected command name %q, got %q", "hello", cmd.Name())
		}
	})

	t.Run("nonexistent_dir_does_not_panic", func(t *testing.T) {
		root := &cobra.Command{Use: "gol"}
		envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

		// Should not panic or error
		DiscoverAndRegister(root, "/nonexistent/path", envFn)

		if len(root.Commands()) != 0 {
			t.Errorf("expected 0 commands, got %d", len(root.Commands()))
		}
	})

	t.Run("unreadable_dir_logs_and_returns", func(t *testing.T) {
		// A plugin directory nested under a regular file cannot be listed
		// (ENOTDIR) by any uid, unlike a mode-0000 directory, which root
		// reads anyway. ENOTDIR is not ErrNotExist, so Discover errors.
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(blocker, "plugins")
		if _, err := Discover(dir); err == nil {
			t.Fatal("Discover() error = nil, want the unreadable directory to fail")
		}

		root := &cobra.Command{Use: "gol"}
		envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

		// Should not panic; the error path in DiscoverAndRegister just logs.
		DiscoverAndRegister(root, dir, envFn)

		if len(root.Commands()) != 0 {
			t.Errorf("expected 0 commands, got %d", len(root.Commands()))
		}
	})
}

func TestRegisterSubcommands(t *testing.T) {
	envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

	t.Run("creates_child_commands", func(t *testing.T) {
		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "check", Description: "Run checks"},
			{Name: "fix", Description: "Fix issues"},
		}
		createTestPluginWithSubs(t, dir, "health", "health-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		// Parent command should exist
		parentCmd, _, err := root.Find([]string{"health"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}
		if parentCmd.Name() != "health" {
			t.Errorf("parent name = %q, want %q", parentCmd.Name(), "health")
		}

		// Should NOT have DisableFlagParsing on parent
		if parentCmd.DisableFlagParsing {
			t.Error("parent should not have DisableFlagParsing when subcommands are defined")
		}

		// Child commands should exist
		for _, sub := range subs {
			childCmd, _, childErr := parentCmd.Find([]string{sub.Name})
			if childErr != nil {
				t.Fatalf("Find child %q failed: %v", sub.Name, childErr)
			}
			if childCmd.Name() != sub.Name {
				t.Errorf("child name = %q, want %q", childCmd.Name(), sub.Name)
			}
			if childCmd.Short != sub.Description {
				t.Errorf("child %q Short = %q, want %q", sub.Name, childCmd.Short, sub.Description)
			}
			if !childCmd.DisableFlagParsing {
				t.Errorf("child %q should have DisableFlagParsing", sub.Name)
			}
			if childCmd.Annotations["type"] != "plugin" {
				t.Errorf("child %q should have annotation type=plugin", sub.Name)
			}
		}
	})

	t.Run("default_subcommand_sets_parent_runE", func(t *testing.T) {
		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "all", Description: "Run all checks", Default: true},
			{Name: "secrets", Description: "Scan for secrets"},
		}
		createTestPluginWithSubs(t, dir, "scan", "scan-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"scan"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}

		// Parent should have a RunE (from default subcommand)
		if parentCmd.RunE == nil {
			t.Error("parent with default subcommand should have RunE set")
		}
	})

	t.Run("no_default_subcommand_is_a_group_command", func(t *testing.T) {
		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "check", Description: "Run checks"},
			{Name: "fix", Description: "Fix issues"},
		}
		createTestPluginWithSubs(t, dir, "lint", "lint-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"lint"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}

		// Without a default the parent only namespaces its subcommands, and
		// Cobra keeps parsing its flags.
		if parentCmd.RunE == nil || parentCmd.DisableFlagParsing {
			t.Error("parent without default subcommand should be a group command")
		}
	})

	t.Run("subcommand_with_empty_description", func(t *testing.T) {
		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "run", Description: ""},
		}
		createTestPluginWithSubs(t, dir, "nodesc", "nodesc-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"nodesc"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}

		childCmd, _, childErr := parentCmd.Find([]string{"run"})
		if childErr != nil {
			t.Fatalf("Find child 'run' failed: %v", childErr)
		}
		if childCmd.Short != "" {
			t.Errorf("child Short = %q, want empty string", childCmd.Short)
		}
	})

	t.Run("default_subcommand_runE_invokes_execute", func(t *testing.T) {
		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "all", Description: "Run all", Default: true},
		}
		createTestPluginWithSubs(t, dir, "defexec", "defexec-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"defexec"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}

		// Stub execCommandFn so the RunE closure actually runs.
		var capturedArgs []string
		stubExecCommand(t, func(bin string, args, environ []string) error {
			capturedArgs = args
			return nil
		})

		// Invoke the parent's RunE with no arguments — which is the only
		// invocation `default: true` promises to serve. Passing an unknown
		// argument here used to be accepted and silently prepended to the
		// default subcommand; that is asserted in
		// TestDefaultSubcommandDispatch.
		runErr := parentCmd.RunE(parentCmd, []string{})
		if runErr != nil {
			t.Fatalf("RunE failed: %v", runErr)
		}
		// The default subcommand "all" should be prepended.
		if len(capturedArgs) < 1 || capturedArgs[0] != "all" {
			t.Errorf("capturedArgs = %v, want first element 'all'", capturedArgs)
		}
	})

	t.Run("child_subcommand_runE_invokes_execute", func(t *testing.T) {
		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "check", Description: "Run checks"},
		}
		createTestPluginWithSubs(t, dir, "subexec", "subexec-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"subexec"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}
		childCmd, _, err := parentCmd.Find([]string{"check"})
		if err != nil {
			t.Fatalf("Find child failed: %v", err)
		}

		var capturedArgs []string
		stubExecCommand(t, func(bin string, args, environ []string) error {
			capturedArgs = args
			return nil
		})

		runErr := childCmd.RunE(childCmd, []string{"--verbose"})
		if runErr != nil {
			t.Fatalf("RunE failed: %v", runErr)
		}
		if len(capturedArgs) < 1 || capturedArgs[0] != "check" {
			t.Errorf("capturedArgs = %v, want first element 'check'", capturedArgs)
		}
	})

	t.Run("no_subcommands_uses_passthrough", func(t *testing.T) {
		dir := t.TempDir()
		createTestPlugin(t, dir, "simple", "simple-bin")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		cmd, _, err := root.Find([]string{"simple"})
		if err != nil {
			t.Fatalf("Find failed: %v", err)
		}

		// Should have DisableFlagParsing for backward compat
		if !cmd.DisableFlagParsing {
			t.Error("plugin without subcommands should have DisableFlagParsing")
		}
		if len(cmd.Commands()) != 0 {
			t.Errorf("expected 0 child commands, got %d", len(cmd.Commands()))
		}
	})

	t.Run("completion_type_wires_valid_args", func(t *testing.T) {
		saved := completionResolverFn
		t.Cleanup(func() { completionResolverFn = saved })

		SetCompletionResolver(func(ct string) []string {
			if ct == "clusters" {
				return []string{"dev", "qa8025", "staging"}
			}
			return nil
		})

		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "add", Description: "Add item", Default: true},
			{Name: "delete", Description: "Remove item", CompletionType: "clusters"},
			{Name: "refresh", Description: "Refresh item", CompletionType: "clusters"},
		}
		createTestPluginWithSubs(t, dir, "completable", "completable-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"completable"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}

		// "add" should NOT have ValidArgsFunction (no completion type)
		addCmd, _, err := parentCmd.Find([]string{"add"})
		if err != nil {
			t.Fatalf("Find add failed: %v", err)
		}
		if addCmd.ValidArgsFunction != nil {
			t.Error("add subcommand should not have ValidArgsFunction")
		}

		// "delete" SHOULD have ValidArgsFunction
		deleteCmd, _, err := parentCmd.Find([]string{"delete"})
		if err != nil {
			t.Fatalf("Find delete failed: %v", err)
		}
		if deleteCmd.ValidArgsFunction == nil {
			t.Fatal("delete subcommand should have ValidArgsFunction")
		}

		completions, directive := deleteCmd.ValidArgsFunction(deleteCmd, nil, "")
		if directive != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("directive = %v, want ShellCompDirectiveNoFileComp", directive)
		}
		want := []string{"dev", "qa8025", "staging"}
		if len(completions) != len(want) {
			t.Fatalf("got %d completions, want %d", len(completions), len(want))
		}
		for i, w := range want {
			if completions[i] != w {
				t.Errorf("completions[%d] = %q, want %q", i, completions[i], w)
			}
		}

		// "delete" should keep DisableFlagParsing (passthrough to plugin binary)
		// ValidArgsFunction still works with DisableFlagParsing enabled
		if !deleteCmd.DisableFlagParsing {
			t.Error("subcommand with completionType should keep DisableFlagParsing")
		}
	})

	t.Run("completion_type_without_resolver", func(t *testing.T) {
		saved := completionResolverFn
		t.Cleanup(func() { completionResolverFn = saved })
		completionResolverFn = nil

		dir := t.TempDir()
		subs := []Subcommand{
			{Name: "remove", Description: "Remove item", CompletionType: "clusters"},
		}
		createTestPluginWithSubs(t, dir, "noresolver", "noresolver-bin", subs)

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		Register(root, plugins, envFn)

		parentCmd, _, err := root.Find([]string{"noresolver"})
		if err != nil {
			t.Fatalf("Find parent failed: %v", err)
		}

		removeCmd, _, err := parentCmd.Find([]string{"remove"})
		if err != nil {
			t.Fatalf("Find remove failed: %v", err)
		}

		// Without resolver, should fall back to no completion
		if removeCmd.ValidArgsFunction != nil {
			t.Error("subcommand with completionType but no resolver should not have ValidArgsFunction")
		}
		// Should keep DisableFlagParsing when no resolver
		if !removeCmd.DisableFlagParsing {
			t.Error("subcommand without resolver should keep DisableFlagParsing")
		}
	})
}

func TestRegisterWithParent(t *testing.T) {
	envFn := func() ExecutionEnv { return ExecutionEnv{GolemVersion: "1.0.0"} }

	t.Run("registers_under_parent_command", func(t *testing.T) {
		dir := t.TempDir()
		createTestPluginWithParent(t, dir, "repo-health", "repo-health-bin", "validate")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		validateCmd := &cobra.Command{Use: "validate", Short: "Validation commands"}
		root.AddCommand(validateCmd)

		Register(root, plugins, envFn)

		// Plugin should be under validate, not root
		child := newCommandIndex().find(validateCmd, "repo-health")
		if child == nil {
			t.Fatal("expected repo-health under validate, not found")
		}
		if child.Annotations["type"] != "plugin" {
			t.Error("expected annotation type=plugin")
		}

		// Should NOT be a root child
		rootChild := newCommandIndex().find(root, "repo-health")
		if rootChild != nil {
			t.Error("repo-health should not be a direct child of root")
		}
	})

	t.Run("skips_when_parent_not_found", func(t *testing.T) {
		dir := t.TempDir()
		createTestPluginWithParent(t, dir, "orphan", "orphan-bin", "nonexistent")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		initialCount := len(root.Commands())
		Register(root, plugins, envFn)

		if len(root.Commands()) != initialCount {
			t.Errorf("expected command count to stay %d, got %d", initialCount, len(root.Commands()))
		}
	})

	t.Run("skips_when_parent_is_plugin", func(t *testing.T) {
		dir := t.TempDir()
		createTestPluginWithParent(t, dir, "child-plug", "child-bin", "other-plugin")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		otherPlugin := &cobra.Command{
			Use:         "other-plugin",
			Annotations: map[string]string{"type": "plugin"},
		}
		root.AddCommand(otherPlugin)

		initialCount := len(root.Commands())
		Register(root, plugins, envFn)

		if len(root.Commands()) != initialCount {
			t.Errorf("expected command count to stay %d, got %d", initialCount, len(root.Commands()))
		}
		if len(otherPlugin.Commands()) != 0 {
			t.Errorf("expected 0 children on other-plugin, got %d", len(otherPlugin.Commands()))
		}
	})

	t.Run("skips_when_conflicts_with_parent_child", func(t *testing.T) {
		dir := t.TempDir()
		createTestPluginWithParent(t, dir, "charts", "charts-bin", "validate")

		plugins, err := Discover(dir)
		if err != nil {
			t.Fatalf("discover failed: %v", err)
		}

		root := &cobra.Command{Use: "gol"}
		validateCmd := &cobra.Command{Use: "validate", Short: "Validation commands"}
		chartsCmd := &cobra.Command{Use: "charts", Short: "Validate charts"}
		validateCmd.AddCommand(chartsCmd)
		root.AddCommand(validateCmd)

		Register(root, plugins, envFn)

		// validate should still have exactly 1 child (the original charts)
		if len(validateCmd.Commands()) != 1 {
			t.Errorf("expected 1 child of validate, got %d", len(validateCmd.Commands()))
		}
		// The existing charts command should NOT have plugin annotation
		if validateCmd.Commands()[0].Annotations != nil && validateCmd.Commands()[0].Annotations["type"] == "plugin" {
			t.Error("original charts command should not have plugin annotation")
		}
	})
}

func TestBuildExampleBlock(t *testing.T) {
	tests := []struct {
		name     string
		examples []string
		want     string
	}{
		{"nil", nil, ""},
		{"empty", []string{}, ""},
		{"single", []string{"gol foo"}, "  gol foo"},
		{"multiple", []string{"gol foo", "gol foo --bar"}, "  gol foo\n  gol foo --bar"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildExampleBlock(tc.examples)
			if got != tc.want {
				t.Errorf("buildExampleBlock(%v) = %q, want %q", tc.examples, got, tc.want)
			}
		})
	}
}

func TestFindChildCommand(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	child := &cobra.Command{Use: "child"}
	root.AddCommand(child)

	t.Run("found", func(t *testing.T) {
		result := newCommandIndex().find(root, "child")
		if result == nil {
			t.Fatal("expected to find child command")
		}
		if result.Name() != "child" {
			t.Errorf("got %q, want %q", result.Name(), "child")
		}
	})

	t.Run("not_found", func(t *testing.T) {
		result := newCommandIndex().find(root, "nonexistent")
		if result != nil {
			t.Errorf("expected nil, got %q", result.Name())
		}
	})
}

func TestConflictAt(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	root.AddCommand(&cobra.Command{Use: "existing"})
	root.AddCommand(&cobra.Command{
		Use:         "from-a-plugin",
		Annotations: map[string]string{"type": "plugin"},
	})

	index := newCommandIndex()
	if index.conflictAt(root, "existing") == nil {
		t.Error("expected a conflict for an existing built-in command")
	}
	if err := index.conflictAt(root, "new-cmd"); err != nil {
		t.Errorf("expected no conflict for a free name, got %v", err)
	}
	// A command a plugin contributed is not a conflict, so the check gives the
	// same answer before and after that plugin registers.
	if err := index.conflictAt(root, "from-a-plugin"); err != nil {
		t.Errorf("expected no conflict against a plugin's own command, got %v", err)
	}
}
