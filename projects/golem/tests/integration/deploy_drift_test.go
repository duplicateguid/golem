//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `gol deploy` checks the kube context against the active cluster: a fake
// kubectl on PATH is the seam for that comparison.

const (
	driftCluster = "drift-fixture"
	driftContext = "drift-fixture-ctx"
)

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
