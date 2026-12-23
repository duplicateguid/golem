package taskrunner

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/log"
)

// ---------- helpers ----------

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("creating stderr pipe: %v", err)
	}

	os.Stderr = w
	defer func() {
		os.Stderr = origStderr
		_ = w.Close()
		_ = r.Close()
	}()

	fn()

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatalf("reading stderr capture: %v", err)
	}
	return buf.String()
}

// ---------- IsTTY ----------

func TestIsTTY_InCI(t *testing.T) {
	// In test / CI environments, stdout is typically not a TTY.
	_ = IsTTY() // assert no panic
}

// ---------- runCmdDirect (non-TTY path) ----------

func TestRunCmdDirect(t *testing.T) {
	tests := []struct {
		name      string
		cmd       *exec.Cmd
		wantErr   bool
		errSubstr string
	}{
		{
			name: "success",
			cmd:  exec.Command("echo", "hello"),
		},
		{
			name:      "command error",
			cmd:       exec.Command("false"),
			wantErr:   true,
			errSubstr: "test-label",
		},
		{
			name:    "stderr output still succeeds",
			cmd:     exec.Command("sh", "-c", "echo warn >&2"),
			wantErr: false,
		},
		{
			name:      "invalid binary",
			cmd:       exec.Command("nonexistent-binary-12345"),
			wantErr:   true,
			errSubstr: "test-label",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := NewTaskRunner()
			err := tr.runCmdDirect("test-label", tt.cmd)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.errSubstr != "" && err != nil && !strings.Contains(err.Error(), tt.errSubstr) {
				t.Errorf("error %q should contain %q", err, tt.errSubstr)
			}
		})
	}
}

// ---------- RunCmd non-TTY path ----------

func TestRunCmd_NonTTY(t *testing.T) {
	tests := []struct {
		name      string
		cmd       *exec.Cmd
		label     string
		wantErr   bool
		errSubstr string
	}{
		{
			name:  "success",
			cmd:   exec.Command("echo", "hello from RunCmd"),
			label: "echo-test",
		},
		{
			name:      "command error",
			cmd:       exec.Command("false"),
			label:     "fail-test",
			wantErr:   true,
			errSubstr: "fail-test",
		},
		{
			name:    "stderr output succeeds",
			cmd:     exec.Command("sh", "-c", "echo diag >&2"),
			label:   "stderr-test",
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := NewTaskRunner()
			err := tr.RunCmd(tt.label, tt.cmd)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.errSubstr != "" && err != nil && !strings.Contains(err.Error(), tt.errSubstr) {
				t.Errorf("error %q should contain %q", err, tt.errSubstr)
			}
		})
	}
}

// ---------- buildTaskCmd ----------

func TestBuildTaskCmd(t *testing.T) {
	tests := []struct {
		name     string
		dir      string
		taskName string
		vars     map[string]string
		wantArgs []string // expected cmd.Args[1:] (after "task")
	}{
		{
			name:     "no vars",
			dir:      "/work",
			taskName: "build",
			vars:     nil,
			wantArgs: []string{"build"},
		},
		{
			name:     "empty map",
			dir:      "/work",
			taskName: "test",
			vars:     map[string]string{},
			wantArgs: []string{"test"},
		},
		{
			name:     "single var",
			dir:      "/app",
			taskName: "push",
			vars:     map[string]string{"REGISTRY": "ghcr.io"},
			wantArgs: []string{"push", "REGISTRY=ghcr.io"},
		},
		{
			name:     "multiple vars",
			dir:      "/app",
			taskName: "deploy",
			vars:     map[string]string{"ENV": "prod", "TAG": "v1.0"},
			wantArgs: []string{"deploy", "ENV=prod", "TAG=v1.0"},
		},
		{
			name:     "var with spaces in value",
			dir:      "/app",
			taskName: "run",
			vars:     map[string]string{"MSG": "hello world"},
			wantArgs: []string{"run", "MSG=hello world"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := buildTaskCmd(tt.dir, tt.taskName, tt.vars)

			if cmd.Dir != tt.dir {
				t.Errorf("Dir = %q, want %q", cmd.Dir, tt.dir)
			}
			if cmd.Path == "" {
				t.Fatal("Path should not be empty")
			}

			// cmd.Args[0] is the binary path; compare the rest.
			gotArgs := cmd.Args[1:]
			sort.Strings(gotArgs)
			wantSorted := make([]string, len(tt.wantArgs))
			copy(wantSorted, tt.wantArgs)
			sort.Strings(wantSorted)

			if len(gotArgs) != len(wantSorted) {
				t.Fatalf("args len = %d, want %d: got %v", len(gotArgs), len(wantSorted), gotArgs)
			}
			for i := range gotArgs {
				if gotArgs[i] != wantSorted[i] {
					t.Errorf("arg[%d] = %q, want %q", i, gotArgs[i], wantSorted[i])
				}
			}
		})
	}
}

