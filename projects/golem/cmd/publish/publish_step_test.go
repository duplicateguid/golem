package publish

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
)

// withFakePublishBinDir points PATH at a temp dir containing only the supplied
// scripts, so tests exercise the real exec-backed seams (task)
// deterministically regardless of what is installed on the host or in the CI
// build container. Each entry maps a binary name to its /bin/sh script body.
// Named distinctly from the cluster package's withFakeBinDir to avoid confusion.
func withFakePublishBinDir(t *testing.T, scripts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatalf("writing fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// saveDeps snapshots the package-level deps and restores it on cleanup.
func saveDeps(t *testing.T) {
	t.Helper()
	orig := deps
	t.Cleanup(func() { deps = orig })
}

func TestPublishStepVars(t *testing.T) {
	const (
		verboseNil = iota
		verboseFalse
		verboseTrue
	)
	tests := []struct {
		name            string
		registry        string
		cluster         string
		verbose         int
		wantRegistryArg string // "" means the key must be absent
		wantVerbose     bool
	}{
		{name: "registry only, verbose nil", registry: "reg.example.com", verbose: verboseNil, wantRegistryArg: "--registry reg.example.com"},
		{name: "registry only, verbose false", registry: "reg.example.com", verbose: verboseFalse, wantRegistryArg: "--registry reg.example.com"},
		{name: "registry only, verbose true", registry: "reg.example.com", verbose: verboseTrue, wantRegistryArg: "--registry reg.example.com", wantVerbose: true},
		{name: "cluster only, verbose nil", cluster: "dev", verbose: verboseNil, wantRegistryArg: "--cluster dev"},
		{name: "cluster only, verbose false", cluster: "dev", verbose: verboseFalse, wantRegistryArg: "--cluster dev"},
		{name: "cluster only, verbose true", cluster: "dev", verbose: verboseTrue, wantRegistryArg: "--cluster dev", wantVerbose: true},
		{name: "registry precedence over cluster", registry: "reg.example.com", cluster: "dev", verbose: verboseTrue, wantRegistryArg: "--registry reg.example.com", wantVerbose: true},
		{name: "neither flag, verbose nil", verbose: verboseNil},
		{name: "neither flag, verbose false", verbose: verboseFalse},
		{name: "neither flag, verbose true", verbose: verboseTrue, wantVerbose: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			savePublishVars(t)
			saveDeps(t)

			publishRegistry = tt.registry
			publishCluster = tt.cluster
			switch tt.verbose {
			case verboseNil:
				deps = Deps{Verbose: nil}
			case verboseFalse:
				deps = Deps{Verbose: func() bool { return false }}
			case verboseTrue:
				deps = Deps{Verbose: func() bool { return true }}
			}

			got := publishStepVars()

			gotReg, hasReg := got["REGISTRY_ARG"]
			if tt.wantRegistryArg == "" {
				if hasReg {
					t.Errorf("REGISTRY_ARG = %q, want it to be absent", gotReg)
				}
			} else if gotReg != tt.wantRegistryArg {
				t.Errorf("REGISTRY_ARG = %q, want %q", gotReg, tt.wantRegistryArg)
			}

			gotVerbose, hasVerbose := got["VERBOSE_ARG"]
			if tt.wantVerbose {
				if gotVerbose != "-v" {
					t.Errorf("VERBOSE_ARG = %q, want -v", gotVerbose)
				}
			} else if hasVerbose {
				t.Errorf("VERBOSE_ARG = %q, want it to be absent", gotVerbose)
			}
		})
	}
}

// TestRunPublishStep_TaskPath drives runPublishStep through the ejected-task
// branch: when a task named publish-images is defined, the overriding task runs
// (not the built-in), and a task failure records exit code 1 via the stubbed
// osExitFn without exiting the test binary.
func TestRunPublishStep_TaskPath(t *testing.T) {
	tests := []struct {
		name     string
		taskErr  error
		wantExit bool
	}{
		{name: "task success", taskErr: nil, wantExit: false},
		{name: "task failure records exit", taskErr: errors.New("task boom"), wantExit: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			saveEjectVars(t)
			savePublishVars(t)

			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(publishImagesTaskfile), 0o644); err != nil {
				t.Fatalf("writing taskfile: %v", err)
			}

			taskRan := false
			var gotDir, gotTask string
			runTaskFn = func(workDir, taskName string, _ map[string]string) error {
				taskRan = true
				gotDir, gotTask = workDir, taskName
				return tt.taskErr
			}
			builtinRan := false
			exitCode := -1
			osExitFn = func(c int) { exitCode = c }

			runPublishStep(dir, taskPublishImages, func() { builtinRan = true })

			if !taskRan {
				t.Fatal("expected runTaskFn to run for an ejected task")
			}
			if builtinRan {
				t.Error("built-in must not run when the task is ejected")
			}
			if gotTask != taskPublishImages {
				t.Errorf("task = %q, want %q", gotTask, taskPublishImages)
			}
			if gotDir != dir {
				t.Errorf("workDir = %q, want %q", gotDir, dir)
			}
			if tt.wantExit && exitCode != 1 {
				t.Errorf("exit code = %d, want 1", exitCode)
			}
			if !tt.wantExit && exitCode != -1 {
				t.Errorf("exit code = %d, want no exit", exitCode)
			}
		})
	}
}

