package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const startupPlugins = 20

// installDescribedPlugins installs n plugins that opted in to describe, each
// answering with one command of its own, and returns the directory.
func installDescribedPlugins(t *testing.T, n int) string {
	t.Helper()
	pluginDir, srcRoot := t.TempDir(), t.TempDir()
	stubRunShell(t, func(string, string) error { return nil })

	orig := describeRunFn
	describeRunFn = func(_, dir string, _ []string) ([]byte, error) {
		m, err := ParseManifest(filepath.Join(dir, ManifestFileName))
		if err != nil {
			return nil, err
		}
		return json.Marshal(DescribeDoc{
			Protocol: DescribeProtocol, Name: m.Name, Version: m.Version,
			Commands: []DescribedCommand{{Name: "run", Description: "Run " + m.Name, Default: true}},
		})
	}
	t.Cleanup(func() { describeRunFn = orig })

	for i := range n {
		name := fmt.Sprintf("startup%02d", i)
		src := filepath.Join(srcRoot, name)
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := validManifestYAML(name, "1.0.0", name) + "describe: true\n"
		if err := os.WriteFile(filepath.Join(src, ManifestFileName), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, name), []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
			t.Fatalf("Install %s: %v", name, err)
		}
	}
	return pluginDir
}

// TestStartup_ReadsDescribeCachesAndRunsNoPluginCode: gol's start-up (Discover
// and Register) with twenty described plugins reads their describe caches and
// never runs a plugin, however it is asked to (§9.9).
func TestStartup_ReadsDescribeCachesAndRunsNoPluginCode(t *testing.T) {
	pluginDir := installDescribedPlugins(t, startupPlugins)

	// From here on any run of plugin code, a describe call, a hook or a
	// command, fails the test.
	describeRunFn = func(binary, _ string, _ []string) ([]byte, error) {
		t.Errorf("start-up ran %s to describe it", binary)
		return nil, fmt.Errorf("must not run")
	}
	stubRunShell(t, func(_, cmd string) error {
		t.Errorf("start-up ran a hook: %s", cmd)
		return nil
	})
	stubRunCommand(t, func(name string, _ ...string) ([]byte, error) {
		t.Errorf("start-up ran %s", name)
		return nil, nil
	})

	plugins, err := Discover(pluginDir)
	if err != nil || len(plugins) != startupPlugins {
		t.Fatalf("Discover = %d plugins, %v; want %d", len(plugins), err, startupPlugins)
	}
	for _, p := range plugins {
		if p.Described == nil || len(p.Described.Commands) != 1 {
			t.Errorf("%s was not read from its describe cache: %+v", p.Manifest.Name, p.Described)
		}
	}
	root := &cobra.Command{Use: "gol"}
	Register(root, plugins, func() ExecutionEnv { return ExecutionEnv{} })
	registered := 0
	for _, c := range root.Commands() {
		if strings.HasPrefix(c.Name(), "startup") {
			registered++
		}
	}
	if registered != startupPlugins {
		t.Errorf("registered %d plugin commands, want %d", registered, startupPlugins)
	}
}
