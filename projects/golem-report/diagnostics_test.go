package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCollectDiagnostics_Success(t *testing.T) {
	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runCommandFn = origRun
		envLookupFn = origEnv
	})

	envVars := map[string]string{
		"GOLEM_VERSION":        "1.2.3",
		"GOLEM_ACTIVE_CLUSTER": "dev-cluster",
		"GOLEM_CONFIG_DIR":     "", // no plugin dir
	}
	envLookupFn = func(key string) string { return envVars[key] }

	commands := map[string]string{
		"go version": "go1.22.0 linux/amd64",
		"docker version --format {{.Client.Version}}": "24.0.1",
		"helm version --short":                        "v3.14.0",
		"task --version":                              "3.36.0",
		"gh --version":                                "gh version 2.50.0\nhttps://github.com/cli/cli",
		"git rev-parse --abbrev-ref HEAD":             "main",
		"git rev-parse HEAD":                          "abc12345def67890abc12345def67890abc12345",
		"git status --porcelain":                      "",
	}
	runCommandFn = func(name string, args ...string) (string, error) {
		key := name + " " + strings.Join(args, " ")
		if out, ok := commands[key]; ok {
			return out, nil
		}
		return "", fmt.Errorf("unexpected command: %s", key)
	}

	d := CollectDiagnostics()

	if d.GolemVersion != "1.2.3" {
		t.Errorf("GolemVersion = %q, want %q", d.GolemVersion, "1.2.3")
	}
	if d.OS != runtime.GOOS {
		t.Errorf("OS = %q, want %q", d.OS, runtime.GOOS)
	}
	if d.Arch != runtime.GOARCH {
		t.Errorf("Arch = %q, want %q", d.Arch, runtime.GOARCH)
	}
	if d.GoVersion != "go1.22.0 linux/amd64" {
		t.Errorf("GoVersion = %q, want %q", d.GoVersion, "go1.22.0 linux/amd64")
	}
	if d.DockerVersion != "24.0.1" {
		t.Errorf("DockerVersion = %q, want %q", d.DockerVersion, "24.0.1")
	}
	if d.HelmVersion != "v3.14.0" {
		t.Errorf("HelmVersion = %q, want %q", d.HelmVersion, "v3.14.0")
	}
	if d.TaskVersion != "3.36.0" {
		t.Errorf("TaskVersion = %q, want %q", d.TaskVersion, "3.36.0")
	}
	if d.GhVersion != "gh version 2.50.0" {
		t.Errorf("GhVersion = %q, want %q", d.GhVersion, "gh version 2.50.0")
	}
	if d.ActiveCluster != "dev-cluster" {
		t.Errorf("ActiveCluster = %q, want %q", d.ActiveCluster, "dev-cluster")
	}
	if d.GitBranch != "main" {
		t.Errorf("GitBranch = %q, want %q", d.GitBranch, "main")
	}
	if d.GitCommit != "abc12345" {
		t.Errorf("GitCommit = %q, want %q", d.GitCommit, "abc12345")
	}
	if d.GitDirty != "clean" {
		t.Errorf("GitDirty = %q, want %q", d.GitDirty, "clean")
	}
}

func TestCollectGitInfo_CommitWidth(t *testing.T) {
	tests := []struct {
		name   string
		commit string
		err    error
		want   string
	}{
		{name: "full SHA-1", commit: strings.Repeat("12345678", 5), want: "12345678"},
		{name: "full SHA-256", commit: strings.Repeat("abcdef01", 8), want: "abcdef01"},
		{name: "eight characters", commit: "12345678", want: "12345678"},
		{name: "unavailable git", err: fmt.Errorf("git unavailable"), want: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origRun := runCommandFn
			t.Cleanup(func() { runCommandFn = origRun })
			runCommandFn = func(name string, args ...string) (string, error) {
				switch name + " " + strings.Join(args, " ") {
				case "git rev-parse HEAD":
					return tt.commit, tt.err
				case "git rev-parse --abbrev-ref HEAD":
					return "main", nil
				case "git status --porcelain":
					return "", nil
				default:
					t.Fatalf("unexpected command: %s %v", name, args)
					return "", fmt.Errorf("unexpected command")
				}
			}
			var d Diagnostics
			collectGitInfo(&d)
			if d.GitCommit != tt.want {
				t.Errorf("GitCommit = %q, want %q", d.GitCommit, tt.want)
			}
		})
	}
}

func TestCollectDiagnostics_ToolFailures(t *testing.T) {
	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runCommandFn = origRun
		envLookupFn = origEnv
	})

	envLookupFn = func(_ string) string { return "" }
	runCommandFn = func(_ string, _ ...string) (string, error) {
		return "", fmt.Errorf("not found")
	}

	d := CollectDiagnostics()

	unknownFields := []struct {
		name  string
		value string
	}{
		{"GoVersion", d.GoVersion},
		{"DockerVersion", d.DockerVersion},
		{"HelmVersion", d.HelmVersion},
		{"TaskVersion", d.TaskVersion},
		{"GhVersion", d.GhVersion},
		{"GitBranch", d.GitBranch},
		{"GitCommit", d.GitCommit},
		{"GitDirty", d.GitDirty},
	}

	for _, f := range unknownFields {
		if f.value != "unknown" {
			t.Errorf("%s = %q, want %q", f.name, f.value, "unknown")
		}
	}

	if d.GolemVersion != "unknown" {
		t.Errorf("GolemVersion = %q, want %q", d.GolemVersion, "unknown")
	}
	if d.ActiveCluster != "none" {
		t.Errorf("ActiveCluster = %q, want %q", d.ActiveCluster, "none")
	}
}

