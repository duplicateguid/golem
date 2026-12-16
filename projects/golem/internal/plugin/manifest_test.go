package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseManifest(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		useFile   bool // false means file_not_found
		wantErr   bool
		errSubstr string
	}{
		{
			name: "valid_minimal",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
examples:
  - "gol my-plugin"
`,
			useFile: true,
			wantErr: false,
		},
		{
			name: "valid_full",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.2.3
shortDescription: A test plugin
longDescription: A longer description of the test plugin
command: my-plugin
author: Test Author
homepage: https://example.com
parent: validate
examples:
  - "gol validate my-plugin"
  - "gol validate my-plugin --verbose"
platforms:
  - os: linux
    arch: amd64
    command: my-plugin-linux
  - os: darwin
    arch: arm64
    command: my-plugin-darwin
source:
  type: git
  url: https://github.com/example/plugin.git
  ref: v1.2.3
hooks:
  install: make install
  update: make update
`,
			useFile: true,
			wantErr: false,
		},
		{
			name: "missing_name",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "name",
		},
		{
			name: "missing_version",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
shortDescription: A test plugin
command: my-plugin
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "version",
		},
		{
			name: "missing_command",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "command",
		},
		{
			name: "missing_short_description",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
command: my-plugin
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "shortDescription",
		},
		{
			name:    "invalid_yaml",
			content: `{{{not: valid: yaml`,
			useFile: true,
			wantErr: true,
		},
		{
			name:    "file_not_found",
			useFile: false,
			wantErr: true,
		},
		{
			name: "empty_api_version",
			content: `name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
examples:
  - "gol my-plugin"
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "apiVersion",
		},
		{
			name: "wrong_api_version",
			content: `apiVersion: v2
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "apiVersion",
		},
		{
			name: "rejects_v1_schema",
			content: `apiVersion: golem.udit.ca/v1
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
examples:
  - "gol my-plugin"
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "golem.udit.ca/v2",
		},
		{
			name: "rejects_foreign_group_naming_the_supported_one",
			content: `apiVersion: example.invalid/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
examples:
  - "gol my-plugin"
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: `unsupported apiVersion "example.invalid/v2", expected "golem.udit.ca/v2"`,
		},
		{
			name: "rejects_missing_golem_major",
			content: `apiVersion: golem.udit.ca/v2
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
examples:
  - "gol my-plugin"
`,
			useFile:   true,
			wantErr:   true,
			errSubstr: "golemMajor",
		},
		{
			name: "valid_with_subcommands",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: A test plugin
command: my-plugin
examples:
  - "gol my-plugin check"
  - "gol my-plugin fix"
subcommands:
  - name: check
    description: Run checks
  - name: fix
    description: Fix issues
    default: true
`,
			useFile: true,
			wantErr: false,
		},
		{
			name: "valid_with_completion_type",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: cluster
version: 1.0.0
shortDescription: Cluster management
command: cluster-bin
examples:
  - "gol cluster add"
  - "gol cluster delete qa8025"
subcommands:
  - name: add
    description: Add a cluster
    default: true
  - name: delete
    description: Remove a cluster
    completionType: clusters
`,
			useFile: true,
			wantErr: false,
		},
		{
			name:      "missing_examples",
			content:   "apiVersion: golem.udit.ca/v2\ngolemMajor: 1\nname: my-plugin\nversion: 1.0.0\nshortDescription: test\ncommand: my-plugin\n",
			useFile:   true,
			wantErr:   true,
			errSubstr: "examples",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			if tc.useFile {
				dir := t.TempDir()
				path = filepath.Join(dir, ManifestFileName)
				if err := os.WriteFile(path, []byte(tc.content), 0644); err != nil {
					t.Fatalf("writing test manifest: %v", err)
				}
			} else {
				path = filepath.Join(t.TempDir(), "nonexistent", ManifestFileName)
			}

			m, err := ParseManifest(path)

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
					t.Errorf("error %q should contain %q", err.Error(), tc.errSubstr)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if m == nil {
				t.Fatal("expected manifest, got nil")
			}
		})
	}
}

