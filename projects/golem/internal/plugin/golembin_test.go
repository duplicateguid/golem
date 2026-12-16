package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the golem-resolution path: how the host tells a plugin
// where it lives, so a plugin shelling back into the CLI reaches the binary
// that invoked it rather than whatever PATH resolves to. Regression surface
// for that.

// stubExecutableResolution replaces both resolution sources for one test.
func stubExecutableResolution(t *testing.T, exe func() (string, error), look func(string) (string, error)) {
	t.Helper()

	origExe, origLook := osExecutableFn, lookPathFn
	osExecutableFn, lookPathFn = exe, look
	t.Cleanup(func() { osExecutableFn, lookPathFn = origExe, origLook })
}

// writeFakeBinary creates an executable regular file and returns its path.
func writeFakeBinary(t *testing.T, dir, name string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing fake binary: %v", err)
	}
	return path
}

// TestBuildEnvVarsExportsGolemBin is the regression test: the host must tell
// the plugin its own path. Before the fix buildEnvVars exported six variables
// and none of them was a path, so a plugin could *detect* version skew via
// GOLEM_VERSION but had no way to avoid it.
func TestBuildEnvVarsExportsGolemBin(t *testing.T) {
	dir := t.TempDir()
	binPath := writeFakeBinary(t, dir, "gol")

	stubExecutableResolution(t,
		func() (string, error) { return binPath, nil },
		func(string) (string, error) { return "", errors.New("PATH must not be consulted") },
	)

	vars := buildEnvVars(newTestPlugin(), ExecutionEnv{GolemVersion: "5.0.0"})

	got, ok := lookupEnv(vars, GolemBinEnvVar)
	if !ok {
		t.Fatalf("%s is not exported to plugins; vars = %v", GolemBinEnvVar, vars)
	}
	if got != binPath {
		t.Errorf("%s = %q, want the invoking binary %q", GolemBinEnvVar, got, binPath)
	}
}

// TestHookEnvExportsGolemBin covers the second route. Lifecycle
// hooks are run by the host through runShell, not through Execute, so a fix
// confined to buildEnvVars would leave `gol plugin install` still compiling
// plugins with the PATH binary.
func TestHookEnvExportsGolemBin(t *testing.T) {
	dir := t.TempDir()
	binPath := writeFakeBinary(t, dir, "gol")

	stubExecutableResolution(t,
		func() (string, error) { return binPath, nil },
		func(string) (string, error) { return "", errors.New("PATH must not be consulted") },
	)

	env, err := hookEnv()
	if err != nil {
		t.Fatalf("hookEnv: %v", err)
	}

	got, ok := lookupEnv(env, GolemBinEnvVar)
	if !ok {
		t.Fatalf("%s is not exported to lifecycle hooks", GolemBinEnvVar)
	}
	if got != binPath {
		t.Errorf("%s = %q, want %q", GolemBinEnvVar, got, binPath)
	}
}

// TestHookEnvPreservesInheritedEnvironment guards the change that made runShell
// set cmd.Env at all: it was nil before, which inherits the parent environment.
// Setting it explicitly must not drop that inheritance.
//
// This asserts the *effective* value of a variable rather than the absence of
// anything, because the build container sets its own variables and an absence
// assertion would pass locally and fail in CI.
func TestHookEnvPreservesInheritedEnvironment(t *testing.T) {
	t.Setenv("GOLEM_HOOK_ENV_PROBE", "inherited")

	env, err := hookEnv()
	if err != nil {
		t.Fatalf("hookEnv: %v", err)
	}

	got, ok := lookupEnv(env, "GOLEM_HOOK_ENV_PROBE")
	if !ok {
		t.Fatal("hookEnv dropped the inherited environment")
	}
	if got != "inherited" {
		t.Errorf("GOLEM_HOOK_ENV_PROBE = %q, want %q", got, "inherited")
	}
}

