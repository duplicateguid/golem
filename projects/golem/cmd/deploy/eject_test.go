package deploy

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
)

// planFlagNames are the flags every previewable (sub-)command must expose. The
// inline --eject/--force/--yes flags were removed.
var planFlagNames = []string{"plan", "dry-run"}

func TestPlanFlags_RegisteredOnPreviewableCommands(t *testing.T) {
	root := newTestCmd()
	for _, sub := range []string{"", "chart", "charts", "images"} {
		t.Run("cmd="+subLabel(sub), func(t *testing.T) {
			cmd := root
			if sub != "" {
				cmd = findSubcommand(root, sub)
			}
			if cmd == nil {
				t.Fatalf("sub-command %q not found", sub)
			}
			for _, name := range planFlagNames {
				if cmd.Flags().Lookup(name) == nil {
					t.Errorf("command %q missing --%s flag", subLabel(sub), name)
				}
			}
			for _, name := range []string{"eject", "force", "yes"} {
				if cmd.Flags().Lookup(name) != nil {
					t.Errorf("command %q still registers removed flag --%s", subLabel(sub), name)
				}
			}
		})
	}
}

func TestPlanFlags_NotOnNonPreviewableSubcommands(t *testing.T) {
	root := newTestCmd()
	for _, sub := range []string{"s3-assets"} {
		t.Run("cmd="+sub, func(t *testing.T) {
			cmd := findSubcommand(root, sub)
			if cmd == nil {
				t.Fatalf("sub-command %q not found", sub)
			}
			if cmd.Flags().Lookup("plan") != nil {
				t.Errorf("non-previewable command %q should not have --plan", sub)
			}
		})
	}
}

func subLabel(sub string) string {
	if sub == "" {
		return "deploy"
	}
	return sub
}

func TestPlanActive(t *testing.T) {
	tests := []struct {
		name   string
		plan   bool
		dryRun bool
		want   bool
	}{
		{name: "neither", want: false},
		{name: "plan only", plan: true, want: true},
		{name: "dry-run only", dryRun: true, want: true},
		{name: "both", plan: true, dryRun: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer resetEjectFlags()
			deployEjectFlags.Plan = tt.plan
			deployEjectFlags.DryRun = tt.dryRun
			if got := planActive(); got != tt.want {
				t.Errorf("planActive() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPlanTitle(t *testing.T) {
	tests := []struct {
		name  string
		scope []string
		want  string
	}{
		{name: "whole pipeline", scope: nil, want: "gol deploy"},
		{name: "single scope", scope: []string{"install-charts"}, want: "gol deploy (install-charts)"},
		{name: "multi scope", scope: []string{"install-charts", "test-charts"}, want: "gol deploy (install-charts, test-charts)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := planTitle(tt.scope); got != tt.want {
				t.Errorf("planTitle(%v) = %q, want %q", tt.scope, got, tt.want)
			}
		})
	}
}

func TestTestChartsSkipReason(t *testing.T) {
	tests := []struct {
		name      string
		hasCharts bool
		runTests  bool
		want      string
	}{
		{name: "no charts", hasCharts: false, runTests: true, want: "no charts/ directory"},
		{name: "charts, tests off", hasCharts: true, runTests: false, want: "--run-helm-tests not set"},
		{name: "charts, tests on", hasCharts: true, runTests: true, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := testChartsSkipReason(tt.hasCharts, tt.runTests); got != tt.want {
				t.Errorf("testChartsSkipReason(%v,%v) = %q, want %q", tt.hasCharts, tt.runTests, got, tt.want)
			}
		})
	}
}

func TestApplyDeploySkipConditions(t *testing.T) {
	tests := []struct {
		name        string
		hasCharts   bool
		runTests    bool
		wantInstall string
		wantTest    string
	}{
		{name: "no charts", hasCharts: false, runTests: false, wantInstall: "no charts/ directory", wantTest: "no charts/ directory"},
		{name: "charts, no tests", hasCharts: true, runTests: false, wantInstall: "", wantTest: "--run-helm-tests not set"},
		{name: "charts, tests", hasCharts: true, runTests: true, wantInstall: "", wantTest: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&hasSubdirsFn, func(string) bool { return tt.hasCharts })()
			cmd, err := eject.CommandFor(deployEjectCommand, t.TempDir())
			if err != nil {
				t.Fatalf("CommandFor: %v", err)
			}
			applyDeploySkipConditions(&cmd, "irrelevant", tt.runTests)
			if got := skipReasonFor(cmd, "install-charts"); got != tt.wantInstall {
				t.Errorf("install-charts skip = %q, want %q", got, tt.wantInstall)
			}
			if got := skipReasonFor(cmd, "test-charts"); got != tt.wantTest {
				t.Errorf("test-charts skip = %q, want %q", got, tt.wantTest)
			}
		})
	}
}

