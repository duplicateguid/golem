//go:build integration && linux

package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const pluginInstallTimeout = 10 * time.Minute

// runGolemPlugin runs the real binary with an explicit config dir and an
// unbounded-enough deadline: installing a Go plugin compiles it.
func runGolemPlugin(t *testing.T, home, cfg string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), pluginInstallTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin, args...)
	cmd.Dir = home
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+home,
		"GOLEM_SKIP_PREFLIGHT=1",
		// Plugin commands are registered before flags are parsed, so --config
		// alone does not make an installed plugin dispatchable.
		"GOLEM_CONFIG_DIR="+cfg,
		"SKIP_VALIDATION_ARG=--skip-validation",
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestGoPluginsInstallFromLocalPath is the regression test for this: the
// `build` hook runs in the copied plugin directory, so it must not depend on
// the monorepo layout.
func TestGoPluginsInstallFromLocalPath(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is required to build Go plugins")
	}
	if _, err := exec.LookPath("task"); err != nil {
		t.Skip("task is required to run the plugin build hook")
	}

	cases := []struct {
		name   string
		source string
		// help is false for a TUI-only plugin, which has no non-interactive
		// --help and exits without a TTY; it is checked for its binary instead.
		help bool
	}{
		{name: "cluster", source: "golem-cluster", help: true},
		{name: "plugin-manager", source: "golem-plugin-manager"},
		{name: "report", source: "golem-report", help: true},
		{name: "update-branches", source: "golem-update-branches", help: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src, err := filepath.Abs(filepath.Join("..", "..", "..", tc.source))
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			cfg := filepath.Join(home, "config")
			// The build hook versions the plugin it builds, which needs the
			// semver plugin in the config dir being installed into.
			ensureSemverStub(t, cfg)

			if out, err := runGolemPlugin(t, home, cfg, "plugin", "install", src, "--config", cfg); err != nil {
				t.Fatalf("install from %s failed: %v\n%s", src, err, out)
			}

			list, err := runGolemPlugin(t, home, cfg, "plugin", "list", "--config", cfg)
			if err != nil {
				t.Fatalf("plugin list failed: %v\n%s", err, list)
			}
			if !strings.Contains(list, tc.name) || strings.Contains(list, "disabled") {
				t.Fatalf("plugin %q not listed as enabled:\n%s", tc.name, list)
			}

			// The one installed version in the versioned plugin store.
			// The describe cache (<version>.describe.json) sits beside the
			// version directory, so only directories count as versions.
			versions := versionDirs(t, filepath.Join(cfg, "plugin-store", tc.name))
			if len(versions) != 1 {
				t.Fatalf("installed versions of %s = %v, want one", tc.name, versions)
			}
			assertDescribed(t, cfg, tc.name, versions[0])
			bin := filepath.Join(versions[0], "bin", tc.source)
			if !tc.help {
				if info, err := os.Stat(bin); err != nil || info.Mode()&0o111 == 0 {
					t.Fatalf("built command %s missing or not executable: %v", bin, err)
				}
			}
			assertNotGroupOrOtherWritable(t, filepath.Dir(bin), bin)
			if !tc.help {
				return
			}
			out, err := runGolemPlugin(t, home, cfg, tc.name, "--help")
			if err != nil {
				t.Fatalf("%s --help failed: %v\n%s", tc.name, err, out)
			}
		})
	}
}

// assertDescribed checks that the plugin described itself when it was
// installed: its describe cache sits beside the version directory, and the
// state file says the version described ok (§9.2).
func assertDescribed(t *testing.T, cfg, name, versionDir string) {
	t.Helper()
	cache := versionDir + store.DescribeSuffix
	if info, err := os.Stat(cache); err != nil || !info.Mode().IsRegular() {
		t.Errorf("%s has no describe cache at %s: %v", name, cache, err)
	}
	raw, err := os.ReadFile(filepath.Join(cfg, "plugin-store", store.StateFileName))
	if err != nil {
		t.Fatal(err)
	}
	var st store.State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("state file: %v", err)
	}
	version := filepath.Base(versionDir)
	p := st.Plugin(name)
	if p == nil || p.Versions[version] == nil {
		t.Fatalf("state has no %s %s:\n%s", name, version, raw)
	}
	if got := p.Versions[version].Describe; got != store.DescribeOK {
		t.Errorf("%s %s describe status = %q, want %q", name, version, got, store.DescribeOK)
	}
}

// versionDirs returns the version directories in a plugin's store directory,
// leaving out the files kept beside them.
func versionDirs(t *testing.T, pluginDir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(pluginDir, "[0-9]*"))
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, m := range matches {
		if info, statErr := os.Stat(m); statErr == nil && info.IsDir() {
			dirs = append(dirs, m)
		}
	}
	return dirs
}

// assertNotGroupOrOtherWritable fails when any path can be replaced by another
// local user: a plugin binary in a shared config dir runs as its owner.
func assertNotGroupOrOtherWritable(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o022 != 0 {
			t.Errorf("%s mode = %v, want no group/other write", path, info.Mode().Perm())
		}
	}
}
