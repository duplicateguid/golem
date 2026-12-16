package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestLogVersionBanner_SkippedCommands(t *testing.T) {
	for name := range skipUpdateCommands {
		t.Run(name, func(t *testing.T) {
			swapFunc(t, &verbose, true)
			swapFunc(t, &isTTYFn, func() bool { return false })

			cmd := &cobra.Command{Use: name}
			out := captureStderr(t, func() { logVersionBanner(cmd) })
			if out != "" {
				t.Errorf("expected no output for skipped command %q, got %q", name, out)
			}
		})
	}
}

func TestLogVersionBanner_SubcommandOfSkippedParent(t *testing.T) {
	tests := []struct {
		name       string
		parent     string
		child      string
		wantBanner bool
	}{
		{"config edit suppressed", "config", "edit", false},
		{"cluster plugin subcommand shown", "cluster", "add", true},
		{"plugin list suppressed", "plugin", "list", false},
		{"build go shown", "build", "go", true},
		{"deploy rollback shown", "deploy", "rollback", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &verbose, true)
			swapFunc(t, &isTTYFn, func() bool { return false })
			swapFunc(t, &Version, "1.0.0")
			swapFunc(t, &getenvFn, func(string) string { return "" })

			parent := &cobra.Command{Use: tt.parent}
			child := &cobra.Command{Use: tt.child}
			parent.AddCommand(child)

			out := captureStderr(t, func() { logVersionBanner(child) })
			hasBanner := strings.Contains(out, "Using golem version")

			if hasBanner != tt.wantBanner {
				t.Errorf("banner present=%v, want present=%v (output: %q)", hasBanner, tt.wantBanner, out)
			}
		})
	}
}

func TestLogVersionBanner(t *testing.T) {
	tests := []struct {
		name          string
		verbose       bool
		isTTY         bool
		runnerVersion string
		wantGolem     bool
		wantRunner    bool
	}{
		{
			name:          "CI (non-TTY) without verbose shows gol version",
			verbose:       false,
			isTTY:         false,
			runnerVersion: "",
			wantGolem:     true,
			wantRunner:    false,
		},
		{
			name:          "CI (non-TTY) with golem-runner env shows both versions",
			verbose:       false,
			isTTY:         false,
			runnerVersion: "4.7.5",
			wantGolem:     true,
			wantRunner:    true,
		},
		{
			name:          "TTY without verbose shows nothing",
			verbose:       false,
			isTTY:         true,
			runnerVersion: "4.7.5",
			wantGolem:     false,
			wantRunner:    false,
		},
		{
			name:          "TTY with verbose shows gol version",
			verbose:       true,
			isTTY:         true,
			runnerVersion: "",
			wantGolem:     true,
			wantRunner:    false,
		},
		{
			name:          "TTY with verbose and golem-runner env shows both versions",
			verbose:       true,
			isTTY:         true,
			runnerVersion: "4.7.5",
			wantGolem:     true,
			wantRunner:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &verbose, tt.verbose)
			swapFunc(t, &isTTYFn, func() bool { return tt.isTTY })
			swapFunc(t, &getenvFn, func(key string) string {
				if key == RunnerVersionEnv {
					return tt.runnerVersion
				}
				return ""
			})
			swapFunc(t, &Version, "1.2.3")

			cmd := &cobra.Command{Use: "build"}
			out := captureStderr(t, func() { logVersionBanner(cmd) })

			hasGolem := strings.Contains(out, "Using golem version 1.2.3")
			hasRunner := strings.Contains(out, "Using golem-runner "+tt.runnerVersion)

			if hasGolem != tt.wantGolem {
				t.Errorf("gol version line: got present=%v, want present=%v\nstderr: %q", hasGolem, tt.wantGolem, out)
			}
			if hasRunner != tt.wantRunner {
				t.Errorf("golem-runner version line: got present=%v, want present=%v\nstderr: %q", hasRunner, tt.wantRunner, out)
			}
		})
	}
}

func TestLogVersionBanner_OutputFormat(t *testing.T) {
	swapFunc(t, &verbose, false)
	swapFunc(t, &isTTYFn, func() bool { return false })
	swapFunc(t, &getenvFn, func(key string) string {
		if key == RunnerVersionEnv {
			return "4.9.9"
		}
		return ""
	})
	swapFunc(t, &Version, "4.9.9")

	cmd := &cobra.Command{Use: "build"}
	out := captureStderr(t, func() { logVersionBanner(cmd) })

	expected := "Using golem version 4.9.9\nUsing golem-runner 4.9.9\n"
	if out != expected {
		t.Errorf("unexpected output format\ngot:  %q\nwant: %q", out, expected)
	}
}
