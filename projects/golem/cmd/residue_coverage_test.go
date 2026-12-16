package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// TestToolCheckFn_DefaultNeverInstalls exercises the default tool-check seam
// against an empty PATH. Core no longer installs anything, so the
// missing tools are reported with the copy-pasteable remediation: in CI as a
// hard error, locally as a warning on a tolerated outcome. Both are
// deterministic and offline.
func TestToolCheckFn_DefaultNeverInstalls(t *testing.T) {
	tests := []struct {
		name     string
		ci       bool
		wantIs   error
		inStderr bool
	}{
		{name: "ci fails fast", ci: true, wantIs: preflight.ErrMandatoryToolsMissing},
		{name: "local warns and continues", ci: false, wantIs: preflight.ErrTolerated, inStderr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			var stderr strings.Builder
			err := toolCheckFn(tc.ci, []toolreq.Operation{toolreq.OpVersion}, &stderr)
			// Pin the reason, not just the failure: any unrelated fault would
			// also make err non-nil and leave this test green.
			if !errors.Is(err, tc.wantIs) {
				t.Fatalf("toolCheckFn = %v, want %v", err, tc.wantIs)
			}
			reported := stderr.String()
			if !tc.inStderr {
				reported = err.Error()
			}
			for _, want := range []string{"mintaka", ">=1.2.0"} {
				if !strings.Contains(reported, want) {
					t.Errorf("finding lacks %q:\n%s", want, reported)
				}
			}
			mintaka, _ := toolreq.Lookup("mintaka")
			hint := toolreq.Hint([]toolreq.Requirement{mintaka},
				toolreq.HintOptions{Platform: toolreq.CurrentPlatform(), CI: tc.ci})
			for _, line := range strings.Split(hint, "\n") {
				if !strings.Contains(reported, strings.TrimSpace(line)) {
					t.Errorf("finding lacks hint line %q:\n%s", line, reported)
				}
			}
		})
	}
}

// seedClusters installs a known cluster map in viper and restores the previous
// value afterwards, so the completion resolver has something to return. Without
// a seeded cluster both resolver arms yield an empty slice and the test could
// not tell the "clusters" case apart from the default case — it would pass
// whichever branch ran.
func seedClusters(t *testing.T, names ...string) {
	t.Helper()
	orig := viper.Get(keyClustersTest)
	entries := make(map[string]interface{}, len(names))
	for _, n := range names {
		entries[n] = map[string]interface{}{"type": "legacy"}
	}
	viper.Set(keyClustersTest, entries)
	t.Cleanup(func() { viper.Set(keyClustersTest, orig) })
}

// keyClustersTest mirrors the unexported config.keyClusters viper key. It is
// duplicated rather than exported because the completion resolver is only
// observable through viper state.
const keyClustersTest = "clusters"

// pluginWithCompletion builds a discovered plugin exposing one subcommand with
// the given completion type, registers it under a throwaway root, and returns
// the child command.
//
// A throwaway root is used rather than the package-level rootCmd so the
// registration cannot leak plugin subcommands into shared state that later
// tests in this package observe.
func pluginWithCompletion(t *testing.T, name, completionType string) *cobra.Command {
	t.Helper()
	root := &cobra.Command{Use: "root"}
	plugins := []*pluginpkg.DiscoveredPlugin{{
		Manifest: &pluginpkg.PluginManifest{
			APIVersion: "v1",
			Name:       name,
			Command:    "true",
			Subcommands: []pluginpkg.Subcommand{{
				Name:           "sub",
				Description:    "completion probe",
				CompletionType: completionType,
			}},
		},
		Dir:        t.TempDir(),
		BinaryPath: "/bin/true",
	}}
	pluginpkg.Register(root, plugins, func() pluginpkg.ExecutionEnv { return pluginpkg.ExecutionEnv{} })

	parent, _, err := root.Find([]string{name})
	if err != nil {
		t.Fatalf("finding plugin command %q: %v", name, err)
	}
	for _, c := range parent.Commands() {
		if c.Name() == "sub" {
			return c
		}
	}
	t.Fatalf("plugin %q registered no \"sub\" subcommand", name)
	return nil
}

