package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// withoutHome removes every config-directory source so DefaultConfigDir
// resolves to the empty string: the per-user home, the XDG variable and the
// GOLEM_CONFIG_DIR override.
func withoutHome(t *testing.T) {
	t.Helper()

	// Assert on the resolved directory rather than on the variables: CI sets
	// its own ambient environment, so an empty value is what matters here.
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv(EnvConfigDir, "")

	if got := DefaultConfigDir(); got != "" {
		t.Fatalf("DefaultConfigDir() = %q, want an empty string once every config-directory source is removed", got)
	}
}

// withEmptyPath points PATH at an empty directory so external binaries cannot
// be resolved, whether or not they are installed on the machine.
func withEmptyPath(t *testing.T) {
	t.Helper()

	t.Setenv("PATH", t.TempDir())
}

func TestConfigSubdirs(t *testing.T) {
	tests := []struct {
		name    string
		dir     string
		fn      func() string
		wantSub string
	}{
		{name: "PluginDir with explicit config dir", dir: "/tmp/golem-cfg", fn: PluginDir, wantSub: "plugins"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			configDir = tt.dir
			if got, want := tt.fn(), filepath.Join(tt.dir, tt.wantSub); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestConfigSubdirs_FallBackToDefault(t *testing.T) {
	tests := []struct {
		name    string
		fn      func() string
		wantSub string
	}{
		{name: "PluginDir", fn: PluginDir, wantSub: "plugins"},
		{name: "ConfigDir", fn: ConfigDir, wantSub: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			// With no explicit configDir, resolution falls through to the
			// per-user directory.
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv(EnvConfigDir, "")
			configDir = ""

			base := UserConfigDir()
			want := filepath.Join(base, tt.wantSub)
			if tt.wantSub == "" {
				want = base
			}
			if got := tt.fn(); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestConfigFilePath_NoDirectoryResolvable(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	withoutHome(t)
	configDir = ""

	if got := ConfigFilePath(); got != "" {
		t.Errorf("ConfigFilePath() = %q, want an empty string when no config directory can be resolved", got)
	}
}

func TestInitConfig_NoConfigDirectory(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	withoutHome(t)
	configDir = ""

	// InitConfig must degrade to defaults rather than panicking or writing.
	InitConfig()

	if got := ConfigFilePath(); got != "" {
		t.Errorf("ConfigFilePath() = %q, want an empty string", got)
	}
	if !AutoUpdate() {
		t.Error("AutoUpdate() = false, want the registered default to still apply")
	}
}

// seedConfigFile writes a config.yaml under a temp dir and loads it into viper,
// returning the file path.
func seedTestConfigFile(t *testing.T, content string) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("seeding config file: %v", err)
	}

	configDir = dir
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatalf("reading seeded config: %v", err)
	}
	return path
}

func TestUnmarshalFailuresAreReported(t *testing.T) {
	// A scalar where a mapping is expected cannot be decoded into the config
	// structs, which every reader must report rather than silently ignore.
	const badConfig = `
clusters:
  broken: "not-a-mapping"
remotes:
  helm:
    broken: "not-a-mapping"
  docker:
    broken: "not-a-mapping"
`

	tests := []struct {
		name    string
		call    func() error
		wantErr string
	}{
		{
			name:    "GetCluster",
			call:    func() error { _, err := GetCluster("broken"); return err },
			wantErr: `parsing cluster "broken" config`,
		},
		{
			name:    "GetHelmRemote",
			call:    func() error { _, err := GetHelmRemote("broken"); return err },
			wantErr: `parsing helm remote "broken" config`,
		},
		{
			name:    "GetDockerRemote",
			call:    func() error { _, err := GetDockerRemote("broken"); return err },
			wantErr: `parsing docker remote "broken" config`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			seedTestConfigFile(t, badConfig)

			err := tt.call()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateConfig_UndecodableCluster(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)
	seedTestConfigFile(t, "clusters:\n  broken: \"not-a-mapping\"\n")

	errs := ValidateConfig()
	if len(errs) == 0 {
		t.Fatal("ValidateConfig() returned no errors, want one for the undecodable cluster")
	}

	joined := make([]string, 0, len(errs))
	for _, err := range errs {
		joined = append(joined, err.Error())
	}
	if !strings.Contains(strings.Join(joined, "\n"), "invalid structure") {
		t.Errorf("errors = %q, want one reporting an invalid structure", joined)
	}
}

func TestWriteFailuresAreReported(t *testing.T) {
	// A config directory below a regular file cannot be written — every
	// mutating helper must surface that rather than reporting success.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		call func() error
	}{
		{name: "AddHelmRemote", call: func() error { return AddHelmRemote("new", HelmRemoteConfig{URL: "https://example.test"}) }},
		{name: "AddDockerRemote", call: func() error { return AddDockerRemote("new", DockerRemoteConfig{URL: "https://example.test"}) }},
		{
			name: "RemoveHelmRemote",
			call: func() error {
				viper.Set(keyRemotesHelm, map[string]interface{}{"gone": map[string]interface{}{"url": "u"}})
				return RemoveHelmRemote("gone")
			},
		},
		{
			name: "RemoveDockerRemote",
			call: func() error {
				viper.Set(keyRemotesDocker, map[string]interface{}{"gone": map[string]interface{}{"url": "u"}})
				return RemoveDockerRemote("gone")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			SetConfigDir(filepath.Join(blocker, "golem"))

			if err := tt.call(); err == nil {
				t.Fatal("expected an error when the config cannot be written, got nil")
			}
		})
	}
}
