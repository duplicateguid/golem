//go:build integration && linux

package integration

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// `gol cluster status` is the machine-readable drift check consumers use
// instead of parsing `cluster show`. It is provided by the first-party cluster
// plugin, so these tests build that plugin and drive it through the real host
// binary: a fake kubectl on PATH is the seam for the kube-context comparison,
// and the exit code asserted is the one that reaches the shell.

const (
	driftCluster = "drift-fixture"
	driftContext = "drift-fixture-ctx"

	clusterPluginSource   = "golem-cluster"
	clusterPluginManifest = "plugin.yaml"
)

// builtPlugin is a compiled plugin, ready to be installed into a config dir.
type builtPlugin struct {
	manifest []byte
	binary   []byte
}

// buildClusterPlugin compiles the cluster plugin from the monorepo sources.
func buildClusterPlugin(t *testing.T) builtPlugin {
	t.Helper()
	src := filepath.Join(harness.RepoRoot(t), "projects", clusterPluginSource)
	bin := filepath.Join(t.TempDir(), clusterPluginSource)

	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".")
	build.Dir = src
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", clusterPluginSource, err, out)
	}

	return builtPlugin{
		manifest: readFixture(t, filepath.Join(src, clusterPluginManifest)),
		binary:   readFixture(t, bin),
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// installClusterPlugin lays the plugin out as `gol plugin install` leaves it
// under the config dir runGolemWithStubs points at.
func installClusterPlugin(t *testing.T, dir string, plugin builtPlugin) {
	t.Helper()
	root := filepath.Join(dir, ".golem", "plugins", "cluster")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatalf("create plugin dir: %v", err)
	}
	writeFile(t, filepath.Join(root, clusterPluginManifest), string(plugin.manifest))
	if err := os.WriteFile(filepath.Join(root, "bin", clusterPluginSource), plugin.binary, 0o755); err != nil {
		t.Fatalf("write plugin binary: %v", err)
	}
}

func writeDriftConfig(t *testing.T, dir string) {
	t.Helper()
	cfg := "active-cluster: " + driftCluster + "\nclusters:\n  " + driftCluster +
		":\n    registries:\n      - localhost:5000\n    kube-context: " + driftContext + "\n"
	if err := os.MkdirAll(filepath.Join(dir, ".golem"), 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	writeFile(t, filepath.Join(dir, ".golem", "config.yaml"), cfg)
}

func fakeCurrentContextKubectl(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake kubectl: %v", err)
	}
	return dir
}

func TestClusterStatusExitCodes(t *testing.T) {
	plugin := buildClusterPlugin(t)
	tests := []struct {
		name     string
		kubectl  string
		args     []string
		wantCode int
		want     []string
	}{
		{name: "aligned exits zero", kubectl: "echo " + driftContext, args: []string{"cluster", "status", "--json"},
			wantCode: 0, want: []string{`"state": "aligned"`, `"aligned": true`}},
		{name: "drifted exits non-zero with JSON on stdout", kubectl: "echo some-other-context", args: []string{"cluster", "status", "--json"},
			wantCode: 1, want: []string{`"state": "drifted"`, "gol cluster switch " + driftCluster}},
		{name: "kubectl failure fails closed", kubectl: "exit 1", args: []string{"cluster", "status", "--json"},
			wantCode: 1, want: []string{`"state": "unknown"`}},
		{name: "human output names the state", kubectl: "echo some-other-context", args: []string{"cluster", "status"},
			wantCode: 1, want: []string{"State:", "drifted"}},
		{name: "show warns about drift but still succeeds", kubectl: "echo some-other-context", args: []string{"cluster", "show"},
			wantCode: 0, want: []string{"Warning:", "gol cluster switch " + driftCluster}},
		{name: "the plugin's usage exit code reaches the shell", kubectl: "exit 1", args: []string{"cluster", "status", "--bogus"},
			wantCode: 2, want: []string{"--bogus"}},
		{name: "a mistyped subcommand fails", kubectl: "exit 1", args: []string{"cluster", "swtich", driftCluster},
			wantCode: 1, want: []string{`unknown command "swtich"`, "switch"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDriftConfig(t, dir)
			installClusterPlugin(t, dir, plugin)
			stub := fakeCurrentContextKubectl(t, tc.kubectl)

			out, code := runGolemWithStubs(t, dir, []string{stub}, tc.args...)

			assertExitCode(t, code, tc.wantCode)
			for _, s := range tc.want {
				if !strings.Contains(out, s) {
					t.Errorf("output missing %q:\n%s", s, out)
				}
			}
		})
	}
}

func TestDeployRefusesOnContextDrift(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		want     string
	}{
		{name: "images refuses", args: []string{"deploy", "images"}, wantCode: 1, want: "refusing to deploy"},
		{name: "plan never refuses", args: []string{"deploy", "--plan"}, wantCode: 0, want: "Warning:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeDriftConfig(t, dir)
			stub := fakeCurrentContextKubectl(t, "echo some-other-context")

			out, code := runGolemWithStubs(t, dir, []string{stub}, tc.args...)

			assertExitCode(t, code, tc.wantCode)
			if !strings.Contains(out, tc.want) {
				t.Errorf("output missing %q:\n%s", tc.want, out)
			}
		})
	}
}

// With no kubectl on PATH the command must still run, fail closed, and emit the
// documented `unknown` JSON. The preflight scope that keeps the tool gate from
// aborting first is asserted in cmd's preflight operations tests; the aqua gate
// cannot run without a shell on PATH, so it is bypassed here.
func TestClusterStatusWithoutKubectlReportsUnknown(t *testing.T) {
	dir := t.TempDir()
	writeDriftConfig(t, dir)
	installClusterPlugin(t, dir, buildClusterPlugin(t))

	cmd := exec.Command(golemBin, "cluster", "status", "--json")
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + dir,
		"NO_COLOR=1",
		"GOLEM_SKIP_PREFLIGHT=1",
		"GOLEM_CONFIG_DIR=" + filepath.Join(dir, ".golem"),
		"PATH=" + t.TempDir(),
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("want exit 1, got %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"state": "unknown"`) {
		t.Errorf("expected JSON unknown state on stdout, got:\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
	}
}
