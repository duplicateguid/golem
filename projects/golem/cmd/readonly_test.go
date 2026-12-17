package cmd

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/spf13/cobra"
)

// commandAtPath returns the command at path in the real command tree.
func commandAtPath(t *testing.T, path string) *cobra.Command {
	t.Helper()
	cmd, _, err := rootCmd.Find(strings.Fields(path))
	if err != nil || commandPath(cmd) != path {
		t.Fatalf("no command %q: found %q, err %v", path, commandPath(cmd), err)
	}
	return cmd
}

func TestIsReadOnly(t *testing.T) {
	readOnly := []string{
		"version", "preflight", "ci detect",
		"completion", "config remote list", "config remote show",
		"deploy profiles", "deploy profiles list", "plugin info", "plugin list",
		"plugin search", "plugin repo list",
		"config", "config remote", "ci", "eject", "plugin", "plugin repo",
	}
	for _, path := range readOnly {
		if !isReadOnly(commandAtPath(t, path)) {
			t.Errorf("isReadOnly(%q) = false, want true", path)
		}
	}
	writing := []string{
		"build", "build images", "config edit", "config remote add",
		"deploy", "plugin install", "plugin repo add", "plugin repo refresh", "plugin repo remove",
		"publish images", "update",
	}
	for _, path := range writing {
		if isReadOnly(commandAtPath(t, path)) {
			t.Errorf("isReadOnly(%q) = true, want false", path)
		}
	}
	complete := &cobra.Command{Use: cobra.ShellCompRequestCmd}
	(&cobra.Command{Use: "gol"}).AddCommand(complete)
	if !isReadOnly(complete) {
		t.Error("tab completion must be read-only")
	}
}

func TestIsReadOnly_Previews(t *testing.T) {
	for path, flag := range map[string]string{
		"build": "plan", "validate": "dry-run", "publish images": "plan",
	} {
		cmd := commandAtPath(t, path)
		if err := cmd.Flags().Set(flag, "true"); err != nil {
			t.Fatalf("%s --%s: %v", path, flag, err)
		}
		if !isReadOnly(cmd) {
			t.Errorf("isReadOnly(%q --%s) = false, want true", path, flag)
		}
		if err := cmd.Flags().Set(flag, "false"); err != nil {
			t.Fatal(err)
		}
		cmd.Flags().Lookup(flag).Changed = false
	}
}

// failOnUpdateCheck makes any auto-update check fail the test.
func failOnUpdateCheck(t *testing.T) {
	t.Helper()
	orig := checkAndUpdateFn
	t.Cleanup(func() { checkAndUpdateFn = orig })
	checkAndUpdateFn = func(string) (string, error) {
		t.Error("an auto-update check ran")
		return "", nil
	}
}

func TestRunAutoUpdate_SkipsReadOnlyCommands(t *testing.T) {
	failOnUpdateCheck(t)
	for _, path := range []string{"config remote list", "deploy profiles list", "preflight"} {
		runAutoUpdate(commandAtPath(t, path))
	}
}

func TestPreRun_PassthroughHelpDoesNothing(t *testing.T) {
	failOnUpdateCheck(t)
	orig := preflightRunFn
	t.Cleanup(func() { preflightRunFn = orig })
	preflightRunFn = func(preflight.Options) error {
		t.Error("the preflight ran")
		return nil
	}

	if err := rootCmd.PersistentPreRunE(commandAtPath(t, "repo-version"), []string{"--help"}); err != nil {
		t.Fatalf("PersistentPreRunE() = %v", err)
	}
}

func TestRunPreflight_MarksReadOnlyCommands(t *testing.T) {
	t.Setenv(preflight.SkipEnvVar, "")
	orig := preflightRunFn
	t.Cleanup(func() { preflightRunFn = orig })
	var got bool
	preflightRunFn = func(opts preflight.Options) error {
		got = opts.ReadOnly
		return nil
	}

	for path, want := range map[string]bool{"plugin list": true, "config edit": false} {
		if err := runPreflight(commandAtPath(t, path)); err != nil {
			t.Fatalf("runPreflight(%q) = %v", path, err)
		}
		if got != want {
			t.Errorf("runPreflight(%q) ReadOnly = %v, want %v", path, got, want)
		}
	}
}