func TestCollectDiagnostics_GitDirty(t *testing.T) {
	tests := []struct {
		name      string
		status    string
		statusErr error
		wantDirty string
	}{
		{"clean", "", nil, "clean"},
		{"dirty", " M file.go\n", nil, "dirty"},
		{"error", "", fmt.Errorf("not a git repo"), "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origRun := runCommandFn
			origEnv := envLookupFn
			t.Cleanup(func() {
				runCommandFn = origRun
				envLookupFn = origEnv
			})

			envLookupFn = func(_ string) string { return "" }
			runCommandFn = func(name string, args ...string) (string, error) {
				key := name + " " + strings.Join(args, " ")
				if key == "git status --porcelain" {
					return tc.status, tc.statusErr
				}
				return "stub", nil
			}

			d := CollectDiagnostics()
			if d.GitDirty != tc.wantDirty {
				t.Errorf("GitDirty = %q, want %q", d.GitDirty, tc.wantDirty)
			}
		})
	}
}

func TestCollectPlugins_WithPlugins(t *testing.T) {
	origEnv := envLookupFn
	t.Cleanup(func() { envLookupFn = origEnv })

	tmpDir := t.TempDir()
	pluginDir := filepath.Join(tmpDir, "plugins")
	if err := os.MkdirAll(filepath.Join(pluginDir, "alpha"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginDir, "beta"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Directory without plugin.yaml should be ignored.
	if err := os.MkdirAll(filepath.Join(pluginDir, "gamma"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(pluginDir, "alpha", "plugin.yaml"), []byte("name: alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "beta", "plugin.yaml"), []byte("name: beta"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Regular file in plugin dir should be skipped (not a directory).
	if err := os.WriteFile(filepath.Join(pluginDir, "stray-file.txt"), []byte("noise"), 0o644); err != nil {
		t.Fatal(err)
	}

	envLookupFn = func(key string) string {
		if key == "GOLEM_CONFIG_DIR" {
			return tmpDir
		}
		return ""
	}

	result := collectPlugins()
	if !strings.Contains(result, "alpha") || !strings.Contains(result, "beta") {
		t.Errorf("collectPlugins() = %q, want it to contain alpha and beta", result)
	}
	if strings.Contains(result, "gamma") {
		t.Errorf("collectPlugins() = %q, should not contain gamma (no plugin.yaml)", result)
	}
}

func TestCollectPlugins_EmptyDir(t *testing.T) {
	origEnv := envLookupFn
	t.Cleanup(func() { envLookupFn = origEnv })

	tmpDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmpDir, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}

	envLookupFn = func(key string) string {
		if key == "GOLEM_CONFIG_DIR" {
			return tmpDir
		}
		return ""
	}

	result := collectPlugins()
	if result != "none" {
		t.Errorf("collectPlugins() = %q, want %q", result, "none")
	}
}

func TestCollectPlugins_ReadDirError(t *testing.T) {
	origEnv := envLookupFn
	t.Cleanup(func() { envLookupFn = origEnv })

	// Point to a config dir that has no "plugins" subdir at all
	envLookupFn = func(key string) string {
		if key == "GOLEM_CONFIG_DIR" {
			return "/nonexistent/path"
		}
		return ""
	}

	result := collectPlugins()
	if result != "none" {
		t.Errorf("collectPlugins() = %q, want %q", result, "none")
	}
}

func TestDiagnosticsJSON(t *testing.T) {
	d := Diagnostics{
		GolemVersion:  "1.0.0",
		OS:            "linux",
		Arch:          "amd64",
		GoVersion:     "go1.22.0",
		DockerVersion: "24.0.1",
		HelmVersion:   "v3.14.0",
		TaskVersion:   "3.36.0",
		GhVersion:     "2.50.0",
		ActiveCluster: "dev",
		GitBranch:     "main",
		GitCommit:     "abc1234",
		GitDirty:      "clean",
		Plugins:       "alpha, beta",
	}

	out, err := DiagnosticsJSON(d)
	if err != nil {
		t.Fatalf("DiagnosticsJSON() error = %v", err)
	}

	var parsed Diagnostics
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}

	if parsed.GolemVersion != d.GolemVersion {
		t.Errorf("GolemVersion = %q, want %q", parsed.GolemVersion, d.GolemVersion)
	}
	if parsed.GitBranch != d.GitBranch {
		t.Errorf("GitBranch = %q, want %q", parsed.GitBranch, d.GitBranch)
	}
	if parsed.Plugins != d.Plugins {
		t.Errorf("Plugins = %q, want %q", parsed.Plugins, d.Plugins)
	}
}

func TestFirstLine(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"single line", "hello world", "hello world"},
		{"multi-line", "first\nsecond\nthird", "first"},
		{"empty string", "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := firstLine(tc.input)
			if got != tc.want {
				t.Errorf("firstLine(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestEnvOrDefault(t *testing.T) {
	origEnv := envLookupFn
	t.Cleanup(func() { envLookupFn = origEnv })

	tests := []struct {
		name     string
		envVal   string
		fallback string
		want     string
	}{
		{"env set", "from-env", "fallback", "from-env"},
		{"env empty", "", "fallback", "fallback"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			envLookupFn = func(_ string) string { return tc.envVal }
			got := envOrDefault("ANY_KEY", tc.fallback)
			if got != tc.want {
				t.Errorf("envOrDefault() = %q, want %q", got, tc.want)
			}
		})
	}
}