// TestRunPublishStep_BuiltinPath drives runPublishStep through the default
// branch: with no matching task defined, the built-in runs and no exit occurs.
func TestRunPublishStep_BuiltinPath(t *testing.T) {
	saveFnVars(t)
	saveEjectVars(t)
	savePublishVars(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(emptyTaskfile), 0o644); err != nil {
		t.Fatalf("writing taskfile: %v", err)
	}

	taskRan := false
	runTaskFn = func(string, string, map[string]string) error {
		taskRan = true
		return nil
	}
	builtinRan := false
	exitCode := -1
	osExitFn = func(c int) { exitCode = c }

	runPublishStep(dir, taskPublishImages, func() { builtinRan = true })

	if !builtinRan {
		t.Error("built-in did not run for a non-ejected step")
	}
	if taskRan {
		t.Error("runTaskFn must not run when no task is ejected")
	}
	if exitCode != -1 {
		t.Errorf("exit code = %d, want no exit", exitCode)
	}
}

// TestRunTaskFnDefault exercises the DEFAULT runTaskFn closure (publish.go)
// against a PATH-stubbed `task` binary, covering both a clean run and a
// non-zero-exit run without relying on the real Task toolchain.
func TestRunTaskFnDefault(t *testing.T) {
	// The fake `task` answers the preflight `--list-all --json` probe with a
	// JSON blob naming the task, then the actual run branch exits per-case.
	const listBranch = `case "$1" in --list-all) echo '{"tasks":[{"name":"publish-images"}]}'; exit 0;; esac
`
	tests := []struct {
		name    string
		script  string
		wantErr bool
	}{
		{name: "task succeeds", script: listBranch + "exit 0\n", wantErr: false},
		{name: "task exits non-zero", script: listBranch + "echo boom >&2\nexit 3\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(publishImagesTaskfile), 0o644); err != nil {
				t.Fatalf("writing taskfile: %v", err)
			}
			withFakePublishBinDir(t, map[string]string{"task": tt.script})

			err := runTaskFn(dir, "publish-images", map[string]string{"REGISTRY_ARG": "--registry x"})
			if tt.wantErr && err == nil {
				t.Fatal("expected an error from runTaskFn, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("runTaskFn error = %v, want nil", err)
			}
		})
	}
}

// TestHandlePublishEject covers the two reachable outcomes of handlePublishEject:
// with no plan requested it returns false (the command body should proceed), and
// with a plan requested it renders the preview, returns true, and does not exit.
func TestHandlePublishEject(t *testing.T) {
	tests := []struct {
		name        string
		plan        bool
		wantHandled bool
	}{
		{name: "no plan proceeds", plan: false, wantHandled: false},
		{name: "plan handled", plan: true, wantHandled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			saveEjectVars(t)

			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(emptyTaskfile), 0o644); err != nil {
				t.Fatalf("writing taskfile: %v", err)
			}

			exitCalled := false
			osExitFn = func(int) { exitCalled = true }

			var f ejectcli.Flags
			f.Plan = tt.plan

			var handled bool
			_ = captureStdout(t, func() {
				handled = handlePublishEject(&f, dir, []string{taskPublishImages})
			})

			if handled != tt.wantHandled {
				t.Errorf("handled = %v, want %v", handled, tt.wantHandled)
			}
			if exitCalled {
				t.Error("osExitFn should not be called on a successful plan/no-plan path")
			}
		})
	}
}
