package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func swapGuard[T any](t *testing.T, target *T, val T) {
	t.Helper()
	old := *target
	*target = val
	t.Cleanup(func() { *target = old })
}

func TestGuardTestDir(t *testing.T) {
	tmp := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(tmp, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name      string
		dir       string
		root      string
		testing   bool
		wantPanic bool
	}{
		{name: "empty", dir: "", root: tmp, testing: true},
		{name: "not a test binary", dir: "/etc/golem", root: tmp, testing: false},
		{name: "inside temp", dir: filepath.Join(tmp, "a", "b"), root: tmp, testing: true},
		{name: "temp root itself", dir: tmp, root: tmp, testing: true},
		{name: "through a symlinked root", dir: filepath.Join(tmp, "x"), root: link, testing: true},
		{name: "outside temp", dir: "/etc/golem", root: tmp, testing: true, wantPanic: true},
		{name: "sibling with shared prefix", dir: tmp + "-other", root: tmp, testing: true, wantPanic: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapGuard(t, &testBinaryFn, func() bool { return tt.testing })
			swapGuard(t, &tempRootFn, func() string { return tt.root })
			defer func() {
				if got := recover() != nil; got != tt.wantPanic {
					t.Errorf("guardTestDir(%q) panicked = %v, want %v", tt.dir, got, tt.wantPanic)
				}
			}()
			if got := guardTestDir(tt.dir); got != tt.dir {
				t.Errorf("guardTestDir(%q) = %q", tt.dir, got)
			}
		})
	}
}

func TestGuardTestDir_RelativeUsesWorkingDir(t *testing.T) {
	t.Chdir(t.TempDir())
	if got := guardTestDir("rel/cfg"); got != "rel/cfg" {
		t.Errorf("guardTestDir = %q", got)
	}
}

// TestResolversAreGuarded proves every public resolver goes through the guard:
// with the temp root moved away, each one panics on a test binary.
func TestResolversAreGuarded(t *testing.T) {
	home := t.TempDir()
	t.Setenv(envHome, home)
	t.Setenv(envXDGConfigHome, "")
	resolvers := map[string]func(){
		"DefaultConfigDir": func() { DefaultConfigDir() },
		"UserConfigDir":    func() { UserConfigDir() },
	}
	for name, fn := range resolvers {
		t.Run(name, func(t *testing.T) {
			swapGuard(t, &tempRootFn, func() string { return filepath.Join(home, "elsewhere") })
			defer func() {
				if recover() == nil {
					t.Errorf("%s resolved outside the temp dir without panicking", name)
				}
			}()
			fn()
		})
	}
}

type fakeRunner struct {
	code int
	seen map[string]string
}

func (f *fakeRunner) Run() int {
	f.seen = map[string]string{
		envHome:          os.Getenv(envHome),
		envXDGConfigHome: os.Getenv(envXDGConfigHome),
		envXDGDataHome:   os.Getenv(envXDGDataHome),
		EnvConfigDir:     os.Getenv(EnvConfigDir),
	}
	return f.code
}

func TestRunIsolated(t *testing.T) {
	t.Setenv(envHome, "/home/someone")
	t.Setenv(EnvConfigDir, "/home/someone/cfg")
	t.Setenv(envXDGDataHome, "")
	_ = os.Unsetenv(envXDGDataHome)

	r := &fakeRunner{code: 3}
	if got := RunIsolated(r); got != 3 {
		t.Errorf("RunIsolated() = %d, want the runner's 3", got)
	}
	for k, v := range r.seen {
		if k == EnvConfigDir {
			if v != "" {
				t.Errorf("%s = %q during the run, want unset", k, v)
			}
			continue
		}
		if !insideTempRoot(v) {
			t.Errorf("%s = %q during the run, want a temp path", k, v)
		}
	}
	if os.Getenv(envHome) != "/home/someone" || os.Getenv(EnvConfigDir) != "/home/someone/cfg" {
		t.Error("environment not restored after the run")
	}
	if _, ok := os.LookupEnv(envXDGDataHome); ok {
		t.Errorf("%s left set after the run", envXDGDataHome)
	}
	if exists(filepath.Dir(r.seen[envHome])) {
		t.Error("isolated home not removed after the run")
	}
}

func TestRunIsolated_FailsWithoutTempDir(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	r := &fakeRunner{}
	if got := RunIsolated(r); got != 1 {
		t.Errorf("RunIsolated() = %d, want 1", got)
	}
	if r.seen != nil {
		t.Error("tests ran although isolation failed")
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return !errors.Is(err, os.ErrNotExist)
}
