package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Diagnostics holds environment and tool information for a bug report.
type Diagnostics struct {
	GolemVersion  string `json:"golem_version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	GoVersion     string `json:"go_version"`
	DockerVersion string `json:"docker_version"`
	HelmVersion   string `json:"helm_version"`
	TaskVersion   string `json:"task_version"`
	GhVersion     string `json:"gh_version"`
	ActiveCluster string `json:"active_cluster"`
	GitBranch     string `json:"git_branch"`
	GitCommit     string `json:"git_commit"`
	GitDirty      string `json:"git_dirty"`
	Plugins       string `json:"plugins"`
}

// runCommand executes a command and returns trimmed stdout.
func runCommand(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// runCommandFn abstracts runCommand so tests can stub it.
var runCommandFn = runCommand

// envLookupFn abstracts os.Getenv so tests can stub it.
var envLookupFn = os.Getenv

// CollectDiagnostics gathers environment and tool information.
func CollectDiagnostics() Diagnostics {
	d := Diagnostics{
		GolemVersion:  envOrDefault("GOLEM_VERSION", "unknown"),
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		ActiveCluster: envOrDefault("GOLEM_ACTIVE_CLUSTER", "none"),
	}

	collectToolVersions(&d)
	collectGitInfo(&d)
	d.Plugins = collectPlugins()

	return d
}

// envOrDefault returns the environment variable value or a fallback.
func envOrDefault(key, fallback string) string {
	if v := envLookupFn(key); v != "" {
		return v
	}
	return fallback
}

// collectToolVersions populates tool version fields best-effort.
func collectToolVersions(d *Diagnostics) {
	d.GoVersion = commandOrUnknown("go", "version")
	d.DockerVersion = commandOrUnknown("docker", "version", "--format", "{{.Client.Version}}")
	d.HelmVersion = commandOrUnknown("helm", "version", "--short")
	d.TaskVersion = commandOrUnknown("task", "--version")
	d.GhVersion = firstLine(commandOrUnknown("gh", "--version"))
}

// commandOrUnknown runs a command and returns its output or "unknown" on error.
func commandOrUnknown(name string, args ...string) string {
	out, err := runCommandFn(name, args...)
	if err != nil {
		return "unknown"
	}
	return out
}

// firstLine returns the first line of a string.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

const shortGitCommitLength = 8

// collectGitInfo populates git branch, commit, and dirty state.
func collectGitInfo(d *Diagnostics) {
	d.GitBranch = commandOrUnknown("git", "rev-parse", "--abbrev-ref", "HEAD")
	commit := commandOrUnknown("git", "rev-parse", "HEAD")
	if len(commit) >= shortGitCommitLength {
		commit = commit[:shortGitCommitLength]
	}
	d.GitCommit = commit

	status, err := runCommandFn("git", "status", "--porcelain")
	if err != nil {
		d.GitDirty = "unknown"
		return
	}

	if status == "" {
		d.GitDirty = "clean"
	} else {
		d.GitDirty = "dirty"
	}
}

// collectPlugins scans the plugin directory for installed plugins.
func collectPlugins() string {
	configDir := envLookupFn("GOLEM_CONFIG_DIR")
	if configDir == "" {
		return "none"
	}

	pluginDir := filepath.Join(configDir, "plugins")
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		return "none"
	}

	var names []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		manifest := filepath.Join(pluginDir, entry.Name(), "plugin.yaml")
		if _, err := os.Stat(manifest); err == nil {
			names = append(names, entry.Name())
		}
	}

	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// DiagnosticsJSON marshals Diagnostics to indented JSON.
func DiagnosticsJSON(d Diagnostics) (string, error) {
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}
