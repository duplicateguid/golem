package plugin

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// TestNewPluginCmdSetsIndexCLIVersion: nothing else sets index.CLIVersion, and
// an unset one silently makes every core-track cache entry stale (§3.9).
func TestNewPluginCmdSetsIndexCLIVersion(t *testing.T) {
	orig := index.CLIVersion
	t.Cleanup(func() { index.CLIVersion = orig })

	NewPluginCmd(Deps{Verbose: func() bool { return false }, Version: func() string { return "5.4.0" }})
	if index.CLIVersion != "5.4.0" {
		t.Errorf("index.CLIVersion = %q, want 5.4.0", index.CLIVersion)
	}
}

// TestRequiredPluginIsNotDisabledOrRemoved: semver cannot be disabled or
// removed, with or without --yes, and nothing on disk is touched (§6.2).
func TestRequiredPluginIsNotDisabledOrRemoved(t *testing.T) {
	pluginDir := setupTestPlugin(t, "semver", true)
	restore := config.OverrideConfigDir(filepath.Dir(pluginDir))
	t.Cleanup(restore)

	tests := []struct {
		name string
		cmd  *cobra.Command
		args []string
		verb string
	}{
		{"disable", newDisableCmd(), []string{"semver"}, "disabled"},
		{"remove", newRemoveCmd(), []string{"semver"}, "removed"},
		{"remove --yes", newRemoveCmd(), []string{"semver", "--yes"}, "removed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cmd.SetArgs(tt.args)
			tt.cmd.SetOut(&bytes.Buffer{})
			tt.cmd.SetErr(&bytes.Buffer{})
			err := tt.cmd.Execute()
			var req *pluginpkg.RequiredPluginError
			if !errors.As(err, &req) || req.Code() != pluginpkg.RequiredPluginCode {
				t.Fatalf("error = %v, want a required-plugin refusal", err)
			}
			want := "semver is required by gol for version resolution (gol repo-version, build, publish) and cannot be " + tt.verb
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want %q", err, want)
			}
			if m := readTestManifest(t, pluginDir, "semver"); !m.IsEnabled() {
				t.Error("the refused command changed the plugin")
			}
		})
	}
}

func TestHelpIsGeneratedFromTheIndex(t *testing.T) {
	// The shipped index adds no core-track name to the seed's, so the test
	// gives its copy one.
	const allCore = "extra, plugin-manager."
	installHelp := func(t *testing.T) string {
		t.Helper()
		stdout, _, err := runPlugin(t, "", "install", "--help")
		if err != nil {
			t.Fatal(err)
		}
		return stdout
	}

	e := newTestEnv(t)
	before := installHelp(t)
	assertContains(t, before, "\n  plugin-manager.\n")
	if strings.Contains(before, allCore) || strings.Contains(before, corePluginsMarker) {
		t.Errorf("help without the plugin manager = %s", before)
	}

	e.installPluginManager(t)
	managerIndex := filepath.Join(config.PluginDir(), "plugin-manager", index.ManagerFileName)
	shipped, err := os.ReadFile(managerIndex)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, managerIndex, strings.Replace(string(shipped),
		"provides: [plugin-manager]", "provides: [extra, plugin-manager]", 1))
	assertContains(t, installHelp(t),
		allCore,
		"semver, required for version resolution",
		"duplicateguid/golem-plugins (track own",
		"tags projects/golem-semver/v<version>",
		"in range ^1.0.0",
		"gol plugin install <golem-plugins checkout>/projects/golem-semver",
		"gol plugin install semver --from-source duplicateguid/golem-plugins",
	)
	if update := newUpdateCmd(func() string { return "" }).Long; !strings.Contains(update,
		"newest stable duplicateguid/golem-plugins release in range ^1.0.0") {
		t.Errorf("update help = %q", update)
	}
	if _, ok := seedEntry("acme/absent"); ok {
		t.Error("seedEntry found a repo the seed does not list")
	}
}
