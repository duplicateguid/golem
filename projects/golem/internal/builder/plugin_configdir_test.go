package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// TestRunPluginBuildTaskExportsEffectiveConfigDir covers this: the
// plugin Taskfile starts another golem, which only learns a --config selection
// through GOLEM_CONFIG_DIR. The effective (last) value is asserted, never
// absence, since the ambient environment may also carry the variable.
func TestRunPluginBuildTaskExportsEffectiveConfigDir(t *testing.T) {
	tests := []struct {
		name           string
		flagDir        func(t *testing.T) string
		envDir         func(t *testing.T) string
		skipValidation bool
		relative       bool
	}{
		{
			name:    "flag only",
			flagDir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-flag") },
			envDir:  func(*testing.T) string { return "" },
		},
		{
			name:    "flag outranks ambient env",
			flagDir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-flag") },
			envDir:  func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-env") },
		},
		{
			name:     "relative flag is made absolute",
			flagDir:  func(*testing.T) string { return "rel-cfg" },
			envDir:   func(*testing.T) string { return "" },
			relative: true,
		},
		{
			name:           "with skip validation",
			flagDir:        func(t *testing.T) string { return filepath.Join(t.TempDir(), "from-flag") },
			envDir:         func(*testing.T) string { return "" },
			skipValidation: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
			t.Setenv(config.EnvConfigDir, tt.envDir(t))

			workDir := t.TempDir()
			t.Chdir(workDir)
			if wd, err := os.Getwd(); err == nil {
				workDir = wd
			}
			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, "Taskfile.yml"), []byte("version: '3'\n"), 0o644); err != nil {
				t.Fatalf("setup: %v", err)
			}

			flagDir := tt.flagDir(t)
			config.SetConfigDir(flagDir)
			t.Cleanup(func() { config.SetConfigDir("") })
			want := flagDir
			if tt.relative {
				want = filepath.Join(workDir, flagDir)
			}

			fake, restore := installFakeRunner(nil)
			defer restore()
			defer stubGuard(&getwdPluginFn, func() (string, error) { return workDir, nil })()

			if err := runPluginBuildTask(projectDir, tt.skipValidation); err != nil {
				t.Fatalf("runPluginBuildTask() error = %v", err)
			}
			if len(fake.Args) != 1 {
				t.Fatalf("recorded %d invocations, want 1", len(fake.Args))
			}

			effective := ""
			prefix := config.EnvConfigDir + "="
			for _, kv := range fake.Env(0) {
				if strings.HasPrefix(kv, prefix) {
					effective = strings.TrimPrefix(kv, prefix)
				}
			}
			if effective != filepath.Clean(want) {
				t.Errorf("%s = %q, want %q", config.EnvConfigDir, effective, filepath.Clean(want))
			}
			assertSkipValidationEnv(t, fake.Env(0), tt.skipValidation)
		})
	}
}