// ---------- RunWithVars (with mocked seams) ----------

func TestRunWithVars(t *testing.T) {
	errMissing := errors.New("task not found")
	errRun := errors.New("exit status 1")

	tests := []struct {
		name      string
		dir       string
		taskName  string
		vars      map[string]string
		preflight func(string, string) error
		runCmd    func(string, *exec.Cmd) error
		wantErr   bool
		errSubstr string
		wantLabel string
	}{
		{
			name:      "happy path no vars",
			dir:       "/work",
			taskName:  "build",
			preflight: func(string, string) error { return nil },
			runCmd: func(label string, cmd *exec.Cmd) error {
				return nil
			},
		},
		{
			name:      "preflight failure",
			dir:       "/work",
			taskName:  "missing",
			preflight: func(string, string) error { return errMissing },
			runCmd:    func(string, *exec.Cmd) error { t.Fatal("should not be called"); return nil },
			wantErr:   true,
			errSubstr: "task not found",
		},
		{
			name:      "with vars passed to cmd",
			dir:       "/app",
			taskName:  "push",
			vars:      map[string]string{"REG": "ghcr.io"},
			preflight: func(string, string) error { return nil },
			runCmd: func(label string, cmd *exec.Cmd) error {
				found := false
				for _, a := range cmd.Args {
					if a == "REG=ghcr.io" {
						found = true
					}
				}
				if !found {
					t.Errorf("expected REG=ghcr.io in args, got %v", cmd.Args)
				}
				if !strings.Contains(label, "push") {
					t.Errorf("label %q should contain task name", label)
				}
				return nil
			},
		},
		{
			name:      "run error propagation",
			dir:       "/work",
			taskName:  "fail",
			preflight: func(string, string) error { return nil },
			runCmd:    func(string, *exec.Cmd) error { return errRun },
			wantErr:   true,
			errSubstr: "exit status 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := &TaskRunner{
				preflightFn: tt.preflight,
				runCmdFn:    tt.runCmd,
			}

			err := tr.RunWithVars(tt.dir, tt.taskName, tt.vars)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.errSubstr != "" && err != nil && !strings.Contains(err.Error(), tt.errSubstr) {
				t.Errorf("error %q should contain %q", err, tt.errSubstr)
			}
		})
	}
}

// ---------- Run delegates to RunWithVars ----------

