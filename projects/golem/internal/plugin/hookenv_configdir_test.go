package plugin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// TestHookEnvExportsEffectiveConfigDir covers the review finding: a
// child golem started by an install/update hook must use the config directory
// the host selected. --config is read from the host's argv only, so the child
// only learns it through GOLEM_CONFIG_DIR.
//
// The effective (last) value is asserted rather than absence, since an
// ambient GOLEM_CONFIG_DIR may also be present in os.Environ().
func TestHookEnvExportsEffectiveConfigDir(t *testing.T) {
	stubExecutableResolution(t,
		func() (string, error) { return writeFakeBinary(t, t.TempDir(), "gol"), nil },
		func(string) (string, error) { return "", nil },
	)

	tests := []struct {
		name string
		// flagDir is applied with config.SetConfigDir, as --config is.
		flagDir func(t *testing.T) string
		// envDir is the host's own GOLEM_CONFIG_DIR, "" for unset.
		envDir func(t *testing.T) string
		// wantDefault expects the platform default instead of flagDir/envDir.
		wantDefault bool
		// relative expects the selection to be exported resolved against the
		// host's working directory.
		relative bool
	}{
		{
			name:     "relative flag",
			flagDir:  func(*testing.T) string { return filepath.Join(".", "cfg") },
			envDir:   func(*testing.T) string { return "" },
			relative: true,
		},
		{
			name:     "relative env",
			flagDir:  func(*testing.T) string { return "" },
			envDir:   func(*testing.T) string { return filepath.Join("rel", "cfg") },
			relative: true,
		},
		{
			name:    "flag only",
			flagDir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-flag") },
			envDir:  func(*testing.T) string { return "" },
		},
		{
			name:    "flag outranks env",
			flagDir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-flag") },
			envDir:  func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-env") },
		},
		{
			name:    "env only",
			flagDir: func(*testing.T) string { return "" },
			envDir:  func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-env") },
		},
		{
			name:        "default",
			flagDir:     func(*testing.T) string { return "" },
			envDir:      func(*testing.T) string { return "" },
			wantDefault: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			xdg := filepath.Join(home, "xdg")
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", xdg)
			// An ambient value that must lose to the effective one.
			t.Setenv(config.EnvConfigDir, "")

			cwd := t.TempDir()
			t.Chdir(cwd)
			if wd, err := os.Getwd(); err == nil {
				cwd = wd
			}

			flagDir, envDir := tt.flagDir(t), tt.envDir(t)
			if envDir != "" {
				t.Setenv(config.EnvConfigDir, envDir)
			}
			config.SetConfigDir(flagDir)
			t.Cleanup(func() { config.SetConfigDir("") })

			want := cmpFirstNonEmpty(flagDir, envDir)
			if tt.wantDefault {
				want = defaultConfigDirFor(xdg)
			}

			if tt.relative {
				want = filepath.Join(cwd, want)
			}

			env, err := hookEnv()
			if err != nil {
				t.Fatalf("hookEnv: %v", err)
			}
			got, ok := lookupEnv(env, config.EnvConfigDir)
			if !ok {
				t.Fatalf("%s is not exported to lifecycle hooks", config.EnvConfigDir)
			}
			if got != filepath.Clean(want) {
				t.Errorf("%s = %q, want %q", config.EnvConfigDir, got, filepath.Clean(want))
			}
		})
	}
}

// cmpFirstNonEmpty returns the first non-empty value, flag before env.
func cmpFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// defaultConfigDirFor is the platform default when nothing is selected.
func defaultConfigDirFor(xdg string) string {
	if runtime.GOOS == "linux" {
		return filepath.Join(xdg, "golem")
	}
	return config.DefaultConfigDir()
}

// TestHookEnvConfigDirIsLastAssignment guards the ordering: an inherited
// GOLEM_CONFIG_DIR that differs from the host's selection must be overridden,
// because the last assignment in an environment slice wins.
func TestHookEnvConfigDirIsLastAssignment(t *testing.T) {
	stubExecutableResolution(t,
		func() (string, error) { return writeFakeBinary(t, t.TempDir(), "gol"), nil },
		func(string) (string, error) { return "", nil },
	)
	root := t.TempDir()
	selected := filepath.Join(root, "selected")
	t.Setenv(config.EnvConfigDir, filepath.Join(root, "ambient"))
	config.SetConfigDir(selected)
	t.Cleanup(func() { config.SetConfigDir("") })

	env, err := hookEnv()
	if err != nil {
		t.Fatalf("hookEnv: %v", err)
	}
	got, ok := lookupEnv(env, config.EnvConfigDir)
	if !ok || got != selected {
		t.Errorf("%s = %q (set=%v), want %q", config.EnvConfigDir, got, ok, selected)
	}
}