// TestRegisterPlugins_CompletionResolver drives the completion resolver that
// registerPlugins installs into the plugin package. Both arms of its switch are
// covered: the "clusters" type resolves live cluster names, and any other type
// resolves to no candidates rather than guessing.
func TestRegisterPlugins_CompletionResolver(t *testing.T) {
	// Sandbox the plugin directory for the same reason as
	// TestRegisterPlugins_NoPanicOnEmptyDir: registerPlugins would otherwise
	// discover whatever the developer has installed.
	sandboxPluginDir(t)
	seedClusters(t, "beta", "alpha")

	// registerPlugins is what installs the resolver under test; calling it here
	// is the only way to exercise the closure declared in root.go.
	registerPlugins()

	tests := []struct {
		name           string
		completionType string
		want           []string
	}{
		{name: "clusters resolves configured cluster names", completionType: "clusters", want: []string{"alpha", "beta"}},
		{name: "unknown type resolves to no candidates", completionType: "namespaces", want: nil},
		{name: "arbitrary type resolves to no candidates", completionType: "totally-unknown", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sub := pluginWithCompletion(t, "probe-"+tt.completionType, tt.completionType)
			if sub.ValidArgsFunction == nil {
				t.Fatal("subcommand has no ValidArgsFunction; the resolver was never wired")
			}

			got, directive := sub.ValidArgsFunction(sub, nil, "")
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("directive = %v, want ShellCompDirectiveNoFileComp", directive)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("candidates = %v, want %v", got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("candidates[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// sandboxPluginDir points config at a fresh temp directory for the duration of
// the test and returns the plugin directory beneath it.
//
// configDir is process-global. Override it directly so neither a previous test's
// selection nor the platform default can expose real installed plugins.
func sandboxPluginDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(config.OverrideConfigDir(dir))

	pluginDir := filepath.Join(dir, "plugins")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}
	return pluginDir
}

// installEnvProbePlugin writes a minimal valid plugin whose executable records
// the GOLEM_* variables it was invoked with, and returns the path the recording
// is written to.
//
// The probe reads the variables through the shell rather than dumping `env`, so
// it observes the effective last-wins value. Execute layers its variables on top
// of os.Environ(), so an ambient GOLEM_* value legitimately appears alongside
// the injected one and a raw dump would show both.
func installEnvProbePlugin(t *testing.T, pluginDir, name string) string {
	t.Helper()
	dir := filepath.Join(pluginDir, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("creating plugin %q dir: %v", name, err)
	}

	out := filepath.Join(dir, "env.out")
	script := "#!/bin/sh\n{\n" +
		"  echo \"version=$GOLEM_VERSION\"\n" +
		"  echo \"config_dir=$GOLEM_CONFIG_DIR\"\n" +
		"  echo \"active_cluster=$GOLEM_ACTIVE_CLUSTER\"\n" +
		"  echo \"verbose=$GOLEM_VERBOSE\"\n" +
		"} > \"" + out + "\"\n"
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing plugin script: %v", err)
	}

	manifest := "apiVersion: golem.udit.ca/v2\n" +
		"name: " + name + "\n" +
		"version: 0.0.1\n" +
		"shortDescription: records the injected execution environment\n" +
		"command: run.sh\n" +
		"golemMajor: 1\n" +
		"examples:\n" +
		"  - golem " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("writing plugin manifest: %v", err)
	}
	return out
}

// TestRegisterPlugins_ExecutionEnv drives the ExecutionEnv closure that
// registerPlugins hands to plugin discovery. The closure is only invoked when a
// plugin actually runs, so the test installs a real (temp-dir) plugin and
// executes it, then asserts every field the closure populates arrived intact.
func TestRegisterPlugins_ExecutionEnv(t *testing.T) {
	pluginDir := sandboxPluginDir(t)
	const name = "envprobe"
	out := installEnvProbePlugin(t, pluginDir, name)

	seedClusters(t, name+"-cluster")
	origActive := viper.Get(keyActiveClusterTest)
	viper.Set(keyActiveClusterTest, name+"-cluster")
	t.Cleanup(func() { viper.Set(keyActiveClusterTest, origActive) })

	// verbose is a package-level flag binding; flip it so the assertion below
	// distinguishes a populated field from the zero value.
	swapFunc(t, &verbose, true)

	registerPlugins()

	cmd, _, err := rootCmd.Find([]string{name})
	if err != nil || cmd == nil || cmd.Name() != name {
		t.Fatalf("plugin %q was not registered on rootCmd (found %v, err %v)", name, cmd, err)
	}
	// registerPlugins mutates the shared rootCmd; undo it so later tests in this
	// package do not observe a stray plugin command.
	t.Cleanup(func() { rootCmd.RemoveCommand(cmd) })

	if runErr := cmd.RunE(cmd, nil); runErr != nil {
		t.Fatalf("running plugin %q: %v", name, runErr)
	}

	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("reading env probe output: %v", err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		k, v, found := strings.Cut(line, "=")
		if found {
			got[k] = v
		}
	}

	want := map[string]string{
		"version":        Version,
		"config_dir":     config.ConfigDir(),
		"active_cluster": name + "-cluster",
		"verbose":        strconv.FormatBool(true),
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("GOLEM env %s = %q, want %q", k, got[k], w)
		}
	}
}

// keyActiveClusterTest mirrors the unexported config.keyActiveCluster viper key.
const keyActiveClusterTest = "active-cluster"