func TestResolveCommand(t *testing.T) {
	currentOS := runtime.GOOS
	currentArch := runtime.GOARCH

	tests := []struct {
		name      string
		manifest  PluginManifest
		setupCmd  string // filename to create as executable in pluginDir
		wantErr   bool
		errSubstr string
	}{
		{
			name: "default_command",
			manifest: PluginManifest{
				Command: "my-plugin",
			},
			setupCmd: "my-plugin",
			wantErr:  false,
		},
		{
			name: "platform_match",
			manifest: PluginManifest{
				Command: "my-plugin",
				Platforms: []Platform{
					{OS: currentOS, Arch: currentArch, Command: "my-plugin-platform"},
				},
			},
			setupCmd: "my-plugin-platform",
			wantErr:  false,
		},
		{
			name: "platform_no_match",
			manifest: PluginManifest{
				Command: "my-plugin",
				Platforms: []Platform{
					{OS: "fakeos", Arch: "fakearch", Command: "my-plugin-fake"},
				},
			},
			setupCmd:  "my-plugin",
			wantErr:   true,
			errSubstr: "does not support",
		},
		{
			name: "platform_fallback",
			manifest: PluginManifest{
				Command: "my-plugin",
				Platforms: []Platform{
					{OS: currentOS, Arch: currentArch},
				},
			},
			setupCmd: "my-plugin",
			wantErr:  false,
		},
		{
			name: "command_not_found",
			manifest: PluginManifest{
				Command: "nonexistent-binary",
			},
			setupCmd: "", // don't create any file
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()

			if tc.setupCmd != "" {
				cmdPath := filepath.Join(dir, tc.setupCmd)
				if err := os.WriteFile(cmdPath, []byte("#!/bin/sh\n"), 0755); err != nil {
					t.Fatalf("creating test command: %v", err)
				}
			}

			result, err := tc.manifest.ResolveCommand(dir)

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
					t.Errorf("error %q should contain %q", err.Error(), tc.errSubstr)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !filepath.IsAbs(result) {
				t.Errorf("expected absolute path, got %q", result)
			}
			if _, err := os.Stat(result); err != nil {
				t.Errorf("resolved command does not exist: %v", err)
			}
		})
	}
}

func TestWriteManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ManifestFileName)

	original := &PluginManifest{
		APIVersion:       SupportedAPIVersion,
		GolemMajor:       5,
		Name:             "test-plugin",
		Version:          "2.0.0",
		ShortDescription: "A roundtrip test",
		Command:          "test-bin",
		Author:           "Tester",
		Homepage:         "https://example.com",
		Examples:         []string{"gol test-plugin"},
	}

	if err := WriteManifest(path, original); err != nil {
		t.Fatalf("WriteManifest failed: %v", err)
	}

	parsed, err := ParseManifest(path)
	if err != nil {
		t.Fatalf("ParseManifest after write failed: %v", err)
	}

	if parsed.Name != original.Name {
		t.Errorf("Name = %q, want %q", parsed.Name, original.Name)
	}
	if parsed.Version != original.Version {
		t.Errorf("Version = %q, want %q", parsed.Version, original.Version)
	}
	if parsed.ShortDescription != original.ShortDescription {
		t.Errorf("ShortDescription = %q, want %q", parsed.ShortDescription, original.ShortDescription)
	}
	if parsed.Command != original.Command {
		t.Errorf("Command = %q, want %q", parsed.Command, original.Command)
	}
	if parsed.Author != original.Author {
		t.Errorf("Author = %q, want %q", parsed.Author, original.Author)
	}
	if parsed.Homepage != original.Homepage {
		t.Errorf("Homepage = %q, want %q", parsed.Homepage, original.Homepage)
	}
	if parsed.APIVersion != original.APIVersion {
		t.Errorf("APIVersion = %q, want %q", parsed.APIVersion, original.APIVersion)
	}
}

