package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestBuildIssueTitle(t *testing.T) {
	tests := []struct {
		name       string
		reportType string
		title      string
		want       string
	}{
		{"bug", ReportTypeBug, "crash on start", "bug: crash on start"},
		{"feature", ReportTypeFeature, "add dark mode", "feat: add dark mode"},
		{"question", ReportTypeQuestion, "how to install", "question: how to install"},
		{"unknown", "other", "some title", "some title"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildIssueTitle(tc.reportType, tc.title)
			if got != tc.want {
				t.Errorf("BuildIssueTitle(%q, %q) = %q, want %q", tc.reportType, tc.title, got, tc.want)
			}
		})
	}
}

func TestIssueLabels(t *testing.T) {
	tests := []struct {
		name       string
		reportType string
		want       []string
	}{
		{"bug", ReportTypeBug, []string{"bug"}},
		{"feature", ReportTypeFeature, []string{"enhancement"}},
		{"question", ReportTypeQuestion, []string{"question"}},
		{"unknown", "other", nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := IssueLabels(tc.reportType)
			if len(got) != len(tc.want) {
				t.Fatalf("IssueLabels(%q) len = %d, want %d", tc.reportType, len(got), len(tc.want))
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("IssueLabels(%q)[%d] = %q, want %q", tc.reportType, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestBuildIssueBody(t *testing.T) {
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

	body := BuildIssueBody("it crashes", diag)

	checks := []struct {
		label string
		want  string
	}{
		{"description heading", "## Description"},
		{"description text", "it crashes"},
		{"environment heading", "## Environment"},
		{"gol version", "1.0.0"},
		{"os/arch", "linux/amd64"},
		{"go version", "go1.22.0"},
		{"docker version", "24.0.1"},
		{"helm version", "v3.14.0"},
		{"task version", "3.36.0"},
		{"gh version", "2.50.0"},
		{"active cluster", "dev"},
		{"git info", "main (abc1234, clean)"},
		{"plugins", "alpha"},
	}

	for _, c := range checks {
		if !strings.Contains(body, c.want) {
			t.Errorf("BuildIssueBody missing %s: want body to contain %q", c.label, c.want)
		}
	}
}

func TestSanitizeTableValue(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"plain text", "hello", "hello"},
		{"pipe char", "a|b", "a\\|b"},
		{"newline", "line1\nline2", "line1 line2"},
		{"carriage return", "line1\r\nline2", "line1 line2"},
		{"mixed", "a|b\nc|d", "a\\|b c\\|d"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeTableValue(tc.input)
			if got != tc.want {
				t.Errorf("sanitizeTableValue(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestCheckDuplicate_Found(t *testing.T) {
	origGh := ghCommandFn
	t.Cleanup(func() { ghCommandFn = origGh })

	ghCommandFn = func(_ ...string) (string, error) {
		return `[{"url":"https://github.com/duplicateguid/golem/issues/42"}]`, nil
	}

	exists, url, err := CheckDuplicate("duplicateguid/golem", "crash on start")
	if err != nil {
		t.Fatalf("CheckDuplicate() error = %v", err)
	}
	if !exists {
		t.Error("CheckDuplicate() exists = false, want true")
	}
	if url != "https://github.com/duplicateguid/golem/issues/42" {
		t.Errorf("CheckDuplicate() url = %q, want issue 42 URL", url)
	}
}

func TestCheckDuplicate_NotFound(t *testing.T) {
	origGh := ghCommandFn
	t.Cleanup(func() { ghCommandFn = origGh })

	ghCommandFn = func(_ ...string) (string, error) {
		return `[]`, nil
	}

	exists, url, err := CheckDuplicate("duplicateguid/golem", "new issue")
	if err != nil {
		t.Fatalf("CheckDuplicate() error = %v", err)
	}
	if exists {
		t.Error("CheckDuplicate() exists = true, want false")
	}
	if url != "" {
		t.Errorf("CheckDuplicate() url = %q, want empty", url)
	}
}

func TestCheckDuplicate_Error(t *testing.T) {
	origGh := ghCommandFn
	t.Cleanup(func() { ghCommandFn = origGh })

	ghCommandFn = func(_ ...string) (string, error) {
		return "auth required", fmt.Errorf("exit status 1")
	}

	_, _, err := CheckDuplicate("duplicateguid/golem", "anything")
	if err == nil {
		t.Fatal("CheckDuplicate() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "gh issue list") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "gh issue list")
	}
}

func TestFileIssue_Success(t *testing.T) {
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	execLookPathFn = func(_ string) (string, error) {
		return "/usr/bin/gh", nil
	}

	var calls [][]string
	ghCommandFn = func(args ...string) (string, error) {
		calls = append(calls, args)
		return "https://github.com/duplicateguid/golem/issues/99\n", nil
	}

	url, err := FileIssue("duplicateguid/golem", "bug: crash", "body text", []string{"bug"})
	if err != nil {
		t.Fatalf("FileIssue() error = %v", err)
	}
	if url != "https://github.com/duplicateguid/golem/issues/99" {
		t.Errorf("FileIssue() url = %q, want issue 99 URL", url)
	}

	// First call: issue create (no --project)
	if len(calls) < 1 {
		t.Fatal("expected at least 1 gh call")
	}
	createArgs := strings.Join(calls[0], " ")
	if strings.Contains(createArgs, "--project") {
		t.Error("issue create should not contain --project flag")
	}

	// Second call: issue edit --add-project
	if len(calls) < 2 {
		t.Fatal("expected 2 gh calls (create + add-project)")
	}
	editArgs := strings.Join(calls[1], " ")
	if !strings.Contains(editArgs, "--add-project") {
		t.Errorf("second call should contain --add-project, got %q", editArgs)
	}
	if !strings.Contains(editArgs, DefaultProject) {
		t.Errorf("second call should contain project name %q, got %q", DefaultProject, editArgs)
	}
}

func TestFileIssue_ProjectAddFailureDoesNotFail(t *testing.T) {
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	execLookPathFn = func(_ string) (string, error) {
		return "/usr/bin/gh", nil
	}

	callCount := 0
	ghCommandFn = func(args ...string) (string, error) {
		callCount++
		if callCount == 1 {
			// issue create succeeds
			return "https://github.com/duplicateguid/golem/issues/100\n", nil
		}
		// project add fails
		return "project not found", fmt.Errorf("exit status 1")
	}

	url, err := FileIssue("duplicateguid/golem", "bug: crash", "body text", nil)
	if err != nil {
		t.Fatalf("FileIssue() should succeed even when project add fails, got error = %v", err)
	}
	if url != "https://github.com/duplicateguid/golem/issues/100" {
		t.Errorf("FileIssue() url = %q, want issue 100 URL", url)
	}
}

func TestFileIssue_GhNotFound(t *testing.T) {
	origLook := execLookPathFn
	t.Cleanup(func() { execLookPathFn = origLook })

	execLookPathFn = func(_ string) (string, error) {
		return "", fmt.Errorf("not found")
	}

	_, err := FileIssue("duplicateguid/golem", "title", "body", nil)
	if err == nil {
		t.Fatal("FileIssue() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "gh CLI not found") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "gh CLI not found")
	}
}
