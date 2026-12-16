package main

import (
	"strings"
	"testing"
)

func TestRenderDiagnosticsPanel(t *testing.T) {
	diag := Diagnostics{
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
		Plugins:       "alpha",
	}

	out := RenderDiagnosticsPanel(diag)

	checks := []string{
		"1.0.0",
		"go1.22.0",
		"24.0.1",
		"v3.14.0",
		"3.36.0",
		"2.50.0",
		"dev",
		"alpha",
		"Golem",
		"Docker",
		"Helm",
		"Task",
		"Cluster",
		"Plugins",
	}

	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Errorf("RenderDiagnosticsPanel() missing %q", want)
		}
	}
}

func TestRenderIssuePreview(t *testing.T) {
	out := RenderIssuePreview(ReportTypeBug, "crash on start", "it crashes immediately", "myorg/myrepo")

	checks := []string{
		"bug: crash on start",
		"bug",
		"myorg/myrepo",
		"it crashes immediately",
	}

	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Errorf("RenderIssuePreview() missing %q", want)
		}
	}
}

func TestTruncatePreview(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		maxLen int
		want   string
	}{
		{"short text", "hello", 10, "hello"},
		{"exact length", "hello", 5, "hello"},
		{"long text", "hello world", 5, "hello..."},
		{"multibyte utf8", "héllo wörld", 5, "héllo..."},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := truncatePreview(tc.input, tc.maxLen)
			if got != tc.want {
				t.Errorf("truncatePreview(%q, %d) = %q, want %q", tc.input, tc.maxLen, got, tc.want)
			}
		})
	}
}

func TestFormatGitField(t *testing.T) {
	tests := []struct {
		name string
		diag Diagnostics
		want string
	}{
		{
			"known values",
			Diagnostics{GitBranch: "main", GitCommit: "abc1234", GitDirty: "clean"},
			"main (abc1234, clean)",
		},
		{
			"unknown branch",
			Diagnostics{GitBranch: "unknown", GitCommit: "unknown", GitDirty: "unknown"},
			"unknown",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatGitField(tc.diag)
			if got != tc.want {
				t.Errorf("formatGitField() = %q, want %q", got, tc.want)
			}
		})
	}
}