func TestWriteManifest_ErrorPaths(t *testing.T) {
	t.Run("nonexistent_directory", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "no", "such", "dir", ManifestFileName)
		m := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			GolemMajor:       5,
			Name:             "test-plugin",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "test-bin",
		}
		err := WriteManifest(path, m)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "writing manifest") {
			t.Errorf("error %q should contain 'writing manifest'", err.Error())
		}
	})

	t.Run("roundtrip_preserves_enabled_false", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, ManifestFileName)

		disabled := false
		m := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			GolemMajor:       5,
			Name:             "disabled-plugin",
			Version:          "1.0.0",
			ShortDescription: "disabled test",
			Command:          "dp-bin",
			Enabled:          &disabled,
			Examples:         []string{"golem disabled-plugin"},
		}

		if err := WriteManifest(path, m); err != nil {
			t.Fatalf("WriteManifest failed: %v", err)
		}

		parsed, err := ParseManifest(path)
		if err != nil {
			t.Fatalf("ParseManifest failed: %v", err)
		}
		if parsed.IsEnabled() {
			t.Error("expected Enabled=false to be preserved after roundtrip")
		}
	})
}

func TestResolveCommand_NotExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable permission check not applicable on Windows")
	}

	dir := t.TempDir()
	cmdPath := filepath.Join(dir, "not-executable")
	if err := os.WriteFile(cmdPath, []byte("#!/bin/sh\n"), 0644); err != nil {
		t.Fatalf("creating test command: %v", err)
	}

	m := PluginManifest{Command: "not-executable"}
	_, err := m.ResolveCommand(dir)
	if err == nil {
		t.Fatal("expected error for non-executable file, got nil")
	}
	if !strings.Contains(err.Error(), "not executable") {
		t.Errorf("error %q should contain 'not executable'", err.Error())
	}
}

func TestResolveCommand_PathTraversal(t *testing.T) {
	dir := t.TempDir()

	tests := []struct {
		name    string
		command string
	}{
		{"relative_escape", "../../etc/passwd"},
		{"dot_dot_simple", "../evil"},
		{"nested_escape", "sub/../../evil"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := PluginManifest{Command: tc.command}
			_, err := m.ResolveCommand(dir)
			if err == nil {
				t.Fatal("expected error for path traversal, got nil")
				return
			}
			if !strings.Contains(err.Error(), "escapes plugin directory") {
				t.Errorf("error %q should contain 'escapes plugin directory'", err.Error())
			}
		})
	}
}

func TestCheckExecutable_RejectsDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("executable permission check not applicable on Windows")
	}

	dir := t.TempDir()
	subDir := filepath.Join(dir, "my-plugin")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("creating test dir: %v", err)
	}

	m := PluginManifest{Command: "my-plugin"}
	_, err := m.ResolveCommand(dir)
	if err == nil {
		t.Fatal("expected error for directory command, got nil")
		return
	}
	if !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("error %q should contain 'not a regular file'", err.Error())
	}
}