func TestRun_DelegatesToRunWithVars(t *testing.T) {
	tr := &TaskRunner{
		preflightFn: func(string, string) error { return nil },
		runCmdFn: func(label string, cmd *exec.Cmd) error {
			if !strings.Contains(label, "build") {
				t.Errorf("label %q should contain task name", label)
			}
			return nil
		},
	}
	if err := tr.Run("/work", "build"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRun_PreflightFails(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tr := NewTaskRunner()
	err := tr.Run(t.TempDir(), "build")
	if err == nil {
		t.Fatal("expected preflight error")
	}
}

// ---------- NewTestTaskRunner ----------

func TestNewTestTaskRunner(t *testing.T) {
	called := false
	tr := NewTestTaskRunner(func(label string, cmd *exec.Cmd) error {
		called = true
		return nil
	})
	if err := tr.Run("/work", "build"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Error("stubFn should have been called")
	}
}

// ---------- CommandRunner interface ----------

func TestTaskRunner_SatisfiesCommandRunner(t *testing.T) {
	tr := NewTaskRunner()
	var _ CommandRunner = tr // compile-time assertion
}

// ---------- buildModel ----------

// ---------- buildModel.Update ----------

// ---------- RunCmd verbose command logging ----------

func TestRunCmd_VerboseLogging(t *testing.T) {
	// Save and restore log state.
	origLevel := log.GetLevel()
	t.Cleanup(func() {
		log.SetLevel(origLevel)
		log.Default().SetOutput(os.Stderr)
	})

	t.Run("logs command when debug level", func(t *testing.T) {
		var buf bytes.Buffer
		log.Default().SetOutput(&buf)
		log.SetLevel(log.DebugLevel)

		tr := NewTaskRunner()
		cmd := exec.Command("echo", "hello", "world")
		_ = tr.RunCmd("test-label", cmd)

		output := buf.String()
		if !strings.Contains(output, "echo hello world") {
			t.Errorf("expected log to contain 'echo hello world', got:\n%s", output)
		}
	})

	t.Run("logs command with dir", func(t *testing.T) {
		var buf bytes.Buffer
		log.Default().SetOutput(&buf)
		log.SetLevel(log.DebugLevel)

		tr := NewTaskRunner()
		cmd := exec.Command("echo", "test")
		cmd.Dir = "/tmp"
		_ = tr.RunCmd("test-label", cmd)

		output := buf.String()
		if !strings.Contains(output, "echo test") {
			t.Errorf("expected log to contain 'echo test', got:\n%s", output)
		}
		if !strings.Contains(output, "/tmp") {
			t.Errorf("expected log to contain dir '/tmp', got:\n%s", output)
		}
	})

	t.Run("no log at info level", func(t *testing.T) {
		var buf bytes.Buffer
		log.Default().SetOutput(&buf)
		log.SetLevel(log.InfoLevel)

		tr := NewTaskRunner()
		cmd := exec.Command("echo", "silent")
		_ = tr.RunCmd("test-label", cmd)

		output := buf.String()
		if strings.Contains(output, "echo silent") {
			t.Errorf("should not log command at info level, got:\n%s", output)
		}
	})
}

// ---------- ctrl+c cancellation ----------

// ---------- runCmdToSink with context cancellation ----------

// ---------- verbose mode tests ----------

func TestRelativePath(t *testing.T) {
	origRoot := repoRoot
	origOnce := repoRootOnce
	t.Cleanup(func() {
		repoRoot = origRoot
		repoRootOnce = origOnce
	})

	// Set repoRoot directly — mark Once as done so getRepoRoot() just returns repoRoot.
	repoRoot = "/home/user/project"
	repoRootOnce = new(sync.Once)
	repoRootOnce.Do(func() {}) // mark as done

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"absolute within repo", "/home/user/project/src/main.go", "./src/main.go"},
		{"absolute outside repo", "/tmp/other/file.go", "/tmp/other/file.go"},
		{"relative passthrough", "relative/path", "relative/path"},
		{"empty passthrough", "", ""},
		{"repo root itself", "/home/user/project", "./."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RelativePath(tt.input)
			if result != tt.expected {
				t.Errorf("RelativePath(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestRelativePath_NoRepoRoot(t *testing.T) {
	origRoot := repoRoot
	origOnce := repoRootOnce
	t.Cleanup(func() {
		repoRoot = origRoot
		repoRootOnce = origOnce
	})

	// When repoRoot is empty, getRepoRoot will attempt git. Set it to cwd fallback.
	repoRoot = ""
	repoRootOnce = new(sync.Once)

	// Should not panic on empty input
	result := RelativePath("")
	if result != "" {
		t.Errorf("expected empty string, got %q", result)
	}
}

func TestPrintVerboseCommand_WhenVerboseEnabled(t *testing.T) {
	origVerbose := IsVerbose()
	t.Cleanup(func() { SetVerbose(origVerbose) })

	SetVerbose(true)

	// Redirect stderr to capture output
	origStderr := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	cmd := exec.Command("helm", "upgrade", "--install", "my-chart")
	cmd.Dir = "/tmp/test-dir"
	PrintVerboseCommand(cmd)

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	output := buf.String()

	if !strings.Contains(output, "helm upgrade --install my-chart") {
		t.Errorf("expected output to contain command string, got:\n%s", output)
	}
	if !strings.Contains(output, "▶") {
		t.Errorf("expected output to contain ▶ prefix, got:\n%s", output)
	}
}

func TestPrintVerboseCommand_WhenVerboseDisabled(t *testing.T) {
	origVerbose := IsVerbose()
	t.Cleanup(func() { SetVerbose(origVerbose) })

	SetVerbose(false)

	origStderr := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w

	cmd := exec.Command("echo", "should-not-print")
	PrintVerboseCommand(cmd)

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	output := buf.String()

	if output != "" {
		t.Errorf("expected no output when verbose is disabled, got:\n%s", output)
	}
}

func TestRunCmd_VerboseBypassesTUI(t *testing.T) {
	origVerbose := IsVerbose()
	t.Cleanup(func() { SetVerbose(origVerbose) })

	SetVerbose(true)

	// RunCmd with verbose should use direct output (not TUI) even if TTY.
	// Verify it runs successfully with a simple echo command.
	cmd := exec.Command("echo", "verbose-output-test")
	err := NewTaskRunner().RunCmd("test-verbose", cmd)
	if err != nil {
		t.Fatalf("RunCmd in verbose mode failed: %v", err)
	}
}

func TestGetRepoRoot_Caching(t *testing.T) {
	origRoot := repoRoot
	origOnce := repoRootOnce
	t.Cleanup(func() {
		repoRoot = origRoot
		repoRootOnce = origOnce
	})

	gitDir := t.TempDir()
	fakeRoot := filepath.Join(gitDir, "fake-repo")
	if err := os.MkdirAll(fakeRoot, 0o755); err != nil {
		t.Fatalf("creating fake repo root: %v", err)
	}

	countFile := filepath.Join(gitDir, "git-count")
	script := "#!/bin/sh\n" +
		"count=0\n" +
		"if [ -f \"" + countFile + "\" ]; then count=$(cat \"" + countFile + "\"); fi\n" +
		"count=$((count + 1))\n" +
		"printf '%s' \"$count\" > \"" + countFile + "\"\n" +
		"printf '%s\\n' \"" + fakeRoot + "\"\n"
	gitPath := filepath.Join(gitDir, "git")
	if err := os.WriteFile(gitPath, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake git: %v", err)
	}

	repoRoot = ""
	repoRootOnce = new(sync.Once)
	t.Setenv("PATH", gitDir)

	first := getRepoRoot()
	t.Setenv("PATH", t.TempDir())
	second := getRepoRoot()

	if first != fakeRoot {
		t.Fatalf("first getRepoRoot() = %q, want %q", first, fakeRoot)
	}
	if second != fakeRoot {
		t.Fatalf("second getRepoRoot() = %q, want cached %q", second, fakeRoot)
	}

	count, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatalf("reading fake git count: %v", err)
	}
	if got := strings.TrimSpace(string(count)); got != "1" {
		t.Fatalf("git should have been executed once, got %q", got)
	}
}

func TestGetRepoRoot_Fallback(t *testing.T) {
	origRoot := repoRoot
	origOnce := repoRootOnce
	t.Cleanup(func() {
		repoRoot = origRoot
		repoRootOnce = origOnce
	})

	repoRoot = ""
	repoRootOnce = new(sync.Once)
	t.Setenv("PATH", t.TempDir())

	got := getRepoRoot()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd failed: %v", err)
	}
	if got == "" {
		t.Fatal("getRepoRoot() returned empty string")
	}
	if got != wd {
		t.Fatalf("getRepoRoot() = %q, want cwd %q", got, wd)
	}
}

func TestRelativePath_EmptyRepoRoot(t *testing.T) {
	origRoot := repoRoot
	origOnce := repoRootOnce
	t.Cleanup(func() {
		repoRoot = origRoot
		repoRootOnce = origOnce
	})

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd failed: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")

	repoRoot = ""
	repoRootOnce = new(sync.Once)
	gotDir := RelativePath(wd)
	if repoRoot == "" {
		t.Fatal("RelativePath should populate repoRoot when it is empty")
	}

	root := repoRoot
	relDir, err := filepath.Rel(root, wd)
	if err != nil {
		t.Fatalf("filepath.Rel(%q, %q): %v", root, wd, err)
	}
	if want := "./" + relDir; gotDir != want {
		t.Fatalf("RelativePath(%q) = %q, want %q", wd, gotDir, want)
	}

	insideFile := filepath.Join(wd, "runner_test.go")
	relFile, err := filepath.Rel(root, insideFile)
	if err != nil {
		t.Fatalf("filepath.Rel(%q, %q): %v", root, insideFile, err)
	}
	if got := RelativePath(insideFile); got != "./"+relFile {
		t.Fatalf("RelativePath(%q) = %q, want %q", insideFile, got, "./"+relFile)
	}

	if got := RelativePath(outside); got != outside {
		t.Fatalf("RelativePath(%q) = %q, want unchanged path", outside, got)
	}
}

func TestRunCmd_VerboseWithOutputSink(t *testing.T) {
	origVerbose := IsVerbose()
	t.Cleanup(func() { SetVerbose(origVerbose) })

	SetVerbose(true)
	var sink bytes.Buffer
	r := NewTaskRunner(WithOutputSink(&sink))

	output := captureStderr(t, func() {
		if err := r.RunCmd("echo-test", exec.Command("sh", "-c", "echo test-output")); err != nil {
			t.Fatalf("RunCmd failed: %v", err)
		}
	})

	if !strings.Contains(output, "▶ sh -c echo test-output") {
		t.Fatalf("expected verbose command output, got:\n%s", output)
	}
	if !strings.Contains(sink.String(), "test-output") {
		t.Fatalf("expected output sink to capture command output, got %q", sink.String())
	}
}

func TestPrintVerboseCommand_WithDir(t *testing.T) {
	origVerbose := IsVerbose()
	origRoot := repoRoot
	t.Cleanup(func() {
		SetVerbose(origVerbose)
		repoRoot = origRoot
	})

	SetVerbose(true)
	repoRoot = t.TempDir()
	cmd := exec.Command("echo", "hello")
	cmd.Dir = filepath.Join(repoRoot, "subdir")

	output := captureStderr(t, func() {
		PrintVerboseCommand(cmd)
	})

	if !strings.Contains(output, "  in ./subdir") {
		t.Fatalf("expected repo-relative directory in output, got:\n%s", output)
	}
}

func TestPrintVerboseCommand_EmptyArgs(t *testing.T) {
	origVerbose := IsVerbose()
	t.Cleanup(func() { SetVerbose(origVerbose) })

	SetVerbose(true)
	output := captureStderr(t, func() {
		PrintVerboseCommand(&exec.Cmd{})
	})

	if output != "" {
		t.Fatalf("expected no output for empty args, got:\n%s", output)
	}
}

func TestRedactArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "no secrets",
			args: []string{"docker", "push", "myimage:latest"},
			want: []string{"docker", "push", "myimage:latest"},
		},
		{
			name: "password flag redacted",
			args: []string{"docker", "login", "--password", "s3cret", "--username", "user"},
			want: []string{"docker", "login", "--password", "***", "--username", "user"},
		},
		{
			name: "token flag redacted",
			args: []string{"helm", "registry", "login", "--token", "abc123"},
			want: []string{"helm", "registry", "login", "--token", "***"},
		},
		{
			name: "short password flag -p redacted",
			args: []string{"docker", "login", "-p", "s3cret"},
			want: []string{"docker", "login", "-p", "***"},
		},
		{
			name: "secret flag at end without value unchanged",
			args: []string{"cmd", "--password"},
			want: []string{"cmd", "--password"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := redactArgs(tt.args)
			if len(got) != len(tt.want) {
				t.Fatalf("redactArgs(%v) length = %d, want %d", tt.args, len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("redactArgs(%v)[%d] = %q, want %q", tt.args, i, got[i], tt.want[i])
				}
			}
		})
	}
}
