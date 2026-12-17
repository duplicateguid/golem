package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

func TestNewInstallCmd(t *testing.T) {
	cmd := newInstallCmd(func() string { return "" })

	if cmd.Use != "install <source>" {
		t.Errorf("Use = %q, want %q", cmd.Use, "install <source>")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Long == "" {
		t.Error("Long should not be empty")
	}
	if cmd.Args == nil {
		t.Fatal("Args should not be nil")
	}

	// Verify flags.
	tests := []struct {
		flag     string
		defValue string
	}{
		{"force", "false"},
		{"from-source", ""},
		{"branch", ""},
	}
	for _, tt := range tests {
		f := cmd.Flags().Lookup(tt.flag)
		if f == nil {
			t.Errorf("missing --%s flag", tt.flag)
			continue
		}
		if f.DefValue != tt.defValue {
			t.Errorf("--%s default = %q, want %q", tt.flag, f.DefValue, tt.defValue)
		}
	}
}

func TestInstallCmd_Execute_InvalidSource(t *testing.T) {
	tmp := t.TempDir()
	restore := config.OverrideConfigDir(tmp)
	t.Cleanup(restore)

	cmd := newInstallCmd(func() string { return "" })
	cmd.SetArgs([]string{"./nonexistent-path-12345"})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for invalid source")
	}
}

func TestInstallCmd_CreatesAPrivateConfigDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "golem")
	t.Cleanup(config.OverrideConfigDir(dir))

	if err := runInstall(newInstallCmd(func() string { return "" }), "./nonexistent", installFlags{}); err == nil {
		t.Fatal("expected error for invalid source")
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat config dir: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("config dir mode = %#o, want 0700", got)
	}
}

func TestInstallCmd_ReportsAnUncreatableConfigDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(config.OverrideConfigDir(filepath.Join(file, "golem")))

	err := runInstall(newInstallCmd(func() string { return "" }), "./nonexistent", installFlags{})
	if err == nil || !strings.Contains(err.Error(), "create config directory") {
		t.Errorf("runInstall() = %v, want the config directory failure", err)
	}
}

func TestPrintInstallResult(t *testing.T) {
	tools := &pluginpkg.PluginManifest{Name: "tools", Version: "0.1.0"}
	tests := []struct {
		name       string
		res        pluginpkg.InstallResult
		wantStdout string
		wantStderr string
	}{
		{
			name:       "fresh install",
			res:        pluginpkg.InstallResult{Manifest: tools},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0) installed successfully\n",
		},
		{
			name:       "already installed from the same release",
			res:        pluginpkg.InstallResult{Manifest: tools, AlreadyInstalled: true},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0) already installed\n",
		},
		{
			name: "already installed from another release",
			res: pluginpkg.InstallResult{Manifest: tools, AlreadyInstalled: true,
				InstalledRelease: "5.1.0", ResolvedRelease: "5.2.0"},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0) already installed\n",
			wantStderr: "note: plugin \"tools\" was installed from golem 5.1.0; run `gol plugin update tools` " +
				"to switch to the plugin shipped with golem 5.2.0\n",
		},
		{
			name: "already installed from another release of its own repository",
			res: pluginpkg.InstallResult{Manifest: tools, AlreadyInstalled: true, ReleasedBy: "golem-semver",
				InstalledRelease: "v1.0.0", ResolvedRelease: "v1.0.1"},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0) already installed\n",
			wantStderr: "note: plugin \"tools\" was installed from golem-semver v1.0.0; run `gol plugin update tools` " +
				"to switch to the plugin shipped with golem-semver v1.0.1\n",
		},
		{
			name: "already installed with an unknown release",
			res: pluginpkg.InstallResult{Manifest: tools, AlreadyInstalled: true,
				InstalledRelease: "5.1.0"},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0) already installed\n",
		},
		{
			name: "already installed with the same release recorded twice",
			res: pluginpkg.InstallResult{Manifest: tools, AlreadyInstalled: true,
				InstalledRelease: "5.1.0", ResolvedRelease: "5.1.0"},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0) already installed\n",
		},
		{
			name: "remote text is cleaned",
			res: pluginpkg.InstallResult{
				Manifest:         &pluginpkg.PluginManifest{Name: "tools\x1b", Version: "0.1.0\x1b[2J\r"},
				AlreadyInstalled: true, InstalledRelease: "5.0.0\x07", ResolvedRelease: "5.1.0\x1b",
				ReleasedBy: "acme/x\x1b",
			},
			wantStdout: "✓ Plugin \"tools\" (v0.1.0[2J) already installed\n",
			wantStderr: "note: plugin \"tools\" was installed from acme/x 5.0.0; run `gol plugin update tools` " +
				"to switch to the plugin shipped with acme/x 5.1.0\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			printInstallResult(&stdout, &stderr, tt.res)
			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", got, tt.wantStdout)
			}
			if got := stderr.String(); got != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", got, tt.wantStderr)
			}
		})
	}
}