func TestValidate(t *testing.T) {
	validManifest := func() PluginManifest {
		return PluginManifest{
			APIVersion:       SupportedAPIVersion,
			GolemMajor:       5,
			Name:             "my-plugin",
			Version:          "1.0.0",
			ShortDescription: "A test plugin",
			Command:          "my-plugin",
			Examples:         []string{"gol my-plugin"},
		}
	}

	tests := []struct {
		name      string
		modify    func(*PluginManifest)
		wantErr   bool
		errSubstr string
	}{
		{
			name:    "valid",
			modify:  func(_ *PluginManifest) {},
			wantErr: false,
		},
		{
			name:      "missing_name",
			modify:    func(m *PluginManifest) { m.Name = "" },
			wantErr:   true,
			errSubstr: "name",
		},
		{
			name:      "missing_version",
			modify:    func(m *PluginManifest) { m.Version = "" },
			wantErr:   true,
			errSubstr: "version",
		},
		{
			name:      "missing_short_description",
			modify:    func(m *PluginManifest) { m.ShortDescription = "" },
			wantErr:   true,
			errSubstr: "shortDescription",
		},
		{
			name:      "missing_command",
			modify:    func(m *PluginManifest) { m.Command = "" },
			wantErr:   true,
			errSubstr: "command",
		},
		{
			name:      "wrong_api_version",
			modify:    func(m *PluginManifest) { m.APIVersion = "bad/v99" },
			wantErr:   true,
			errSubstr: "apiVersion",
		},
		{
			name:      "empty_api_version",
			modify:    func(m *PluginManifest) { m.APIVersion = "" },
			wantErr:   true,
			errSubstr: "apiVersion",
		},
		{
			name:      "missing_golem_major",
			modify:    func(m *PluginManifest) { m.GolemMajor = 0 },
			wantErr:   true,
			errSubstr: "golemMajor",
		},
		{
			name:      "negative_golem_major",
			modify:    func(m *PluginManifest) { m.GolemMajor = -1 },
			wantErr:   true,
			errSubstr: "golemMajor",
		},
		{
			name: "valid_subcommands",
			modify: func(m *PluginManifest) {
				m.Subcommands = []Subcommand{
					{Name: "check", Description: "Run checks"},
					{Name: "fix", Description: "Fix issues"},
				}
			},
			wantErr: false,
		},
		{
			name: "subcommand_with_default",
			modify: func(m *PluginManifest) {
				m.Subcommands = []Subcommand{
					{Name: "all", Description: "Run all", Default: true},
					{Name: "check", Description: "Run checks"},
				}
			},
			wantErr: false,
		},
		{
			name: "subcommand_missing_name",
			modify: func(m *PluginManifest) {
				m.Subcommands = []Subcommand{
					{Name: "", Description: "Missing name"},
				}
			},
			wantErr:   true,
			errSubstr: "subcommand missing required field: name",
		},
		{
			name: "subcommand_missing_description",
			modify: func(m *PluginManifest) {
				m.Subcommands = []Subcommand{
					{Name: "check", Description: ""},
				}
			},
			wantErr:   true,
			errSubstr: "missing required field: description",
		},
		{
			name: "duplicate_subcommand_names",
			modify: func(m *PluginManifest) {
				m.Subcommands = []Subcommand{
					{Name: "check", Description: "First"},
					{Name: "check", Description: "Second"},
				}
			},
			wantErr:   true,
			errSubstr: "duplicate subcommand name",
		},
		{
			name: "multiple_defaults",
			modify: func(m *PluginManifest) {
				m.Subcommands = []Subcommand{
					{Name: "a", Description: "A", Default: true},
					{Name: "b", Description: "B", Default: true},
				}
			},
			wantErr:   true,
			errSubstr: "at most one subcommand",
		},
		{
			name:      "missing_examples",
			modify:    func(m *PluginManifest) { m.Examples = nil },
			wantErr:   true,
			errSubstr: "examples",
		},
		{
			name:      "empty_examples_array",
			modify:    func(m *PluginManifest) { m.Examples = []string{} },
			wantErr:   true,
			errSubstr: "examples",
		},
		{
			name:      "empty_example_entry",
			modify:    func(m *PluginManifest) { m.Examples = []string{"gol foo", ""} },
			wantErr:   true,
			errSubstr: "examples[1] must not be empty",
		},
		{
			name: "valid_with_parent",
			modify: func(m *PluginManifest) {
				m.Parent = "validate"
				m.Examples = []string{"gol validate my-plugin"}
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := validManifest()
			tc.modify(&m)

			err := m.Validate()

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
					t.Errorf("error %q should contain %q", err.Error(), tc.errSubstr)
				}
				return
			}

			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestDefaultSubcommand(t *testing.T) {
	tests := []struct {
		name     string
		subs     []Subcommand
		wantName string
		wantNil  bool
	}{
		{
			name:    "no_subcommands",
			subs:    nil,
			wantNil: true,
		},
		{
			name: "no_default",
			subs: []Subcommand{
				{Name: "a", Description: "A"},
				{Name: "b", Description: "B"},
			},
			wantNil: true,
		},
		{
			name: "has_default",
			subs: []Subcommand{
				{Name: "a", Description: "A"},
				{Name: "b", Description: "B", Default: true},
			},
			wantName: "b",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := PluginManifest{Subcommands: tc.subs}
			got := m.DefaultSubcommand()
			if tc.wantNil {
				if got != nil {
					t.Errorf("expected nil, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected non-nil subcommand")
			}
			if got.Name != tc.wantName {
				t.Errorf("Name = %q, want %q", got.Name, tc.wantName)
			}
		})
	}
}

func TestIsEnabled(t *testing.T) {
	t.Run("nil_means_enabled", func(t *testing.T) {
		m := PluginManifest{Enabled: nil}
		if !m.IsEnabled() {
			t.Error("nil Enabled should mean enabled")
		}
	})

	t.Run("true_means_enabled", func(t *testing.T) {
		v := true
		m := PluginManifest{Enabled: &v}
		if !m.IsEnabled() {
			t.Error("Enabled=true should mean enabled")
		}
	})

	t.Run("false_means_disabled", func(t *testing.T) {
		v := false
		m := PluginManifest{Enabled: &v}
		if m.IsEnabled() {
			t.Error("Enabled=false should mean disabled")
		}
	})
}

func TestSetEnabled(t *testing.T) {
	t.Run("disable_plugin", func(t *testing.T) {
		dir := t.TempDir()
		pluginDir := filepath.Join(dir, "test-plugin")
		if err := os.MkdirAll(pluginDir, 0755); err != nil {
			t.Fatal(err)
		}

		m := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			GolemMajor:       5,
			Name:             "test-plugin",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "test-bin",
			Examples:         []string{"gol test-plugin"},
		}
		if err := WriteManifest(filepath.Join(pluginDir, ManifestFileName), m); err != nil {
			t.Fatal(err)
		}
		// Create executable so ParseManifest → ResolveCommand won't fail later
		if err := os.WriteFile(filepath.Join(pluginDir, "test-bin"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}

		if err := SetEnabled(dir, "test-plugin", false); err != nil {
			t.Fatalf("SetEnabled(false) failed: %v", err)
		}

		reloaded, err := ParseManifest(filepath.Join(pluginDir, ManifestFileName))
		if err != nil {
			t.Fatalf("ParseManifest after disable: %v", err)
		}
		if reloaded.IsEnabled() {
			t.Error("plugin should be disabled after SetEnabled(false)")
		}
	})

	t.Run("enable_plugin", func(t *testing.T) {
		dir := t.TempDir()
		pluginDir := filepath.Join(dir, "test-plugin")
		if err := os.MkdirAll(pluginDir, 0755); err != nil {
			t.Fatal(err)
		}

		disabled := false
		m := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			GolemMajor:       5,
			Name:             "test-plugin",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "test-bin",
			Enabled:          &disabled,
			Examples:         []string{"gol test-plugin"},
		}
		if err := WriteManifest(filepath.Join(pluginDir, ManifestFileName), m); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "test-bin"), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}

		if err := SetEnabled(dir, "test-plugin", true); err != nil {
			t.Fatalf("SetEnabled(true) failed: %v", err)
		}

		reloaded, err := ParseManifest(filepath.Join(pluginDir, ManifestFileName))
		if err != nil {
			t.Fatalf("ParseManifest after enable: %v", err)
		}
		if !reloaded.IsEnabled() {
			t.Error("plugin should be enabled after SetEnabled(true)")
		}
	})

	t.Run("nonexistent_plugin", func(t *testing.T) {
		dir := t.TempDir()
		err := SetEnabled(dir, "no-such-plugin", true)
		if err == nil {
			t.Fatal("expected error for nonexistent plugin")
		}
	})
}

func TestParseManifest_Enabled(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		wantEnabled bool
	}{
		{
			name: "absent_field_is_enabled",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: test
command: my-plugin
examples:
  - "gol my-plugin"
`,
			wantEnabled: true,
		},
		{
			name: "explicit_true",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: test
command: my-plugin
enabled: true
examples:
  - "gol my-plugin"
`,
			wantEnabled: true,
		},
		{
			name: "explicit_false",
			content: `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: my-plugin
version: 1.0.0
shortDescription: test
command: my-plugin
enabled: false
examples:
  - "gol my-plugin"
`,
			wantEnabled: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ManifestFileName)
			if err := os.WriteFile(path, []byte(tc.content), 0644); err != nil {
				t.Fatal(err)
			}

			m, err := ParseManifest(path)
			if err != nil {
				t.Fatalf("ParseManifest failed: %v", err)
			}
			if m.IsEnabled() != tc.wantEnabled {
				t.Errorf("IsEnabled() = %v, want %v", m.IsEnabled(), tc.wantEnabled)
			}
		})
	}
}
