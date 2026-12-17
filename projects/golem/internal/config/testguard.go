package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testBinaryFn reports whether the process is a `go test` binary. A variable
// so the guard's own tests can exercise both answers.
var testBinaryFn = testing.Testing

// tempRootFn returns the directory every test path must live under.
var tempRootFn = os.TempDir

// guardTestDir returns dir unchanged, but panics when the process is a test
// binary and dir lies outside the temp directory. A test that resolves the
// real config directory can read or overwrite the developer's live
// configuration. Release binaries are never affected.
func guardTestDir(dir string) string {
	if dir == "" || !testBinaryFn() || insideTempRoot(dir) {
		return dir
	}
	panic(fmt.Sprintf("gol test isolation: resolved config directory %s outside the temp dir %s; "+
		"point HOME, XDG_CONFIG_HOME or %s at t.TempDir(), or write TestMain as os.Exit(config.RunIsolated(m))",
		dir, tempRootFn(), EnvConfigDir))
}

// insideTempRoot reports whether dir is, or is below, the temp directory,
// comparing both the given and the symlink-resolved forms. A relative dir is
// taken against the working directory, as the config code would.
func insideTempRoot(dir string) bool {
	root := filepath.Clean(tempRootFn())
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for _, d := range []string{filepath.Clean(dir), resolveExisting(dir)} {
		if isWithin(d, root) || isWithin(d, resolveExisting(root)) {
			return true
		}
	}
	return false
}

// resolveExisting resolves symlinks in path's nearest existing ancestor and
// appends the remainder; when nothing resolves it returns the cleaned path.
func resolveExisting(path string) string {
	path = filepath.Clean(path)
	rest := ""
	for p := path; ; p = filepath.Dir(p) {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(resolved, rest)
		}
		if filepath.Dir(p) == p {
			return path
		}
		rest = filepath.Join(filepath.Base(p), rest)
	}
}

// isWithin reports whether path is dir or lies inside it.
func isWithin(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// envHome and envXDGDataHome are the remaining variables IsolateForTests sets.
const (
	envHome        = "HOME"
	envXDGDataHome = "XDG_DATA_HOME"
)

// IsolateForTests points HOME, XDG_CONFIG_HOME and XDG_DATA_HOME at a fresh
// temp directory and unsets GOLEM_CONFIG_DIR, so that default config
// resolution, in the test binary and in any child process that inherits its
// environment, lands in that directory. Call it from TestMain before m.Run; the
// returned function restores the previous values and removes the directory.
//
// It is not a sandbox. A directory named later through --config, SetConfigDir
// or GOLEM_CONFIG_DIR is used (guardTestDir catches only the last, and only in
// a test binary, never in a golem child), a child given its own environment
// resolves from that, and USERPROFILE, the home directory on Windows, is left
// alone.
func IsolateForTests() (restore func(), err error) {
	root, err := os.MkdirTemp("", "golem-test-home-")
	if err != nil {
		return nil, err
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		_ = os.RemoveAll(root)
		return nil, err
	}
	restoreEnv := setEnv(map[string]string{
		envHome:          home,
		envXDGConfigHome: filepath.Join(home, ".config"),
		envXDGDataHome:   filepath.Join(home, ".local", "share"),
		EnvConfigDir:     "",
	})
	return func() {
		restoreEnv()
		_ = os.RemoveAll(root)
	}, nil
}

// setEnv sets every variable in vals, unsetting those whose value is empty,
// and returns a function that restores the previous environment.
func setEnv(vals map[string]string) func() {
	type prev struct {
		val string
		ok  bool
	}
	old := map[string]prev{}
	for k, v := range vals {
		o, ok := os.LookupEnv(k)
		old[k] = prev{o, ok}
		if v == "" {
			_ = os.Unsetenv(k)
			continue
		}
		_ = os.Setenv(k, v)
	}
	return func() {
		for k, p := range old {
			if p.ok {
				_ = os.Setenv(k, p.val)
				continue
			}
			_ = os.Unsetenv(k)
		}
	}
}

// testRunner is the part of *testing.M that RunIsolated needs.
type testRunner interface{ Run() int }

// RunIsolated runs m under IsolateForTests and returns its exit code, for a
// TestMain written as os.Exit(config.RunIsolated(m)). A failure to isolate
// is reported on stderr and fails the binary without running any test.
func RunIsolated(m testRunner) int {
	restore, err := IsolateForTests()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "gol test isolation: %v\n", err)
		return 1
	}
	defer restore()
	return m.Run()
}