// TestGolemExecutablePath covers the resolution order and each documented
// caveat of os.Executable.
func TestGolemExecutablePath(t *testing.T) {
	dir := t.TempDir()
	realBin := writeFakeBinary(t, dir, "gol")
	pathBin := writeFakeBinary(t, dir, "golem-from-path")

	tests := []struct {
		name string
		exe  func() (string, error)
		look func(string) (string, error)
		want string
	}{
		{
			name: "prefers the running executable over PATH",
			exe:  func() (string, error) { return realBin, nil },
			look: func(string) (string, error) { return pathBin, nil },
			want: realBin,
		},
		{
			// Linux returns the old path with " (deleted)" appended when the
			// binary has been removed. That path does not exist, so it must
			// not be handed to a plugin as something to execute.
			name: "a deleted executable falls back to PATH",
			exe:  func() (string, error) { return realBin + " (deleted)", nil },
			look: func(string) (string, error) { return pathBin, nil },
			want: pathBin,
		},
		{
			name: "a nonexistent executable falls back to PATH",
			exe:  func() (string, error) { return filepath.Join(dir, "gone"), nil },
			look: func(string) (string, error) { return pathBin, nil },
			want: pathBin,
		},
		{
			// A directory is not something a plugin can exec.
			name: "a directory is not accepted as the executable",
			exe:  func() (string, error) { return dir, nil },
			look: func(string) (string, error) { return pathBin, nil },
			want: pathBin,
		},
		{
			name: "an os.Executable error falls back to PATH",
			exe:  func() (string, error) { return "", errors.New("unsupported") },
			look: func(string) (string, error) { return pathBin, nil },
			want: pathBin,
		},
		{
			// Better to say nothing than to invent a path.
			name: "unresolvable everywhere yields the empty string",
			exe:  func() (string, error) { return "", errors.New("unsupported") },
			look: func(string) (string, error) { return "", errors.New("not found") },
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubExecutableResolution(t, tc.exe, tc.look)
			if got := golemExecutablePath(); got != tc.want {
				t.Errorf("golemExecutablePath() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGolemExecutablePathIsAbsolute covers the argv[0]-derived caveat: a
// relative path would resolve against the *plugin's* working directory, which
// is the caller's cwd, not the host's.
func TestGolemExecutablePathIsAbsolute(t *testing.T) {
	dir := t.TempDir()
	writeFakeBinary(t, dir, "gol")

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() {
		if cErr := os.Chdir(cwd); cErr != nil {
			t.Errorf("restoring cwd: %v", cErr)
		}
	})

	stubExecutableResolution(t,
		func() (string, error) { return "gol", nil },
		func(string) (string, error) { return "", errors.New("not found") },
	)

	got := golemExecutablePath()
	if !filepath.IsAbs(got) {
		t.Fatalf("golemExecutablePath() = %q, want an absolute path", got)
	}
	if filepath.Base(got) != "gol" {
		t.Errorf("golemExecutablePath() = %q, want it to resolve to the golem binary", got)
	}
}

// TestAppendGolemBinOmitsRatherThanShadowing pins the decision not to export
// an empty GOLEM_BIN. These variables are appended to os.Environ(), so an
// empty export would shadow an inherited one — and the integration harness sets
// GOLEM_BIN precisely to pin which binary is under test.
func TestAppendGolemBinOmitsRatherThanShadowing(t *testing.T) {
	stubExecutableResolution(t,
		func() (string, error) { return "", errors.New("unsupported") },
		func(string) (string, error) { return "", errors.New("not found") },
	)

	vars := appendGolemBin([]string{"GOLEM_VERSION=5.0.0"})

	if _, ok := lookupEnv(vars, GolemBinEnvVar); ok {
		t.Errorf("%s was exported despite being unresolvable; vars = %v", GolemBinEnvVar, vars)
	}
	if len(vars) != 1 {
		t.Errorf("appendGolemBin altered the existing vars: %v", vars)
	}
}

// lookupEnv returns the value of key in a KEY=VALUE slice. The last assignment
// wins, matching how a process resolves a duplicated variable.
func lookupEnv(env []string, key string) (string, bool) {
	prefix := key + "="
	value := ""
	found := false
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			value = strings.TrimPrefix(entry, prefix)
			found = true
		}
	}
	return value, found
}
