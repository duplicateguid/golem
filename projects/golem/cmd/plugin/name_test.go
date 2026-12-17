package plugin

import (
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

// guardConfigDir stops the test unless the config directory is under the temp
// directory: the commands under test delete directories.
func guardConfigDir(t *testing.T) {
	t.Helper()
	dir := config.ConfigDir()
	if !strings.HasPrefix(dir, filepath.Clean(os.TempDir())+string(filepath.Separator)) {
		t.Fatalf("config directory %s is not under the temp directory", dir)
	}
}

// treeOf maps every path below root to its content.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[path] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		out[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCommandsRefuseAnInvalidName(t *testing.T) {
	absolute := filepath.Join(t.TempDir(), "elsewhere")
	named := []string{"..", ".", "", "a/../..", "a/b", absolute, "Bad_Name"}
	// For install a path is a source, so only its name forms are refused.
	sources := []string{"", "Bad_Name", "acme/extras:..", "acme/extras:.", "acme/extras:a/b"}
	commands := []struct {
		args  []string
		names []string
	}{
		{args: []string{"remove", "--yes"}, names: named},
		{args: []string{"remove"}, names: named},
		{args: []string{"enable"}, names: named},
		{args: []string{"disable"}, names: named},
		{args: []string{"update"}, names: named},
		{args: []string{"info"}, names: named},
		{args: []string{"install", "--force"}, names: sources},
		{args: []string{"install", "--from-source", extrasRepo}, names: []string{"..", ".", "", "a/b", absolute}},
	}
	for _, c := range commands {
		for _, name := range c.names {
			for _, jsonOutput := range []bool{false, true} {
				args := append([]string{}, c.args...)
				if jsonOutput {
					args = append(args, "--json")
				}
				args = append(args, "--", name)
				t.Run(strings.Join(args, " "), func(t *testing.T) {
					checkRefusedName(t, args, jsonOutput)
				})
			}
		}
	}
}

// badTool is installed under a name no install accepts.
const badTool = "My_Tool"

// badToolEnv is a config directory with badTool installed by hand.
func badToolEnv(t *testing.T) testEnv {
	t.Helper()
	e := newTestEnv(t)
	guardConfigDir(t)
	e.install(t, badTool, manifestText(badTool, "0.1.0", ""))
	writeTestFile(t, filepath.Join(e.dir, "config.yaml"), "auto-update: false\n")
	return e
}

func TestInstalledBadNameCanBeShownDisabledAndRemoved(t *testing.T) {
	for _, extra := range [][]string{nil, {"--json"}} {
		t.Run(strings.Join(extra, " "), func(t *testing.T) {
			badToolEnv(t)
			for _, args := range [][]string{{"info"}, {"disable"}, {"remove", "--yes"}} {
				stdout, _, err := runPlugin(t, "", append(append(args, extra...), badTool)...)
				if err != nil {
					t.Fatalf("%v: %v", args, err)
				}
				assertContains(t, stdout, badTool)
			}
			// The migrated copy goes; the legacy directory is left for
			// `gol plugin migrate --remove-legacy` (§7.6).
			if dir := installedDirOf(config.PluginDir(), badTool); dir != "" {
				t.Errorf("the plugin is still there: %s", dir)
			}
		})
	}
}

func TestInstalledBadNameCannotBeRun(t *testing.T) {
	// Another spelling of the name is not the installed plugin.
	cases := [][]string{
		{"enable", badTool}, {"update", badTool}, {"info", "my_tool"},
		{"disable", "my_tool"}, {"remove", "--yes", "my_tool"},
	}
	for _, args := range cases {
		for _, extra := range [][]string{nil, {"--json"}} {
			t.Run(strings.Join(append(args, extra...), " "), func(t *testing.T) {
				e := badToolEnv(t)
				// The flag goes right after the command name.
				checkRefused(t, e, slices.Concat(args[:1], extra, args[1:]), len(extra) > 0)
			})
		}
	}
}

func TestEnableAndUpdateSayToReinstall(t *testing.T) {
	for _, command := range []string{"enable", "update"} {
		badToolEnv(t)
		_, _, err := runPlugin(t, "", command, badTool)
		if err == nil || !strings.Contains(err.Error(), "gol plugin remove "+badTool) ||
			!strings.Contains(err.Error(), "reinstall") {
			t.Errorf("%s: error = %v, want it to say to remove and reinstall", command, err)
		}
	}
}

