package taskrunner

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWithShowTaskOutput(t *testing.T) {
	tests := []struct {
		name string
		show bool
	}{
		{name: "enabled", show: true},
		{name: "disabled", show: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewTaskRunner(WithShowTaskOutput(tt.show))
			if r.showTaskOutput != tt.show {
				t.Errorf("showTaskOutput = %v, want %v", r.showTaskOutput, tt.show)
			}
		})
	}
}

func TestOutputSinkWriter(t *testing.T) {
	sink := &bytes.Buffer{}

	tests := []struct {
		name    string
		runner  *TaskRunner
		wantNil bool
	}{
		{name: "no sink configured", runner: NewTaskRunner(), wantNil: true},
		{name: "sink configured", runner: NewTaskRunner(WithOutputSink(sink)), wantNil: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.runner.OutputSinkWriter()
			if tt.wantNil {
				if got != nil {
					t.Fatalf("OutputSinkWriter() = %v, want nil", got)
				}
				return
			}
			if got != sink {
				t.Fatalf("OutputSinkWriter() = %v, want the configured sink", got)
			}
		})
	}
}

func TestNewTestTaskRunnerFromRun(t *testing.T) {
	tests := []struct {
		name     string
		dir      string
		task     string
		stubErr  error
		wantDir  string
		wantTask string
	}{
		{name: "dir and task are decoded", dir: "/tmp/project", task: "build", wantDir: "/tmp/project", wantTask: "build"},
		{name: "empty dir is preserved", dir: "", task: "test", wantDir: "", wantTask: "test"},
		{name: "stub error propagates", dir: "/tmp/project", task: "lint", stubErr: context.Canceled, wantDir: "/tmp/project", wantTask: "lint"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotDir, gotTask string
			calls := 0

			r := NewTestTaskRunnerFromRun(func(dir, task string) error {
				calls++
				gotDir, gotTask = dir, task
				return tt.stubErr
			})

			err := r.Run(tt.dir, tt.task)
			if calls != 1 {
				t.Fatalf("stub called %d times, want 1", calls)
			}
			if err != tt.stubErr {
				t.Errorf("Run() error = %v, want %v", err, tt.stubErr)
			}
			if gotDir != tt.wantDir {
				t.Errorf("decoded dir = %q, want %q", gotDir, tt.wantDir)
			}
			if gotTask != tt.wantTask {
				t.Errorf("decoded task = %q, want %q", gotTask, tt.wantTask)
			}
		})
	}
}

func TestNewTestTaskRunnerFromRunWithVars(t *testing.T) {
	tests := []struct {
		name     string
		dir      string
		task     string
		vars     map[string]string
		wantVars map[string]string
	}{
		{
			name:     "no vars decodes to an empty map",
			dir:      "/tmp/a",
			task:     "build",
			vars:     nil,
			wantVars: map[string]string{},
		},
		{
			name:     "single var round-trips",
			dir:      "/tmp/b",
			task:     "build",
			vars:     map[string]string{"IMAGE": "golem"},
			wantVars: map[string]string{"IMAGE": "golem"},
		},
		{
			name:     "multiple vars round-trip",
			dir:      "/tmp/c",
			task:     "deploy",
			vars:     map[string]string{"ENV": "prod", "REGION": "eu-west-1"},
			wantVars: map[string]string{"ENV": "prod", "REGION": "eu-west-1"},
		},
		{
			name:     "value containing = keeps the remainder intact",
			dir:      "/tmp/d",
			task:     "build",
			vars:     map[string]string{"ARGS": "a=b=c"},
			wantVars: map[string]string{"ARGS": "a=b=c"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotDir, gotTask string
			var gotVars map[string]string

			r := NewTestTaskRunnerFromRunWithVars(func(dir, task string, vars map[string]string) error {
				gotDir, gotTask, gotVars = dir, task, vars
				return nil
			})

			if err := r.RunWithVars(tt.dir, tt.task, tt.vars); err != nil {
				t.Fatalf("RunWithVars() error = %v", err)
			}
			if gotDir != tt.dir {
				t.Errorf("decoded dir = %q, want %q", gotDir, tt.dir)
			}
			if gotTask != tt.task {
				t.Errorf("decoded task = %q, want %q", gotTask, tt.task)
			}
			if len(gotVars) != len(tt.wantVars) {
				t.Fatalf("decoded vars = %v, want %v", gotVars, tt.wantVars)
			}
			for k, want := range tt.wantVars {
				if gotVars[k] != want {
					t.Errorf("decoded var %q = %q, want %q", k, gotVars[k], want)
				}
			}
		})
	}
}