func skipReasonFor(cmd eject.Command, taskName string) string {
	for _, s := range cmd.Steps {
		if s.TaskName == taskName {
			return s.SkipReason
		}
	}
	return "<not found>"
}

// withEjectEnv points osGetwd at dir, captures plan output into a buffer, and
// resets all shared plan state afterwards. It returns the buffer.
func withEjectEnv(t *testing.T, dir string) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return dir, nil }))
	var w io.Writer = buf
	t.Cleanup(stubGuard(&ejectWriter, w))
	t.Cleanup(resetEjectFlags)
	return buf
}

func writeRepoFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// Plan path: labels each step built-in vs task (with its exact task invocation),
// honours skip conditions, and executes nothing (no sibling is written).
func TestHandleEjectOrPlan_PlanLabelsSteps(t *testing.T) {
	dir := t.TempDir()
	writeRepoFile(t, dir, "taskfile.yml",
		"version: \"3\"\n\ntasks:\n  install-charts:\n    cmds:\n      - echo x\n")
	writeRepoFile(t, dir, "charts/app/Chart.yaml", "name: app\n")
	buf := withEjectEnv(t, dir)
	deployEjectFlags.Plan = true

	if err := handleEjectOrPlan(nil, false); err != nil {
		t.Fatalf("handleEjectOrPlan: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "Plan for: gol deploy") {
		t.Errorf("missing plan header:\n%s", out)
	}
	if !strings.Contains(out, "task install-charts") {
		t.Errorf("install-charts should resolve to an overriding task with its invocation:\n%s", out)
	}
	if !strings.Contains(out, "built-in") {
		t.Errorf("built-in steps should be labelled:\n%s", out)
	}
	if !strings.Contains(out, "--run-helm-tests not set") {
		t.Errorf("test-charts should be skipped for --run-helm-tests unset:\n%s", out)
	}
	// A plan must not scaffold the sibling taskfile.
	if _, statErr := os.Stat(filepath.Join(dir, "golem-deploy-tasks.yaml")); statErr == nil {
		t.Error("plan wrote golem-deploy-tasks.yaml; want no filesystem changes")
	}
}

// TestRemovedEjectFlags_ErrorCleanly asserts the inline --eject/--force/--yes
// removed flags are not silently accepted: invoking the command with any
// of them fails cleanly with an "unknown flag" error (and never runs the
// pipeline). The registration-level checks assert the flags are absent; this
// asserts the resulting behaviour on the actual command.
func TestRemovedEjectFlags_ErrorCleanly(t *testing.T) {
	for _, flag := range []string{"--eject", "--force", "--yes"} {
		t.Run(flag, func(t *testing.T) {
			cmd := newTestCmd()
			cmd.SetArgs([]string{flag})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("%s: expected an unknown-flag error, got nil", flag)
			}
			if !strings.Contains(err.Error(), "unknown flag") {
				t.Errorf("%s: error = %q, want it to mention \"unknown flag\"", flag, err.Error())
			}
		})
	}
}