func TestUpdateAllReportsAnInstalledBadName(t *testing.T) {
	for _, args := range [][]string{{"update"}, {"update", "--json"}} {
		e := badToolEnv(t)
		e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", ""))
		before := treeOf(t, filepath.Join(config.PluginDir(), badTool))

		stdout, stderr, err := runPlugin(t, "", args...)

		assertExit(t, err, cmdutil.ExitInvalidName)
		if len(args) == 1 {
			assertContains(t, stderr, badTool, "reinstall")
			assertContains(t, stdout, notesPlugin)
		} else {
			doc := decode[actionDoc](t, stdout)
			if len(doc.Results) != 2 || doc.Results[0].Name != badTool || doc.Results[0].Status != resultFailed ||
				doc.Results[0].Error == nil || doc.Results[0].Error.Code != codeInvalidName {
				t.Errorf("results = %+v, want %s failed with %s", doc.Results, badTool, codeInvalidName)
			}
		}
		if !maps.Equal(before, treeOf(t, filepath.Join(config.PluginDir(), badTool))) {
			t.Error("the plugin changed")
		}
	}
}

func TestInstallRefusesAnInvalidManifestName(t *testing.T) {
	newTestEnv(t)
	source := filepath.Join(t.TempDir(), "src")
	writePlugin(t, source, manifestText(badTool, "0.1.0", ""))

	stdout, _, err := runPlugin(t, "", "install", "--json", source)

	assertExit(t, err, cmdutil.ExitInvalidName)
	res := decode[actionDoc](t, stdout).Results[0]
	if res.Error == nil || res.Error.Code != codeInvalidName {
		t.Errorf("result = %+v, want %s", res, codeInvalidName)
	}
	if _, statErr := os.Stat(config.PluginDir()); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("the plugin directory was created: %v", statErr)
	}
}

// The root pre-run updates gol and runs the preflight, so a refused name must
// not get that far.
func TestRefusedNameSkipsTheRootPreRun(t *testing.T) {
	tests := []struct {
		args []string
		ran  bool
	}{
		{args: []string{"remove", "--yes", "--", ".."}},
		{args: []string{"enable", badTool}},
		{args: []string{"disable", "--", "a/b"}},
		{args: []string{"update", badTool}},
		{args: []string{"info", "--", ".."}},
		{args: []string{"install", "Bad_Name"}},
		{args: []string{"info", badTool}, ran: true},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			badToolEnv(t)
			ran := false
			root := &cobra.Command{
				Use: "gol", SilenceUsage: true, SilenceErrors: true,
				PersistentPreRunE: func(*cobra.Command, []string) error { ran = true; return nil },
			}
			root.AddCommand(NewPluginCmd(Deps{}))
			root.SetArgs(append([]string{"plugin"}, tt.args...))
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)

			err := root.Execute()

			if ran != tt.ran || (err == nil) != tt.ran {
				t.Errorf("pre-run ran = %v, error = %v, want ran %v", ran, err, tt.ran)
			}
		})
	}
}

func checkRefusedName(t *testing.T, args []string, jsonOutput bool) {
	t.Helper()
	e := newTestEnv(t)
	guardConfigDir(t)
	e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", ""))
	writeTestFile(t, filepath.Join(e.dir, "config.yaml"), "auto-update: false\n")
	checkRefused(t, e, args, jsonOutput)
}

// checkRefused runs a command that must refuse its name and change nothing.
func checkRefused(t *testing.T, e testEnv, args []string, jsonOutput bool) {
	t.Helper()
	before := treeOf(t, e.dir)

	stdout, _, err := runPlugin(t, "y\n", args...)

	var exit *cmdutil.ExitError
	if !errors.As(err, &exit) || exit.Code != cmdutil.ExitInvalidName {
		t.Errorf("error = %v, want exit %d", err, cmdutil.ExitInvalidName)
	}
	if jsonOutput {
		doc := decode[failureDoc](t, stdout)
		if doc.Error == nil || doc.Error.Code != codeInvalidName {
			t.Errorf("error document = %+v, want %s", doc.Error, codeInvalidName)
		}
	} else if stdout != "" {
		t.Errorf("stdout = %q, want none", stdout)
	}
	if !maps.Equal(before, treeOf(t, e.dir)) {
		t.Error("the config directory changed")
	}
}