func TestNewTestTaskRunnerFromRun_SkipsPreflight(t *testing.T) {
	// The whole point of the test constructors is that a caller can run against
	// a directory with no Taskfile at all.
	r := NewTestTaskRunnerFromRun(func(string, string) error { return nil })
	if err := r.Run(t.TempDir(), "any-task"); err != nil {
		t.Fatalf("Run() error = %v, want nil (preflight must be skipped)", err)
	}
}

func TestRelativePath_UnrelatableRoots(t *testing.T) {
	tests := []struct {
		name string
		root string
		path string
		want string
	}{
		{
			name: "empty repo root returns the path unchanged",
			root: "",
			path: "/home/user/project/main.go",
			want: "/home/user/project/main.go",
		},
		{
			name: "relative repo root cannot be related to an absolute path",
			root: "relative/root",
			path: "/home/user/project/main.go",
			want: "/home/user/project/main.go",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origRoot, origOnce := repoRoot, repoRootOnce
			t.Cleanup(func() {
				repoRoot, repoRootOnce = origRoot, origOnce
			})

			repoRoot = tt.root
			repoRootOnce = new(sync.Once)
			repoRootOnce.Do(func() {}) // mark done so getRepoRoot returns repoRoot verbatim

			if got := RelativePath(tt.path); got != tt.want {
				t.Errorf("RelativePath(%q) with root %q = %q, want %q", tt.path, tt.root, got, tt.want)
			}
		})
	}
}

func TestPrintVerboseShellCommand(t *testing.T) {
	tests := []struct {
		name       string
		verbose    bool
		cmdline    string
		wantOutput bool
	}{
		{name: "verbose with a command line prints it", verbose: true, cmdline: "curl -sSf https://example.test", wantOutput: true},
		{name: "verbose with an empty command line prints nothing", verbose: true, cmdline: "", wantOutput: false},
		{name: "non-verbose prints nothing", verbose: false, cmdline: "curl -sSf https://example.test", wantOutput: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origVerbose := IsVerbose()
			t.Cleanup(func() { SetVerbose(origVerbose) })
			SetVerbose(tt.verbose)

			out := captureStderr(t, func() { PrintVerboseShellCommand(tt.cmdline) })

			if !tt.wantOutput {
				if out != "" {
					t.Fatalf("expected no output, got %q", out)
				}
				return
			}
			if !strings.Contains(out, tt.cmdline) {
				t.Errorf("output = %q, want it to contain %q", out, tt.cmdline)
			}
			if !strings.Contains(out, "▶") {
				t.Errorf("output = %q, want it to contain the ▶ prefix", out)
			}
		})
	}
}

func TestRunCmdToSink_StartFailure(t *testing.T) {
	sink := &bytes.Buffer{}

	err := runCmdToSink("start-fail", exec.Command("/nonexistent/taskrunner/binary"), sink, context.Background())
	if err == nil {
		t.Fatal("expected an error when the binary cannot be started, got nil")
	}
	if !strings.Contains(err.Error(), "start-fail failed to start") {
		t.Errorf("error = %q, want it to name the label and the start failure", err)
	}
}

func TestInterruptOnCancel_EscalatesToKill(t *testing.T) {
	origGrace := cancelGracePeriod
	t.Cleanup(func() { cancelGracePeriod = origGrace })
	cancelGracePeriod = 100 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The shell ignores SIGINT and then execs sleep, so the disposition is
	// inherited: only SIGKILL can end this process. exec also guarantees a
	// single process, so no orphan holds the output pipe open.
	cmd := exec.Command("sh", "-c", `trap "" INT; exec sleep 30`)
	sink := &bytes.Buffer{}

	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err := runCmdToSink("kill-escalation", cmd, sink, ctx)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected an error when the process is killed, got nil")
	}
	if !strings.Contains(err.Error(), "signal: killed") {
		t.Errorf("error = %q, want it to report SIGKILL — SIGINT alone cannot stop this process", err)
	}
	if elapsed > 10*time.Second {
		t.Errorf("took %v, want the SIGKILL escalation to fire after the grace period", elapsed)
	}
}
