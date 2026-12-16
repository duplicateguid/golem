//go:build integration && linux

package integration

import (
	"path/filepath"
	"testing"
)

// TestVersion tests the golem version command.
func TestVersion(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		wantExit       int
		outputContains []string
	}{
		{
			name:           "plain version",
			args:           []string{"version"},
			wantExit:       0,
			outputContains: nil, // just check exit code (version output varies)
		},
		{
			name:           "json version",
			args:           []string{"version", "--json"},
			wantExit:       0,
			outputContains: []string{"version", "commit", "build_date", "go_version", "os", "arch"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			out, exitCode := runGolemWithExit(t, dir, tt.args...)
			assertExitCode(t, exitCode, tt.wantExit)
			if tt.outputContains != nil {
				assertOutputContains(t, out, tt.outputContains)
			}
		})
	}
}

// TestBuildErrors tests that golem build rejects invalid repos.
func TestBuildErrors(t *testing.T) {
	tests := []struct {
		name     string
		fixture  repoFixture
		args     []string
		wantExit int
	}{
		{
			name: "build fails without taskfile",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			},
			args:     []string{"build"},
			wantExit: 1,
		},
		{
			name:     "build fails without version.yaml",
			fixture:  repoFixture{},
			args:     []string{"build"},
			wantExit: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			_, exitCode := runGolemWithExit(t, dir, tt.args...)
			assertExitCode(t, exitCode, tt.wantExit)
		})
	}
}

// TestHelpText verifies every top-level command responds to --help with exit 0.
func TestHelpText(t *testing.T) {
	commands := []string{
		"build", "deploy", "test", "validate", "publish",
		"config", "version", "update", "completion",
	}

	for _, cmd := range commands {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			_, exitCode := runGolemWithExit(t, dir, cmd, "--help")
			assertExitCode(t, exitCode, 0)
		})
	}
}

// TestFlagBehaviors tests cross-cutting CLI flags.
func TestFlagBehaviors(t *testing.T) {
	t.Run("completion bash", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out, exitCode := runGolemWithExit(t, dir, "completion", "bash")
		assertExitCode(t, exitCode, 0)
		assertOutputContains(t, out, []string{"bash", "completion"})
	})

	t.Run("completion zsh", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out, exitCode := runGolemWithExit(t, dir, "completion", "zsh")
		assertExitCode(t, exitCode, 0)
		assertOutputContains(t, out, []string{"zsh"})
	})

	t.Run("completion fish", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out, exitCode := runGolemWithExit(t, dir, "completion", "fish")
		assertExitCode(t, exitCode, 0)
		assertOutputContains(t, out, []string{"fish"})
	})

	t.Run("completion powershell", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		out, exitCode := runGolemWithExit(t, dir, "completion", "powershell")
		assertExitCode(t, exitCode, 0)
		assertOutputContains(t, out, []string{"powershell"})
	})
}

// TestBuildErrorPaths tests additional build failure scenarios.
func TestBuildErrorPaths(t *testing.T) {
	t.Run("build with no buildable dirs", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 0\nminor: 1\npatch: 0\n",
		}
		dir := fix.scaffold(t)
		// Create a taskfile so we don't fail on "missing taskfile" — we want the "nothing to build" error
		writeFile(t, filepath.Join(dir, "taskfile.yml"), "version: \"3\"\ntasks:\n  default:\n    cmds:\n      - echo hi\n")
		_, exitCode := runGolemWithExit(t, dir, "build")
		assertExitCode(t, exitCode, 1)
	})

	t.Run("build go with invalid type flag", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api"},
			files: map[string]string{
				"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
			},
		}
		dir := fix.scaffold(t)
		out, exitCode := runGolemWithExit(t, dir, "build", "go", "api", "--type=invalid")
		assertExitCode(t, exitCode, 1)
		assertOutputContains(t, out, []string{"invalid"})
	})

	t.Run("deploy without cluster config", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "deploy")
		assertExitCode(t, exitCode, 1)
	})

	t.Run("publish flags mutual exclusion", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "publish", "--registry=example.com", "--cluster=dev")
		// Should fail due to mutual exclusion of --registry and --cluster
		if exitCode == 0 {
			t.Errorf("expected non-zero exit code for --registry + --cluster conflict")
		}
	})
}
