package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"
)

// resetViper clears all viper state between tests.
func resetViper() {
	viper.Reset()
	configDir = ""
	configDirExplicit = false
	generatedCompletionFile = ""
	loadedConfigDir = ""
	invocationOverrides = map[string]any{}
}

func TestInitConfig_CreatesConfigFile(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	path := filepath.Join(configDir, "config.yaml")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatalf("expected config file at %s, but it does not exist", path)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("could not read config file: %v", err)
	}
	if got := string(data); got == "" {
		t.Fatal("config file is empty")
	}
	t.Logf("config file contents:\n%s", data)
}

func TestDefaultConfigDir(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	env := t.TempDir()
	linux := runtime.GOOS == "linux"
	homeXDG := filepath.Join(home, ".config", "golem")
	dotDir := filepath.Join(home, userConfigDirName)

	tests := []struct {
		name string
		env  string
		xdg  string
		want string
	}{
		{name: "env wins over XDG", env: env, xdg: xdg, want: env},
		{name: "env is normalised", env: env + "/", want: env},
		{name: "absolute XDG", xdg: xdg, want: pick(linux, filepath.Join(xdg, "golem"), dotDir)},
		{name: "XDG unset", want: pick(linux, homeXDG, dotDir)},
		{name: "relative XDG ignored", xdg: "rel/cfg", want: pick(linux, homeXDG, dotDir)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv(EnvConfigDir, tt.env)
			t.Setenv("XDG_CONFIG_HOME", tt.xdg)
			if got := DefaultConfigDir(); got != tt.want {
				t.Errorf("DefaultConfigDir() = %q, want %q", got, tt.want)
			}
		})
	}
}

// pick returns a when cond holds, else b.
func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func TestDefaultConfigDir_NeverSelectsSystemDir(t *testing.T) {
	sysDir := t.TempDir()
	defer OverrideSystemConfigDir(sysDir)()
	t.Setenv(EnvConfigDir, "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(envXDGConfigHome, "")
	got := DefaultConfigDir()
	if got == sysDir {
		t.Errorf("DefaultConfigDir() = %q, must not select the system dir", got)
	}
	if runtime.GOOS == "linux" {
		if want := filepath.Join(home, ".config", "golem"); got != want {
			t.Errorf("DefaultConfigDir() = %q, want %q", got, want)
		}
	}
}

func TestEnsureConfigDir_FallbackOnlyOnLinux(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; permission-based fallback is not observable")
	}
	tests := []struct {
		goos         string
		wantFallback bool
	}{
		{"linux", true},
		{"darwin", false},
		{"windows", false},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			resetViper()
			orig := goosFn
			goosFn = func() string { return tt.goos }
			t.Cleanup(func() { goosFn = orig })

			parent := t.TempDir()
			if err := os.Chmod(parent, 0500); err != nil {
				t.Fatalf("chmod: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv(EnvConfigDir, "")
			configDirExplicit = false
			configDir = filepath.Join(parent, "golem")

			err := ensureConfigDir()
			if tt.wantFallback {
				if err != nil {
					t.Fatalf("ensureConfigDir() error = %v, want fallback", err)
				}
				return
			}
			if err == nil {
				t.Fatal("ensureConfigDir() = nil, want hinted error off Linux")
			}
			if !strings.Contains(err.Error(), "--config") {
				t.Errorf("error %q should carry the hint", err)
			}
		})
	}
}

func TestEnsureConfigDir_FallsBackFromUnwritableXDG(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; permission-based fallback is not observable")
	}
	resetViper()

	parent := t.TempDir()
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(EnvConfigDir, "")
	configDirExplicit = false

	configDir = filepath.Join(parent, "golem")
	if err := ensureConfigDir(); err != nil {
		t.Fatalf("ensureConfigDir() error = %v, want fallback to succeed", err)
	}

	want := filepath.Join(home, ".config", "golem")
	if configDir != want {
		t.Errorf("configDir = %q, want %q", configDir, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("expected fallback directory to be created: %v", err)
	}
}

func TestEnsureConfigDir_FailsWhenFallbackUnwritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; permission-based failure is not observable")
	}
	resetViper()

	home := t.TempDir()
	if err := os.Chmod(home, 0500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(home, 0700) })
	t.Setenv("HOME", home)
	t.Setenv(EnvConfigDir, "")
	configDirExplicit = false

	configDir = filepath.Join(home, "xdg", "golem")
	err := ensureConfigDir()
	if err == nil {
		t.Fatal("ensureConfigDir() = nil, want error")
	}
	for _, s := range []string{"--config", EnvConfigDir} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q should mention %q", err, s)
		}
	}
}

func TestEnsureConfigDir_ExplicitDirIsNotRedirected(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; permission-based failure is not observable")
	}

	tests := []struct {
		name string
		// asSystemDir points systemConfigDir at the explicitly requested
		// path, reproducing `--config /etc/golem`.
		asSystemDir bool
	}{
		{name: "path differs from the system dir"},
		{name: "path equals the system dir", asSystemDir: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()

			parent := t.TempDir()
			explicit := filepath.Join(parent, "explicit")
			if tt.asSystemDir {
				defer OverrideSystemConfigDir(explicit)()
			} else {
				defer OverrideSystemConfigDir(filepath.Join(t.TempDir(), "golem"))()
			}

			if err := os.Chmod(parent, 0500); err != nil {
				t.Fatalf("chmod: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0700) })

			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv(EnvConfigDir, "")

			// Simulate the --config flag, which is what makes the choice
			// explicit — the path value itself must not matter.
			SetConfigDir(explicit)

			if err := ensureConfigDir(); err == nil {
				t.Fatal("ensureConfigDir() = nil, want error for an explicitly requested directory")
			}
			if configDir != explicit {
				t.Errorf("configDir = %q, want it left at the explicit value %q", configDir, explicit)
			}
		})
	}
}

func TestEnsureConfigDir_EnvSelectedDirIsNotRedirected(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; permission-based failure is not observable")
	}
	resetViper()

	parent := t.TempDir()
	explicit := filepath.Join(parent, "golem")
	defer OverrideSystemConfigDir(explicit)()
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })

	t.Setenv("HOME", t.TempDir())
	t.Setenv(EnvConfigDir, explicit)

	configDir = explicit
	if err := ensureConfigDir(); err == nil {
		t.Fatal("ensureConfigDir() = nil, want error for a GOLEM_CONFIG_DIR-selected directory")
	}
	if configDir != explicit {
		t.Errorf("configDir = %q, want it left at %q", configDir, explicit)
	}
}

func TestSetConfigDir(t *testing.T) {
	defer OverrideConfigDir(configDir)()
	explicit := configDirExplicit
	defer func() { configDirExplicit = explicit }()

	SetConfigDir("  /tmp/some-dir  ")
	if got := ConfigDir(); got != "/tmp/some-dir" {
		t.Errorf("ConfigDir() = %q, want %q (value should be trimmed)", got, "/tmp/some-dir")
	}
	if !ConfigDirExplicitlySet() {
		t.Error("ConfigDirExplicitlySet() = false, want true after SetConfigDir")
	}
}

func TestConfigDirExplicitlySet(t *testing.T) {
	tests := []struct {
		name string
		set  string
		env  string
		want bool
	}{
		{name: "auto-selected", want: false},
		{name: "flag", set: "/opt/x", want: true},
		{name: "env", env: "/opt/y", want: true},
		{name: "blank flag value", set: "   ", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer OverrideConfigDir(configDir)()
			explicit := configDirExplicit
			defer func() { configDirExplicit = explicit }()
			configDirExplicit = false
			t.Setenv(EnvConfigDir, tt.env)

			if tt.set != "" {
				SetConfigDir(tt.set)
			}
			if got := ConfigDirExplicitlySet(); got != tt.want {
				t.Errorf("ConfigDirExplicitlySet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConfigDirMode(t *testing.T) {
	sysDir := filepath.Join(t.TempDir(), "golem")
	defer OverrideSystemConfigDir(sysDir)()

	tests := []struct {
		name string
		dir  string
		want os.FileMode
	}{
		{name: "shared system dir stays group/world readable", dir: sysDir, want: 0755},
		{name: "per-user dir is owner-only", dir: filepath.Join(t.TempDir(), ".golem"), want: 0700},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := configDirMode(tt.dir); got != tt.want {
				t.Errorf("configDirMode(%q) = %o, want %o", tt.dir, got, tt.want)
			}
		})
	}
}

func TestEnsureConfigDir_CreatesUserDirOwnerOnly(t *testing.T) {
	resetViper()
	defer OverrideSystemConfigDir(filepath.Join(t.TempDir(), "golem"))()

	dir := filepath.Join(t.TempDir(), ".golem")
	configDir = dir
	if err := ensureConfigDir(); err != nil {
		t.Fatalf("ensureConfigDir() error = %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0700 {
		t.Errorf("per-user config dir mode = %o, want 0700", got)
	}
}

func TestSecureConfigFile(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		want     os.FileMode
	}{
		{
			name:     "cluster password tightens permissions",
			contents: "clusters:\n  orion:\n    password: hunter2\n",
			want:     0600,
		},
		{
			name:     "s3 secret key tightens permissions",
			contents: "clusters:\n  orion:\n    s3:\n      secret-key: abc\n",
			want:     0600,
		},
		{
			name:     "secret-less config keeps shared readability",
			contents: "clusters:\n  orion:\n    kube-context: orion-admin\n",
			want:     0644,
		},
		{
			name:     "secret nested below a cluster is still detected",
			contents: "clusters:\n  orion:\n    registry:\n      auth:\n        password: hunter2\n",
			want:     0600,
		},
		{
			name:     "unknown future secret field fails closed",
			contents: "clusters:\n  orion:\n    api-token: abc123\n",
			want:     0600,
		},
		{
			name:     "empty secret value does not tighten permissions",
			contents: "clusters:\n  orion:\n    password: \"\"\n",
			want:     0644,
		},
		{
			name:     "unquoted numeric password still tightens permissions",
			contents: "clusters:\n  orion:\n    password: 123456\n",
			want:     0600,
		},
		{
			name:     "non-string future token still tightens permissions",
			contents: "clusters:\n  orion:\n    api-token: 42\n",
			want:     0600,
		},
		{
			name:     "secret-like key name alone does not tighten permissions",
			contents: "clusters:\n  orion:\n    password-required: true\n",
			want:     0644,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, []byte(tt.contents), 0644); err != nil {
				t.Fatalf("write config: %v", err)
			}
			viper.SetConfigFile(path)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatalf("read config: %v", err)
			}

			if err := SecureConfigFile(); err != nil {
				t.Fatalf("SecureConfigFile() error: %v", err)
			}

			info, err := os.Stat(path)

			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if got := info.Mode().Perm(); got != tt.want {
				t.Errorf("config.yaml mode = %o, want %o", got, tt.want)
			}
		})
	}
}

func TestWarnIfConfigDirReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; a read-only directory is not observable")
	}
	resetViper()

	readOnly := filepath.Join(t.TempDir(), "golem")
	if err := os.MkdirAll(readOnly, 0555); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0700) })

	var buf strings.Builder
	logger := log.Default()
	oldLevel := logger.GetLevel()
	logger.SetOutput(&buf)
	logger.SetLevel(log.WarnLevel)
	t.Cleanup(func() {
		logger.SetOutput(os.Stderr)
		logger.SetLevel(oldLevel)
	})

	configDir = readOnly
	warnIfConfigDirReadOnly()
	if !strings.Contains(buf.String(), "not writable") {
		t.Errorf("expected a warning about the read-only config directory, got %q", buf.String())
	}

	buf.Reset()
	configDir = t.TempDir()
	warnIfConfigDirReadOnly()
	if buf.String() != "" {
		t.Errorf("expected no warning for a writable directory, got %q", buf.String())
	}
}

func TestConfigFilePath_AfterInit(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	got := ConfigFilePath()
	want := filepath.Join(configDir, "config.yaml")
	if got != want {
		t.Errorf("ConfigFilePath() = %q, want %q", got, want)
	}
}

func TestConfigFilePath_FallbackToConfigDir(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	// Don't call InitConfig, so viper.ConfigFileUsed() is empty.
	got := ConfigFilePath()
	want := filepath.Join(configDir, "config.yaml")
	if got != want {
		t.Errorf("ConfigFilePath() = %q, want %q", got, want)
	}
}

func TestConfigFilePath_ReturnsNonEmptyOnRealSystem(t *testing.T) {
	resetViper()
	// configDir is already "" from resetViper; DefaultConfigDir will return
	// a real path on any system, so verify it returns something.
	got := ConfigFilePath()
	if got == "" {
		t.Error("ConfigFilePath() should return a non-empty path on a real system")
	}
}

func TestAutoUpdate_DefaultsToTrue(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	if !AutoUpdate() {
		t.Error("expected AutoUpdate() to be true by default")
	}
}

func TestAutoUpdate_RespectsUserOverride(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("auto-update: false\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	if AutoUpdate() {
		t.Error("expected AutoUpdate() to be false when user set auto-update: false")
	}
}

func TestInitConfig_SurvivesPermissionError(t *testing.T) {
	resetViper()

	tmp := t.TempDir()

	// A regular file where the parent must be makes MkdirAll for configDir
	// fail with ENOTDIR for every uid. A mode-0000 parent does not bind uid 0,
	// where CI runs, so the failure was never produced there.
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	// Use a subdirectory that can't be created.
	configDir = filepath.Join(blocker, "child")

	// Should not panic or fatal: an uncreatable directory degrades to
	// defaults with a warning rather than failing the command.
	if err := InitConfig(); err != nil {
		t.Fatalf("InitConfig() = %v, want nil when the config directory cannot be created", err)
	}
}

func TestInitConfig_DoesNotOverwriteExistingSettings(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	content := "auto-update: false\ncustom-key: hello\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	// User settings should be preserved
	if AutoUpdate() {
		t.Error("expected auto-update to remain false")
	}
	if viper.GetString("custom-key") != "hello" {
		t.Error("expected custom-key to remain 'hello'")
	}

	// Neither remotes nor cluster entries are injected.
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("could not read config file: %v", err)
	}
	if contains(string(data), "remotes:") {
		t.Errorf("expected no remotes to be injected, got:\n%s", data)
	}
	if len(ClusterNames()) != 0 {
		t.Errorf("ClusterNames() = %v, want no seeded clusters", ClusterNames())
	}
	if !contains(string(data), "custom-key") {
		t.Error("expected custom-key to still be present in config file")
	}
}

func TestGetCluster_ReturnsConfig(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	content := `clusters:
  dev:
    registries:
      - artifactory.example.com/docker-local
      - another-registry.example.com/images
    kube-context: dev-k8s-context
`
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	cfg, err := GetCluster("dev")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Registries) != 2 {
		t.Fatalf("expected 2 registries, got %d", len(cfg.Registries))
	}
	if cfg.Registries[0] != "artifactory.example.com/docker-local" {
		t.Errorf("unexpected first registry: %s", cfg.Registries[0])
	}
	if cfg.KubeContext != "dev-k8s-context" {
		t.Errorf("unexpected kube-context: %s", cfg.KubeContext)
	}
}

func TestGetCluster_ErrorOnMissing(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("auto-update: true\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	_, err := GetCluster("nonexistent")
	if err == nil {
		t.Fatal("expected error for missing cluster, got nil")
	}
}

func TestGetCluster_NoRegistriesIsValid(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	content := `clusters:
  empty:
    registries: []
    kube-context: some-context
`
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	cfg, err := GetCluster("empty")
	if err != nil {
		t.Fatalf("registries are optional, got error: %v", err)
	}
	if len(cfg.Registries) != 0 {
		t.Errorf("Registries = %v, want none", cfg.Registries)
	}
}

func TestGetCluster_ErrorOnNoKubeContext(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	content := `clusters:
  nocontext:
    registries:
      - some-registry.example.com
`
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	_, err := GetCluster("nocontext")
	if err == nil {
		t.Fatal("expected error for cluster with no kube-context, got nil")
	}
}

// ---------------------------------------------------------------------------
// Malformed YAML recovery
// ---------------------------------------------------------------------------

func TestInitConfig_MalformedYAML(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Write syntactically invalid YAML
	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(":\n  bad:\n  - [unmatched\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Must not panic — errors are logged, never fatal
	InitConfig()

	// Defaults should still be accessible even though file was unparseable
	if !AutoUpdate() {
		t.Error("expected AutoUpdate() to default to true after malformed config")
	}
}

// ---------------------------------------------------------------------------
// AutoUpdate() toggle tests
// ---------------------------------------------------------------------------

func TestAutoUpdate_TrueWhenSet(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("auto-update: true\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	if !AutoUpdate() {
		t.Error("expected AutoUpdate() to be true when auto-update: true is set")
	}
}

// ---------------------------------------------------------------------------
// ShowTaskOutput tests
// ---------------------------------------------------------------------------

func TestShowTaskOutput_DefaultsToFalse(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	if ShowTaskOutput() {
		t.Error("expected ShowTaskOutput() to be false by default")
	}
}

func TestShowTaskOutput_TrueWhenSet(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("show-task-output: true\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	if !ShowTaskOutput() {
		t.Error("expected ShowTaskOutput() to be true when show-task-output: true is set")
	}
}

// ---------------------------------------------------------------------------
// AIModel tests
// ---------------------------------------------------------------------------

func TestAIModel_DefaultsToClaudeSonnet46(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	if got := AIModel(); got != "claude-sonnet-4.6" {
		t.Errorf("AIModel() = %q, want %q", got, "claude-sonnet-4.6")
	}
}

func TestAIModel_RespectsUserOverride(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("ai-model: gpt-4o\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	if got := AIModel(); got != "gpt-4o" {
		t.Errorf("AIModel() = %q, want %q", got, "gpt-4o")
	}
}

// ---------------------------------------------------------------------------
// LastUpdateCheck() edge cases
// ---------------------------------------------------------------------------

func TestLastUpdateCheck_EmptyStringReturnsZero(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	got := LastUpdateCheck()
	if !got.IsZero() {
		t.Errorf("expected zero time for empty last-update-check, got %v", got)
	}
}

func TestLastUpdateCheck_InvalidFormatReturnsZero(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("last-update-check: not-a-date\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	got := LastUpdateCheck()
	if !got.IsZero() {
		t.Errorf("expected zero time for unparseable last-update-check, got %v", got)
	}
}

func TestLastUpdateCheck_ValidRFC3339(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("last-update-check: \"2024-01-15T10:30:00Z\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	got := LastUpdateCheck()
	if got.IsZero() {
		t.Fatal("expected non-zero time for valid RFC3339 last-update-check")
	}
	if got.Year() != 2024 || got.Month() != 1 || got.Day() != 15 {
		t.Errorf("unexpected parsed time: %v", got)
	}
}

// ---------------------------------------------------------------------------
// SetLastUpdateCheck
// ---------------------------------------------------------------------------

func TestSetLastUpdateCheck_PersistsAndReads(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	now := time.Now().Truncate(time.Second)
	SetLastUpdateCheck(now)

	got := LastUpdateCheck()
	if got.IsZero() {
		t.Fatal("expected non-zero time after SetLastUpdateCheck")
	}
	if !got.Equal(now) {
		t.Errorf("SetLastUpdateCheck(%v) then LastUpdateCheck() = %v", now, got)
	}
}

// ---------------------------------------------------------------------------
// CompletionFile tests
// ---------------------------------------------------------------------------

func TestCompletionFile_CustomValue(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("completion-file: /custom/path/comp.sh\n"), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	got := CompletionFile()
	if got != "/custom/path/comp.sh" {
		t.Errorf("CompletionFile() = %q, want %q", got, "/custom/path/comp.sh")
	}
}

func TestCompletionFile_DefaultWhenEmpty(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	got := CompletionFile()
	if got == "" {
		t.Error("expected non-empty default CompletionFile()")
	}
	if !strings.Contains(got, "gol.completion") {
		t.Errorf("CompletionFile() = %q, expected to contain 'gol.completion'", got)
	}
}

func TestCompletionFile_DefaultUsesDotGolemDir(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("non-Linux default path test")
	}
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	got := CompletionFile()
	if !strings.Contains(got, ".golem") {
		t.Errorf("CompletionFile() = %q, expected to contain .golem directory", got)
	}
	wantSuffix := filepath.Join(".golem", "gol.completion")
	if !strings.HasSuffix(got, wantSuffix) {
		t.Errorf("CompletionFile() = %q, want suffix %q", got, wantSuffix)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsSubstring(s, substr))
}

func containsSubstring(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// ActiveCluster / ClusterNames
// ---------------------------------------------------------------------------

func TestActiveCluster_DefaultsToEmpty(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")

	InitConfig()

	if got := ActiveCluster(); got != "" {
		t.Errorf("ActiveCluster() = %q, want empty string", got)
	}
}

// ---------------------------------------------------------------------------
// ensureRequiredClusters edge cases
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// SetLastUpdateCheck without config file
// ---------------------------------------------------------------------------

func TestSetLastUpdateCheck_NoConfigFile(t *testing.T) {
	resetViper()
	// Without a config file, WriteConfig fails silently.
	now := time.Now().Truncate(time.Second)
	SetLastUpdateCheck(now)

	// The in-memory value should still be set despite the write failure.
	got := LastUpdateCheck()
	if !got.Equal(now) {
		t.Errorf("LastUpdateCheck() = %v after SetLastUpdateCheck(%v), want same", got, now)
	}
}

// ---------------------------------------------------------------------------
// GetCluster table-driven
// ---------------------------------------------------------------------------

func TestGetCluster_TableDriven(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	content := `clusters:
  alpha:
    registries:
      - reg-a.example.com
    kube-context: alpha-ctx
  beta:
    registries:
      - reg-b1.example.com
      - reg-b2.example.com
    kube-context: beta-ctx
  no-regs:
    registries: []
    kube-context: some-ctx
  no-ctx:
    registries:
      - reg.example.com
`
	cfgPath := filepath.Join(configDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	tests := []struct {
		name       string
		cluster    string
		wantErr    bool
		errContain string
		wantRegs   int
		wantCtx    string
	}{
		{
			name:     "single registry",
			cluster:  "alpha",
			wantRegs: 1,
			wantCtx:  "alpha-ctx",
		},
		{
			name:     "multiple registries",
			cluster:  "beta",
			wantRegs: 2,
			wantCtx:  "beta-ctx",
		},
		{
			name:       "missing cluster",
			cluster:    "nonexistent",
			wantErr:    true,
			errContain: "not defined",
		},
		{
			name:     "no registries",
			cluster:  "no-regs",
			wantRegs: 0,
			wantCtx:  "some-ctx",
		},
		{
			name:       "no kube-context",
			cluster:    "no-ctx",
			wantErr:    true,
			errContain: "no kube-context",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := GetCluster(tt.cluster)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.errContain) {
					t.Errorf("error = %v, want to contain %q", err, tt.errContain)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(cfg.Registries) != tt.wantRegs {
				t.Errorf("got %d registries, want %d", len(cfg.Registries), tt.wantRegs)
			}
			if cfg.KubeContext != tt.wantCtx {
				t.Errorf("KubeContext = %q, want %q", cfg.KubeContext, tt.wantCtx)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// InitConfig: SafeWriteConfig error
// ---------------------------------------------------------------------------

func TestInitConfig_SafeWriteConfigError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}

	resetViper()
	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Make the directory read-only so SafeWriteConfig fails on first run.
	if err := os.Chmod(configDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(configDir, 0755) })

	// No config.yaml exists → first run → SafeWriteConfig fails.
	// Should not panic.
	InitConfig()
}

// ---------------------------------------------------------------------------
// ValidateConfig table-driven
// ---------------------------------------------------------------------------

func TestValidateConfig_TableDriven(t *testing.T) {
	tests := []struct {
		name       string
		yaml       string
		wantErrs   int
		errContain []string
	}{
		{
			name: "valid generic cluster",
			yaml: `clusters:
  alpha:
    registries:
      - reg.example.com
    kube-context: alpha-ctx
`,
			wantErrs: 0,
		},
		{
			name: "valid cluster without registries",
			yaml: `clusters:
  bare:
    kube-context: bare-ctx
`,
			wantErrs: 0,
		},
		{
			name: "legacy-only keys without kube-context",
			yaml: `clusters:
  legacy:
    control-plane: cp.example.com
    username: admin
`,
			wantErrs:   1,
			errContain: []string{"missing required field \"kube-context\""},
		},
		{
			name: "generic with empty registries",
			yaml: `clusters:
  ok:
    registries: []
    kube-context: ctx
`,
			wantErrs: 0,
		},
		{
			name: "generic missing kube-context",
			yaml: `clusters:
  bad:
    registries:
      - reg.example.com
`,
			wantErrs:   1,
			errContain: []string{"missing required field \"kube-context\""},
		},
		{
			name: "active-cluster references nonexistent cluster",
			yaml: `active-cluster: ghost
clusters:
  prod:
    registries:
      - reg.example.com
    kube-context: ctx
`,
			wantErrs:   1,
			errContain: []string{"active-cluster", "not defined"},
		},
		{
			name: "active-cluster references valid cluster",
			yaml: `active-cluster: prod
clusters:
  prod:
    registries:
      - reg.example.com
    kube-context: ctx
`,
			wantErrs: 0,
		},
		{
			name: "multiple validation errors",
			yaml: `active-cluster: missing
clusters:
  bad-generic:
    registries: []
  bad-other:
    registries:
      - reg.example.com
`,
			wantErrs:   3,
			errContain: []string{"bad-generic", "bad-other", "active-cluster"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			tmp := t.TempDir()
			configDir = filepath.Join(tmp, ".golem")
			if err := os.MkdirAll(configDir, 0755); err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(configDir, "config.yaml")
			if err := os.WriteFile(cfgPath, []byte(tt.yaml), 0644); err != nil {
				t.Fatal(err)
			}

			InitConfig()

			errs := ValidateConfig()
			if len(errs) != tt.wantErrs {
				t.Fatalf("ValidateConfig() returned %d errors, want %d: %v", len(errs), tt.wantErrs, errs)
			}
			for _, want := range tt.errContain {
				found := false
				for _, e := range errs {
					if strings.Contains(e.Error(), want) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected an error containing %q, got %v", want, errs)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ConfigFilePath: configDir empty, DefaultConfigDir fallback
// ---------------------------------------------------------------------------

func TestConfigFilePath_EmptyConfigDir(t *testing.T) {
	resetViper()
	// configDir is "" from resetViper, so ConfigFilePath falls back to
	// DefaultConfigDir, which honours an absolute XDG_CONFIG_HOME on Linux.
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv(EnvConfigDir, "")

	got := ConfigFilePath()
	if runtime.GOOS == "linux" {
		want := filepath.Join(xdg, "golem", "config.yaml")
		if got != want {
			t.Errorf("ConfigFilePath() = %q, want %q", got, want)
		}
	} else {
		if got == "" {
			t.Error("expected non-empty ConfigFilePath on non-Linux")
		}
	}
}

// ---------------------------------------------------------------------------
// InitConfig: empty configDir early return
// ---------------------------------------------------------------------------

func TestInitConfig_EmptyConfigDir(t *testing.T) {
	resetViper()
	// Force configDir to remain empty after DefaultConfigDir by temporarily
	// overriding it — but DefaultConfigDir is not mockable on Linux.
	// Instead, verify the branch where configDir is already set to a
	// non-writable path doesn't crash.
	configDir = ""
	// DefaultConfigDir resolves a non-empty directory, so configDir won't
	// stay empty. This test just exercises the flow.
	InitConfig()
}

// ---------------------------------------------------------------------------
// ValidateConfig: empty active-cluster is valid
// ---------------------------------------------------------------------------

func TestValidateConfig_EmptyActiveCluster(t *testing.T) {
	resetViper()
	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(configDir, "config.yaml")
	content := `clusters:
  dev:
    registries:
      - reg.example.com
    kube-context: ctx
`
	if err := os.WriteFile(cfgPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	errs := ValidateConfig()
	if len(errs) != 0 {
		t.Errorf("expected no validation errors, got %v", errs)
	}
}

func TestAlwaysShowTimeline_Default(t *testing.T) {
	resetViper()

	if AlwaysShowTimeline() {
		t.Error("expected AlwaysShowTimeline to default to false")
	}
}

func TestDockerNetworkHost_DefaultTrue(t *testing.T) {
	resetViper()
	restore := OverrideConfigDir(t.TempDir())
	defer restore()

	InitConfig()

	if !DockerNetworkHost() {
		t.Error("expected DockerNetworkHost() == true by default")
	}
}

func TestDockerNetworkHost_ExplicitFalse(t *testing.T) {
	resetViper()
	restore := OverrideConfigDir(t.TempDir())
	defer restore()

	InitConfig()
	viper.Set("docker-network-host", false)

	if DockerNetworkHost() {
		t.Error("expected DockerNetworkHost() == false after explicit override")
	}
}

func TestUseSudo(t *testing.T) {
	tests := []struct {
		name string
		set  map[string]bool
		want bool
	}{
		{name: "default true", want: true},
		{name: "use sudo false", set: map[string]bool{"use-sudo": false}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			restore := OverrideConfigDir(t.TempDir())
			defer restore()

			InitConfig()
			for key, value := range tt.set {
				viper.Set(key, value)
			}

			if got := UseSudo(); got != tt.want {
				t.Fatalf("UseSudo() = %v, want %v", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ClusterNames: empty clusters
// ---------------------------------------------------------------------------

func TestClusterNames_EmptyClusters(t *testing.T) {
	resetViper()
	viper.Set("clusters", map[string]interface{}{})

	names := ClusterNames()
	if len(names) != 0 {
		t.Errorf("ClusterNames() = %v, want empty slice", names)
	}
}

// ---------------------------------------------------------------------------
// OverrideConfigDir
// ---------------------------------------------------------------------------

func TestOverrideConfigDir(t *testing.T) {
	orig := configDir
	defer func() { configDir = orig }()

	configDir = "before"
	restore := OverrideConfigDir("override-dir")

	if configDir != "override-dir" {
		t.Errorf("configDir = %q after override, want %q", configDir, "override-dir")
	}

	restore()

	if configDir != "before" {
		t.Errorf("configDir = %q after restore, want %q", configDir, "before")
	}
}

// ---------------------------------------------------------------------------
// Remote config accessor tests
// ---------------------------------------------------------------------------

// remotesYAML is a helper config with a full remotes section for testing.
const remotesYAML = `auto-update: false
clusters:
  prod:
    registries:
      - registry.example.com
    kube-context: prod-context
remotes:
  helm:
    artifactory:
      url: https://artifactory.example.com/artifactory/helm
    custom:
      url: https://charts.example.com
  docker:
    artifactory:
      url: artifactory.example.com
    prerelease:
      url: docker-prerelease.example.com
    release:
      url: docker-release.example.com
    staging:
      url: staging-registry.example.com
`

func TestHelmRemoteNames(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		direct   bool // set viper directly instead of InitConfig
		wantLen  int
		wantList []string
	}{
		{
			name:     "returns sorted names",
			yaml:     remotesYAML,
			wantLen:  2,
			wantList: []string{"artifactory", "custom"},
		},
		{
			name:     "empty map",
			direct:   true,
			wantLen:  0,
			wantList: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.direct {
				resetViper()
				viper.Set(keyRemotesHelm, map[string]interface{}{})
			} else {
				setupRemotesConfig(t, tt.yaml)
			}

			got := HelmRemoteNames()
			if len(got) != tt.wantLen {
				t.Fatalf("HelmRemoteNames() len = %d, want %d; got %v", len(got), tt.wantLen, got)
			}
			for i, want := range tt.wantList {
				if got[i] != want {
					t.Errorf("HelmRemoteNames()[%d] = %q, want %q", i, got[i], want)
				}
			}
		})
	}
}

func TestDockerRemoteNames(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		direct   bool // set viper directly instead of InitConfig
		wantLen  int
		wantList []string
	}{
		{
			name:     "returns sorted names",
			yaml:     remotesYAML,
			wantLen:  4,
			wantList: []string{"artifactory", "prerelease", "release", "staging"},
		},
		{
			name:     "empty map",
			direct:   true,
			wantLen:  0,
			wantList: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.direct {
				resetViper()
				viper.Set(keyRemotesDocker, map[string]interface{}{})
			} else {
				setupRemotesConfig(t, tt.yaml)
			}

			got := DockerRemoteNames()
			if len(got) != tt.wantLen {
				t.Fatalf("DockerRemoteNames() len = %d, want %d; got %v", len(got), tt.wantLen, got)
			}
			for i, want := range tt.wantList {
				if got[i] != want {
					t.Errorf("DockerRemoteNames()[%d] = %q, want %q", i, got[i], want)
				}
			}
		})
	}
}

func TestGetHelmRemote(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		remote  string
		wantURL string
		wantErr string
	}{
		{
			name:    "happy path",
			yaml:    remotesYAML,
			remote:  "artifactory",
			wantURL: "https://artifactory.example.com/artifactory/helm",
		},
		{
			name:    "not found",
			yaml:    remotesYAML,
			remote:  "nonexistent",
			wantErr: "not found",
		},
		{
			name: "empty url",
			yaml: `auto-update: false
clusters:
  prod:
    registries:
      - registry.example.com
    kube-context: prod-context
remotes:
  helm:
    broken:
      url: ""
  docker: {}
`,
			remote:  "broken",
			wantErr: "no url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupRemotesConfig(t, tt.yaml)

			cfg, err := GetHelmRemote(tt.remote)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", cfg.URL, tt.wantURL)
			}
		})
	}
}

func TestGetDockerRemote(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		remote  string
		wantURL string
		wantErr string
	}{
		{
			name:    "happy path",
			yaml:    remotesYAML,
			remote:  "artifactory",
			wantURL: "artifactory.example.com",
		},
		{
			name:    "not found",
			yaml:    remotesYAML,
			remote:  "nonexistent",
			wantErr: "not found",
		},
		{
			name: "empty url",
			yaml: `auto-update: false
clusters:
  prod:
    registries:
      - registry.example.com
    kube-context: prod-context
remotes:
  helm: {}
  docker:
    broken:
      url: ""
`,
			remote:  "broken",
			wantErr: "no url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupRemotesConfig(t, tt.yaml)

			cfg, err := GetDockerRemote(tt.remote)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.URL != tt.wantURL {
				t.Errorf("URL = %q, want %q", cfg.URL, tt.wantURL)
			}
		})
	}
}

func TestAddHelmRemote(t *testing.T) {
	cfgPath := setupRemotesConfig(t, remotesYAML)

	err := AddHelmRemote("custom2", HelmRemoteConfig{URL: "https://custom2.example.com"})
	if err != nil {
		t.Fatalf("AddHelmRemote() error = %v", err)
	}

	cfg, err := GetHelmRemote("custom2")
	if err != nil {
		t.Fatalf("GetHelmRemote(\"custom2\") error = %v", err)
	}
	if cfg.URL != "https://custom2.example.com" {
		t.Errorf("URL = %q, want %q", cfg.URL, "https://custom2.example.com")
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("could not read config file: %v", err)
	}
	if !strings.Contains(string(data), "custom2") {
		t.Error("expected config file on disk to contain custom2 entry")
	}
}

func TestAddDockerRemote(t *testing.T) {
	cfgPath := setupRemotesConfig(t, remotesYAML)

	err := AddDockerRemote("custom2", DockerRemoteConfig{URL: "custom2-registry.example.com"})
	if err != nil {
		t.Fatalf("AddDockerRemote() error = %v", err)
	}

	cfg, err := GetDockerRemote("custom2")
	if err != nil {
		t.Fatalf("GetDockerRemote(\"custom2\") error = %v", err)
	}
	if cfg.URL != "custom2-registry.example.com" {
		t.Errorf("URL = %q, want %q", cfg.URL, "custom2-registry.example.com")
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("could not read config file: %v", err)
	}
	if !strings.Contains(string(data), "custom2") {
		t.Error("expected config file on disk to contain custom2 entry")
	}
}

func TestRemoveHelmRemote(t *testing.T) {
	t.Run("removes existing", func(t *testing.T) {
		setupRemotesConfig(t, remotesYAML)

		if err := RemoveHelmRemote("custom"); err != nil {
			t.Fatalf("RemoveHelmRemote(\"custom\") error = %v", err)
		}

		names := HelmRemoteNames()
		for _, n := range names {
			if n == "custom" {
				t.Error("expected \"custom\" to be removed from HelmRemoteNames()")
			}
		}
	})

	t.Run("nonexistent returns error", func(t *testing.T) {
		setupRemotesConfig(t, remotesYAML)

		err := RemoveHelmRemote("nonexistent")
		if err == nil {
			t.Fatal("expected error for nonexistent remote, got nil")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("error = %v, want to contain %q", err, "not found")
		}
	})
}

func TestRemoveDockerRemote(t *testing.T) {
	t.Run("removes existing", func(t *testing.T) {
		setupRemotesConfig(t, remotesYAML)

		if err := RemoveDockerRemote("staging"); err != nil {
			t.Fatalf("RemoveDockerRemote(\"staging\") error = %v", err)
		}

		names := DockerRemoteNames()
		for _, n := range names {
			if n == "staging" {
				t.Error("expected \"staging\" to be removed from DockerRemoteNames()")
			}
		}
	})

	t.Run("nonexistent returns error", func(t *testing.T) {
		setupRemotesConfig(t, remotesYAML)

		err := RemoveDockerRemote("nonexistent")
		if err == nil {
			t.Fatal("expected error for nonexistent remote, got nil")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("error = %v, want to contain %q", err, "not found")
		}
	})
}

func TestInitConfig_InjectsNoRemotes(t *testing.T) {
	// A config with no remotes section keeps none: no registry is built in, so
	// each lookup must name the key to set.
	yaml := `auto-update: false
clusters:
  prod:
    registries:
      - registry.example.com
    kube-context: prod-context
`
	cfgPath := setupRemotesConfig(t, yaml)

	lookups := []struct {
		name string
		call func() error
		key  string
	}{
		{"helm", func() error { _, err := GetHelmRemote("charts"); return err }, "remotes.helm.charts.url"},
		{"docker", func() error { _, err := GetDockerRemote("release"); return err }, "remotes.docker.release.url"},
	}
	for _, tt := range lookups {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Errorf("error = %v, want one naming %s", err, tt.key)
			}
		})
	}

	if names := append(HelmRemoteNames(), DockerRemoteNames()...); len(names) != 0 {
		t.Errorf("remote names = %v, want none", names)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("could not read config file: %v", err)
	}
	if strings.Contains(string(data), "remotes") {
		t.Errorf("expected no remotes section on disk, got:\n%s", data)
	}
}

func TestGetRemote_EmptyURLNamesConfigKey(t *testing.T) {
	setupRemotesConfig(t, "remotes:\n  helm:\n    charts:\n      url: \"\"\n  docker:\n    release:\n      url: \"\"\n")

	_, helmErr := GetHelmRemote("charts")
	_, dockerErr := GetDockerRemote("release")
	for key, err := range map[string]error{"remotes.helm.charts.url": helmErr, "remotes.docker.release.url": dockerErr} {
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("error = %v, want one naming %s", err, key)
		}
	}
}

func TestInitConfig_PreservesRemotes(t *testing.T) {
	// Config with custom remote URLs — InitConfig should NOT overwrite them.
	yaml := `auto-update: false
clusters:
  prod:
    registries:
      - registry.example.com
    kube-context: prod-context
remotes:
  helm:
    artifactory:
      url: https://my-custom-artifactory.example.com/helm
  docker:
    artifactory:
      url: my-custom-artifactory.example.com
    prerelease:
      url: my-custom-prerelease.example.com
    release:
      url: my-custom-release.example.com
`
	setupRemotesConfig(t, yaml)

	helmCfg, err := GetHelmRemote("artifactory")
	if err != nil {
		t.Fatalf("GetHelmRemote(\"artifactory\") error = %v", err)
	}
	if helmCfg.URL != "https://my-custom-artifactory.example.com/helm" {
		t.Errorf("helm artifactory URL = %q, want custom URL preserved", helmCfg.URL)
	}

	dockerCfg, err := GetDockerRemote("artifactory")
	if err != nil {
		t.Fatalf("GetDockerRemote(\"artifactory\") error = %v", err)
	}
	if dockerCfg.URL != "my-custom-artifactory.example.com" {
		t.Errorf("docker artifactory URL = %q, want custom URL preserved", dockerCfg.URL)
	}

	preCfg, err := GetDockerRemote("prerelease")
	if err != nil {
		t.Fatalf("GetDockerRemote(\"prerelease\") error = %v", err)
	}
	if preCfg.URL != "my-custom-prerelease.example.com" {
		t.Errorf("docker prerelease URL = %q, want custom URL preserved", preCfg.URL)
	}

	relCfg, err := GetDockerRemote("release")
	if err != nil {
		t.Fatalf("GetDockerRemote(\"release\") error = %v", err)
	}
	if relCfg.URL != "my-custom-release.example.com" {
		t.Errorf("docker release URL = %q, want custom URL preserved", relCfg.URL)
	}
}

func TestFloatingTagsPattern_DefaultsToPOCRegex(t *testing.T) {
	resetViper()
	if got := FloatingTagsPattern(); got != DefaultFloatingTagPattern {
		t.Fatalf("expected default pattern, got %q", got)
	}
}

func TestFloatingTagsPattern_RespectsOverride(t *testing.T) {
	resetViper()
	viper.Set(keyFloatingTagPattern, `^custom$`)
	if got := FloatingTagsPattern(); got != `^custom$` {
		t.Fatalf("expected override pattern, got %q", got)
	}
}

func TestFloatingTagsPattern_MatchesDefaultDevTags(t *testing.T) {
	resetViper()
	pattern := regexp.MustCompile(FloatingTagsPattern())
	tests := []struct {
		name string
		tag  string
		want bool
	}{
		{name: "latest dev", tag: "latest-dev", want: true},
		{name: "major latest dev", tag: "2-latest-dev", want: true},
		{name: "semver", tag: "2.0.13", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := pattern.MatchString(tt.tag); got != tt.want {
				t.Fatalf("MatchString(%q) = %v, want %v", tt.tag, got, tt.want)
			}
		})
	}
}

func TestFloatingTagsRepoKeys_EmptyByDefault(t *testing.T) {
	resetViper()
	if got := FloatingTagsArtifactoryURL(); got != "" {
		t.Errorf("expected empty artifactory url, got %q", got)
	}
	if got := FloatingTagsReleaseRepoKey(); got != "" {
		t.Errorf("expected empty release repo key, got %q", got)
	}
	if got := FloatingTagsPrereleaseRepoKey(); got != "" {
		t.Errorf("expected empty prerelease repo key, got %q", got)
	}
}

func TestFloatingTagsRepoKeys_RespectOverride(t *testing.T) {
	resetViper()
	viper.Set(keyFloatingArtifactoryURL, "https://art.example/artifactory")
	viper.Set(keyFloatingReleaseRepo, "rel-local")
	viper.Set(keyFloatingPrereleaseRepo, "pre-local")
	if got := FloatingTagsArtifactoryURL(); got != "https://art.example/artifactory" {
		t.Errorf("url: got %q", got)
	}
	if got := FloatingTagsReleaseRepoKey(); got != "rel-local" {
		t.Errorf("release: got %q", got)
	}
	if got := FloatingTagsPrereleaseRepoKey(); got != "pre-local" {
		t.Errorf("prerelease: got %q", got)
	}
}

// TestConfigWriteTarget_ProbesExistingFile verifies that writability is judged
// from config.yaml itself once it exists. A root-owned 0444 file inside a
// user-owned directory passes the directory probe but cannot be written by
// viper, and previously produced no warning at all.
func TestConfigWriteTarget_ProbesExistingFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permission checks")
	}
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	orig := configDir
	t.Cleanup(func() { configDir = orig })
	configDir = dir

	// Before the file exists, the directory decides.
	path, ok := configWriteTarget()
	if !ok {
		t.Fatalf("configWriteTarget() = (%q, false), want writable before the file exists", path)
	}
	if path != dir {
		t.Errorf("path = %q, want the directory %q before config.yaml exists", path, dir)
	}

	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("clusters: {}\n"), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if path, ok := configWriteTarget(); !ok || path != cfg {
		t.Errorf("configWriteTarget() = (%q, %v), want (%q, true) for a writable file", path, ok, cfg)
	}

	// A read-only file must be reported even though the directory is writable.
	if err := os.Chmod(cfg, 0444); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg, 0600) })
	path, ok = configWriteTarget()
	if ok {
		t.Error("configWriteTarget() reported writable for a read-only config.yaml")
	}
	if path != cfg {
		t.Errorf("path = %q, want the config file %q", path, cfg)
	}
}

// TestSecureConfigFile_ReportsChmodFailure verifies that a hardening failure
// is returned rather than swallowed, so a caller can never announce that a
// file holding a plaintext password is restricted when it is not.
func TestSecureConfigFile_ReportsChmodFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permission checks")
	}
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("x"), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	// Removing search permission on the parent makes chmod on the child fail.
	if err := os.Chmod(dir, 0000); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })

	viper.SetConfigFile(cfg)
	viper.Set(keyClusters, map[string]interface{}{
		"orion": map[string]interface{}{"password": "hunter2"},
	})

	if err := SecureConfigFile(); err == nil {
		t.Fatal("SecureConfigFile() error = nil, want the chmod failure to be reported")
	}
	if err := PrepareSecretConfigWrite(); err == nil {
		t.Fatal("PrepareSecretConfigWrite() error = nil, want the chmod failure to be reported")
	}
}

// TestSecureConfigFile_LeavesSecretlessConfigShared verifies that a config
// without secrets keeps its shared-readable mode, so a packaged /etc/golem
// install stays usable by every user on the machine.
func TestSecureConfigFile_LeavesSecretlessConfigShared(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("x"), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	viper.SetConfigFile(cfg)
	viper.Set(keyClusters, map[string]interface{}{
		"orion": map[string]interface{}{"registries": []string{"reg:5000"}},
	})

	if err := SecureConfigFile(); err != nil {
		t.Fatalf("SecureConfigFile() error: %v", err)
	}
	if err := PrepareSecretConfigWrite(); err != nil {
		t.Fatalf("PrepareSecretConfigWrite() error: %v", err)
	}
	info, err := os.Stat(cfg)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0644 {
		t.Errorf("mode = %o, want 0644 for a secret-less config", got)
	}
}

// TestPrepareSecretConfigWrite_PreCreatesRestrictedFile verifies that a config
// file that does not yet exist is created 0600 *before* viper writes the
// secret, closing the window in which the password was world-readable.
func TestPrepareSecretConfigWrite_PreCreatesRestrictedFile(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	viper.SetConfigFile(cfg)
	viper.Set(keyClusters, map[string]interface{}{
		"orion": map[string]interface{}{"password": "hunter2"},
	})

	if err := PrepareSecretConfigWrite(); err != nil {
		t.Fatalf("PrepareSecretConfigWrite() error: %v", err)
	}
	info, err := os.Stat(cfg)
	if err != nil {
		t.Fatalf("config.yaml was not pre-created: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Errorf("mode = %o, want 0600 before the secret is written", got)
	}
}

// TestInitConfig_RebindsViperAfterConfigDirSwitch verifies that switching the
// config directory (SetConfigDir followed by another InitConfig, for example
// onto a newly bootstrapped machine-wide directory) actually redirects viper.
// Viper caches the file it resolved and AddConfigPath only appends, so without
// an explicit re-bind the next write would land back in the original directory.
func TestInitConfig_RebindsViperAfterConfigDirSwitch(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	orig := configDir
	t.Cleanup(func() { configDir = orig })

	first := t.TempDir()
	configDir = first
	InitConfig()
	if got := filepath.Dir(viper.ConfigFileUsed()); got != first {
		t.Fatalf("viper config dir = %q, want %q", got, first)
	}

	second := t.TempDir()
	SetConfigDir(second)
	InitConfig()
	if got := filepath.Dir(viper.ConfigFileUsed()); got != second {
		t.Errorf("after switching config dir, viper still uses %q, want a file in %q",
			viper.ConfigFileUsed(), second)
	}
	if _, err := os.Stat(filepath.Join(second, "config.yaml")); err != nil {
		t.Errorf("config.yaml was not seeded in the new directory: %v", err)
	}
}

// TestSecureConfigFile_StructuredSecretUnderSensitiveKey verifies that a
// sensitive key holding a structured value fails closed. The inner keys need
// not look sensitive themselves, so the whole subtree must be scanned.
func TestSecureConfigFile_StructuredSecretUnderSensitiveKey(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		want     os.FileMode
	}{
		{
			name:     "map under a sensitive key",
			contents: "clusters:\n  orion:\n    credentials:\n      value: hunter2\n",
			want:     0600,
		},
		{
			name:     "list under a sensitive key",
			contents: "clusters:\n  orion:\n    tokens:\n      - abc123\n",
			want:     0600,
		},
		{
			name:     "empty container under a sensitive key stays shared",
			contents: "clusters:\n  orion:\n    credentials: {}\n",
			want:     0644,
		},
		{
			name:     "container of empty values under a sensitive key stays shared",
			contents: "clusters:\n  orion:\n    credentials:\n      value: \"\"\n",
			want:     0644,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, []byte(tt.contents), 0644); err != nil {
				t.Fatalf("write config: %v", err)
			}
			viper.SetConfigFile(path)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatalf("read config: %v", err)
			}
			if err := SecureConfigFile(); err != nil {
				t.Fatalf("SecureConfigFile() error: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if got := info.Mode().Perm(); got != tt.want {
				t.Errorf("config.yaml mode = %o, want %o", got, tt.want)
			}
		})
	}
}

// TestInitConfig_RestrictsUnparseableConfig verifies that a config file that
// fails to parse is still hardened. Viper holds none of its values in that
// case, so secret detection would fail open and leave a plaintext password
// world-readable.
func TestInitConfig_RestrictsUnparseableConfig(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	cfg := filepath.Join(dir, configFileName)
	if err := os.WriteFile(cfg, []byte("clusters:\n  orion:\n   password: \"unterminated\n\t- broken\n"), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	SetConfigDir(dir)
	t.Cleanup(func() { SetConfigDir("") })

	InitConfig()

	info, err := os.Stat(cfg)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Errorf("mode = %o, want 0600 — an unparseable config may still hold a secret", got)
	}
}

// TestInitConfig_SeedsSecretBearingConfigRestricted verifies that a config
// seeded into a new directory while viper still holds values from a previous
// one — what a switch to /etc/golem does — is never written world-readable.
// The retained values can include cluster passwords.
func TestInitConfig_SeedsSecretBearingConfigRestricted(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	SetConfigDir(dir)
	t.Cleanup(func() { SetConfigDir("") })

	viper.Set(keyClusters, map[string]interface{}{
		"orion": map[string]interface{}{"password": "hunter2"},
	})

	InitConfig()

	cfg := filepath.Join(dir, configFileName)
	info, err := os.Stat(cfg)
	if err != nil {
		t.Fatalf("stat seeded config: %v", err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Errorf("mode = %o, want 0600 for a seed carrying a password", got)
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	if !strings.Contains(string(data), "hunter2") {
		t.Errorf("seeded config did not retain the cluster values: %s", data)
	}
}

// TestSetCompletionFileDefault_FollowsConfigDirSwitch verifies that the
// completion path moves with the config directory when it switches from the
// per-user fallback to /etc/golem. The first directory's config records the
// path as a concrete value, which outranks any later default, so
// a value this package generated has to be migrated explicitly — while a value
// the user chose must survive the switch untouched.
func TestSetCompletionFileDefault_FollowsConfigDirSwitch(t *testing.T) {
	tests := []struct {
		name      string
		configure func(first string)
		want      func(first, second string) string
	}{
		{
			name:      "a generated value follows the new directory",
			configure: func(first string) { viper.Set(keyCompletionFile, filepath.Join(first, completionFileName)) },
			want:      func(_, second string) string { return filepath.Join(second, completionFileName) },
		},
		{
			name:      "an unset value resolves to the new default",
			configure: func(string) {},
			want:      func(_, second string) string { return filepath.Join(second, completionFileName) },
		},
		{
			name:      "a customised value is preserved",
			configure: func(string) { viper.Set(keyCompletionFile, "/opt/custom/completion.sh") },
			want:      func(string, string) string { return "/opt/custom/completion.sh" },
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			base := t.TempDir()
			first := filepath.Join(base, "user")
			second := filepath.Join(base, "system")

			SetConfigDir(first)
			setCompletionFileDefault()
			migrateGeneratedCompletionFile()
			tc.configure(first)

			SetConfigDir(second)
			setCompletionFileDefault()
			migrateGeneratedCompletionFile()

			if got := CompletionFile(); got != tc.want(first, second) {
				t.Errorf("CompletionFile() = %q, want %q", got, tc.want(first, second))
			}
		})
	}
}

// TestMigrateGeneratedCompletionFile_DoesNotOutrankTheDestinationConfig guards
// the ordering contract: the migration installs a highest-precedence
// viper.Set, so running it before the destination config.yaml is read would
// pin a path derived from the previous directory and make the destination's
// own completion-file unreadable.
func TestMigrateGeneratedCompletionFile_DoesNotOutrankTheDestinationConfig(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	base := t.TempDir()
	first := filepath.Join(base, "user")
	second := filepath.Join(base, "system")
	for _, d := range []string{first, second} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// The user's own choice, recorded in the destination's config.yaml.
	const custom = "/opt/custom/completion.sh"
	cfg := filepath.Join(second, "config.yaml")
	if err := os.WriteFile(cfg, []byte("completion-file: "+custom+"\n"), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// Run in the first directory, where we generate the completion path.
	SetConfigDir(first)
	setCompletionFileDefault()
	migrateGeneratedCompletionFile()
	if got := CompletionFile(); got != filepath.Join(first, completionFileName) {
		t.Fatalf("CompletionFile() = %q, want the generated path in %s", got, first)
	}

	// Switch directories exactly as InitConfig does: default, read, migrate.
	SetConfigDir(second)
	setCompletionFileDefault()
	viper.SetConfigFile(cfg)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatalf("read config: %v", err)
	}
	migrateGeneratedCompletionFile()

	if got := CompletionFile(); got != custom {
		t.Errorf("CompletionFile() = %q, want the destination config's own value %q", got, custom)
	}
}

// TestInitConfig_DoesNotCarryOverridesAcrossADirectorySwitch guards a
// directory switch: the fallback directory is loaded (and may be repaired
// with viper.Set) before the config switches to the system directory. Those
// highest-precedence overrides must not mask — or later overwrite — the
// destination's own configuration.
func TestInitConfig_DoesNotCarryOverridesAcrossADirectorySwitch(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	base := t.TempDir()
	first := filepath.Join(base, "user")
	second := filepath.Join(base, "system")
	for _, d := range []string{first, second} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// The destination defines a cluster the fallback knows nothing about.
	destination := "clusters:\n  destination-only:\n    kube-context: destination\n    registries: [reg.example.com:5000]\n"
	if err := os.WriteFile(filepath.Join(second, configFileName), []byte(destination), 0600); err != nil {
		t.Fatalf("write destination config: %v", err)
	}

	SetConfigDir(first)
	InitConfig()
	// Stand in for a repair pass against the fallback directory.
	viper.Set(keyActiveCluster, "fallback-only")

	SetConfigDir(second)
	InitConfig()

	if got := viper.GetString(keyActiveCluster); got == "fallback-only" {
		t.Error("the fallback directory's override survived the switch and masked the destination")
	}
	if _, ok := viper.GetStringMap(keyClusters)["destination-only"]; !ok {
		t.Errorf("destination-only cluster missing; clusters = %v", viper.GetStringMap(keyClusters))
	}

	// The destination file must still describe its own cluster afterwards.
	raw, err := os.ReadFile(filepath.Join(second, configFileName))
	if err != nil {
		t.Fatalf("read destination config: %v", err)
	}
	if !strings.Contains(string(raw), "destination-only") {
		t.Errorf("destination config was overwritten with fallback state:\n%s", raw)
	}
}

// TestMigrateGeneratedCompletionFile_PersistsToTheDestination verifies the
// migrated path reaches disk. viper.Set is in-memory only, so without this the
// destination keeps the previous directory's path and the next process has no
// way to recognise it as generated.
func TestMigrateGeneratedCompletionFile_PersistsToTheDestination(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	base := t.TempDir()
	first := filepath.Join(base, "user")
	second := filepath.Join(base, "system")
	for _, d := range []string{first, second} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	// The destination carries the path generated for the previous directory,
	// exactly as a config.yaml copied or chowned into place would.
	stale := filepath.Join(first, completionFileName)
	cfg := filepath.Join(second, configFileName)
	if err := os.WriteFile(cfg, []byte("completion-file: "+stale+"\n"), 0600); err != nil {
		t.Fatalf("write destination config: %v", err)
	}

	SetConfigDir(first)
	InitConfig()

	SetConfigDir(second)
	InitConfig()

	want := filepath.Join(second, completionFileName)
	if got := CompletionFile(); got != want {
		t.Fatalf("CompletionFile() = %q, want %q", got, want)
	}

	raw, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("read destination config: %v", err)
	}
	if !strings.Contains(string(raw), want) {
		t.Errorf("migrated completion path was not persisted:\n%s", raw)
	}
}

// TestInitConfig_KeepsInvocationOverridesAcrossADirectorySwitch guards the
// command line against the reset that discards per-directory state. A run with
// the global `--no-sudo` flag can switch directories partway through, and
// dropping the flag there would silently start invoking sudo again.
func TestInitConfig_KeepsInvocationOverridesAcrossADirectorySwitch(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	base := t.TempDir()
	first := filepath.Join(base, "user")
	second := filepath.Join(base, "system")
	for _, d := range []string{first, second} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	// The destination explicitly asks for sudo; the command line said no.
	if err := os.WriteFile(filepath.Join(second, configFileName), []byte("use-sudo: true\n"), 0600); err != nil {
		t.Fatalf("write destination config: %v", err)
	}

	SetConfigDir(first)
	InitConfig()
	SetInvocationOverride("use-sudo", false)

	SetConfigDir(second)
	InitConfig()

	if UseSudo() {
		t.Error("UseSudo() = true; the --no-sudo override was lost across the directory switch")
	}
}

// TestSetConfigDir_NormalizesThePath guards the exact-string comparisons that
// decide the directory mode and whether the machine-wide directory is being
// bootstrapped: a trailing slash or an uncleaned path must not make the
// shared directory look like a per-user one.
func TestSetConfigDir_NormalizesThePath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"trailing slash", "/etc/golem/", "/etc/golem"},
		{"duplicate separators", "/etc//golem", "/etc/golem"},
		{"dot segment", "/etc/./golem", "/etc/golem"},
		{"parent segment", "/etc/other/../golem", "/etc/golem"},
		{"surrounding whitespace", "  /etc/golem  ", "/etc/golem"},
		{"already clean", "/etc/golem", "/etc/golem"},
		{"empty stays empty", "   ", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			SetConfigDir(tt.in)
			// Read the stored value directly: ConfigDir() falls back to the
			// platform default when nothing was set, which would hide an
			// empty result.
			if configDir != tt.want {
				t.Errorf("configDir = %q, want %q", configDir, tt.want)
			}
			if configDirExplicit != (tt.want != "") {
				t.Errorf("configDirExplicit = %v, want %v", configDirExplicit, tt.want != "")
			}
			if tt.want == systemConfigDir && configDirMode(configDir) != 0755 {
				t.Errorf("configDirMode(%q) = %v, want the shared 0755", configDir, configDirMode(configDir))
			}
		})
	}
}

// TestDefaultConfigDir_NormalizesTheEnvironmentValue applies the same rule to
// GOLEM_CONFIG_DIR, which bypasses SetConfigDir.
func TestDefaultConfigDir_NormalizesTheEnvironmentValue(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := filepath.Join(t.TempDir(), "golem")
	t.Setenv(EnvConfigDir, dir+"/")
	if got := DefaultConfigDir(); got != dir {
		t.Errorf("DefaultConfigDir() = %q, want %q", got, dir)
	}
}

// TestInitConfig_CarriesClustersIntoAFreshDestination guards the directory
// migration: switching to a directory that has no config.yaml yet must seed it
// from the state in hand, not from defaults, or the user's clusters are lost
// the moment /etc/golem becomes preferred.
func TestInitConfig_CarriesClustersIntoAFreshDestination(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	base := t.TempDir()
	first := filepath.Join(base, "user")
	second := filepath.Join(base, "system")
	for _, d := range []string{first, second} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	userAdded := "clusters:\n  user-added:\n    kube-context: user-added\n    registries: [reg.example.com:5000]\n"
	if err := os.WriteFile(filepath.Join(first, configFileName), []byte(userAdded), 0600); err != nil {
		t.Fatalf("write fallback config: %v", err)
	}

	SetConfigDir(first)
	InitConfig()
	if _, ok := viper.GetStringMap(keyClusters)["user-added"]; !ok {
		t.Fatalf("fallback config was not loaded; clusters = %v", viper.GetStringMap(keyClusters))
	}

	SetConfigDir(second)
	InitConfig()

	if _, ok := viper.GetStringMap(keyClusters)["user-added"]; !ok {
		t.Errorf("user-added cluster lost across the switch; clusters = %v", viper.GetStringMap(keyClusters))
	}
	raw, err := os.ReadFile(filepath.Join(second, configFileName))
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	if !strings.Contains(string(raw), "user-added") {
		t.Errorf("destination was seeded from defaults instead of the previous directory:\n%s", raw)
	}
}

// TestConfigHasSecrets_ScansEverySection guards the fail-closed promise of the
// fragment matching: a credential added outside `clusters` must still force
// config.yaml to 0600.
func TestConfigHasSecrets_ScansEverySection(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want bool
	}{
		{
			name: "cluster password",
			yaml: "clusters:\n  a:\n    password: hunter2\n",
			want: true,
		},
		{
			name: "top-level token",
			yaml: "api-token: abcdef\n",
			want: true,
		},
		{
			name: "nested credential outside clusters",
			yaml: "remote:\n  s3:\n    secret-key: abcdef\n",
			want: true,
		},
		{
			name: "empty secret is not a secret",
			yaml: "api-token: \"\"\n",
			want: false,
		},
		{
			name: "no secrets anywhere",
			yaml: "clusters:\n  a:\n    kube-context: a\nactive-cluster: a\n",
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(tt.yaml), 0600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			SetConfigDir(dir)
			InitConfig()

			if got := configHasSecrets(); got != tt.want {
				t.Errorf("configHasSecrets() = %v, want %v (settings %v)", got, tt.want, viper.AllSettings())
			}
		})
	}
}

// TestSetInvocationOverride_IsNotPersisted pins the reason overrides stay out
// of viper: a --no-sudo run that writes configuration must not record
// use-sudo: false in the file it writes.
func TestSetInvocationOverride_IsNotPersisted(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	SetConfigDir(dir)
	InitConfig()

	SetInvocationOverride("use-sudo", false)
	if UseSudo() {
		t.Fatal("UseSudo() = true, want the invocation override to win")
	}

	path := filepath.Join(dir, configFileName)
	if err := viper.WriteConfigAs(path); err != nil {
		t.Fatalf("WriteConfigAs: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(raw), "use-sudo: false") {
		t.Errorf("--no-sudo was persisted into config.yaml:\n%s", raw)
	}

	// The override is still a per-process fact; a directory switch must not
	// lose it either.
	SetConfigDir(t.TempDir())
	InitConfig()
	if UseSudo() {
		t.Error("UseSudo() = true after a config directory switch, want the override to survive")
	}
}

// TestBindAndReadConfigFile_CarriedStateLosesToTheDestinationFile pins the rule
// that settles the directory switch: state carried from the previous directory
// only survives when it is the thing being seeded. Any config.yaml already at
// the destination wins, readable or not — deciding that from the read rather
// than from an earlier stat is what closes the window in which another Golem
// creates the file in between.
func TestBindAndReadConfigFile_CarriedStateLosesToTheDestinationFile(t *testing.T) {
	tests := []struct {
		name        string
		destination string
		wantCarried bool
	}{
		{
			name:        "no file at the destination is the migration the carry exists for",
			destination: "",
			wantCarried: true,
		},
		{
			name:        "a readable file at the destination wins",
			destination: "clusters:\n  destination:\n    kube-context: x\n",
			wantCarried: false,
		},
		{
			name:        "a file that cannot be parsed still wins, so nothing writes over it",
			destination: "clusters:\n\tnot: yaml\n  at all\n",
			wantCarried: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			dir := t.TempDir()
			if tt.destination != "" {
				if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(tt.destination), 0600); err != nil {
					t.Fatalf("write config: %v", err)
				}
			}

			loadedConfigDir = t.TempDir()
			configDir = dir
			viper.Set(keyClusters, map[string]any{"carried": map[string]any{}})

			_ = bindAndReadConfigFile(true)

			_, carried := viper.GetStringMap(keyClusters)["carried"]
			if carried != tt.wantCarried {
				t.Errorf("carried cluster present = %v, want %v", carried, tt.wantCarried)
			}
			if got := viper.ConfigFileUsed(); got != filepath.Join(dir, configFileName) {
				t.Errorf("ConfigFileUsed() = %q, want the destination file", got)
			}
		})
	}
}

// TestMakeConfigDir_AppliesTheModeDespiteTheUmask covers the shared directory's
// promise: MkdirAll runs the mode through the process umask, so a hardened
// umask would otherwise leave /etc/golem at 0700 and lock every other user out
// of the clusters and plugins it exists to share.
func TestMakeConfigDir_AppliesTheModeDespiteTheUmask(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })

	dir := filepath.Join(t.TempDir(), "golem")
	t.Cleanup(OverrideSystemConfigDir(dir))

	if err := makeConfigDir(dir); err != nil {
		t.Fatalf("makeConfigDir: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got, want := info.Mode().Perm(), configDirMode(dir); got != want {
		t.Errorf("mode = %#o, want %#o", got, want)
	}
}

// TestMakeConfigDir_LeavesAnExistingDirectoryAlone keeps a deliberately
// tightened directory as its administrator left it.
func TestMakeConfigDir_LeavesAnExistingDirectoryAlone(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := filepath.Join(t.TempDir(), "golem")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if err := makeConfigDir(dir); err != nil {
		t.Fatalf("makeConfigDir: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o750 {
		t.Errorf("mode = %#o, want the existing 0750 to be preserved", got)
	}
}

// TestSeedConfigFile_DoesNotClobberAConcurrentWriter pins the create-only
// contract: the seed runs after a failed read, and another Golem process may
// have created config.yaml in between. Overwriting it would discard that
// process's configuration.
func TestSeedConfigFile_DoesNotClobberAConcurrentWriter(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	path := filepath.Join(t.TempDir(), configFileName)
	existing := "clusters:\n  written-by-someone-else:\n    kube-context: x\n"
	if err := os.WriteFile(path, []byte(existing), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if err := seedConfigFile(path); err == nil {
		t.Fatal("seedConfigFile() error = nil, want the existing file to be refused")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(raw) != existing {
		t.Errorf("existing config was overwritten:\n%s", raw)
	}
}

// TestSeedConfigFile_CreatesWithTheFinalMode covers the other half: the file
// must never exist world-readable while it holds a secret, so the mode is
// chosen at creation rather than fixed up afterwards.
func TestSeedConfigFile_CreatesWithTheFinalMode(t *testing.T) {
	tests := []struct {
		name     string
		clusters map[string]any
		want     os.FileMode
	}{
		{name: "no secrets", want: defaultConfigFileMode},
		{
			name:     "carries a cluster password",
			clusters: map[string]any{"a": map[string]any{"password": "hunter2"}},
			want:     secretConfigFileMode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			if tt.clusters != nil {
				viper.Set(keyClusters, tt.clusters)
			}

			path := filepath.Join(t.TempDir(), configFileName)
			if err := seedConfigFile(path); err != nil {
				t.Fatalf("seedConfigFile() error = %v", err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if got := info.Mode().Perm(); got != tt.want {
				t.Errorf("mode = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestSeedOrLoadConcurrentConfigFile_LoadsTheFileThatWon covers the race the
// exclusive seed exists to detect: another Golem process created config.yaml
// between this process's failed read and its write. That file is
// authoritative, and the state in hand — assembled for an empty destination —
// must not be written over it by a later repair pass.
func TestSeedOrLoadConcurrentConfigFile_LoadsTheFileThatWon(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	path := filepath.Join(dir, configFileName)
	configDir = dir

	// State carried from the previous directory, which must not win.
	registerDefaults()
	viper.Set(keyClusters, map[string]any{"carried": map[string]any{}})

	theirs := "clusters:\n  written-by-someone-else:\n    kube-context: x\n"
	if err := os.WriteFile(path, []byte(theirs), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if err := seedOrLoadConcurrentConfigFile(path, os.ErrNotExist); err != nil {
		t.Fatalf("seedOrLoadConcurrentConfigFile() error = %v", err)
	}

	clusters := viper.GetStringMap(keyClusters)
	if _, ok := clusters["written-by-someone-else"]; !ok {
		t.Errorf("the concurrent process's config was not loaded; clusters = %v", clusters)
	}
	if _, ok := clusters["carried"]; ok {
		t.Errorf("carried state survived and would overwrite the concurrent config; clusters = %v", clusters)
	}
	// Defaults must come back with it, or every later read falls off a cliff.
	if !viper.GetBool("use-sudo") {
		t.Error("defaults were not re-registered after the reload")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(raw) != theirs {
		t.Errorf("the concurrent process's file was modified:\n%s", raw)
	}
}

// TestSeedOrLoadConcurrentConfigFile_MarksTheTargetUnusable covers the other
// seed failure: when config.yaml can neither be read nor created, the repair
// passes must not run, because they write the configuration back out.
func TestSeedOrLoadConcurrentConfigFile_MarksTheTargetUnusable(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	// A parent that does not exist fails the create with something other than
	// "already exists".
	path := filepath.Join(t.TempDir(), "missing", configFileName)

	err := seedOrLoadConcurrentConfigFile(path, os.ErrNotExist)
	if !errors.Is(err, errConfigFileUnusable) {
		t.Fatalf("error = %v, want it to wrap errConfigFileUnusable", err)
	}
}

// TestSeedConfigFile_IsAtomic pins the publication step: the destination must
// never be observable empty or with the wrong permissions, because a second
// Golem process starting in that window would read it successfully, never
// reach the EEXIST path, and start writing to it.
func TestSeedConfigFile_IsAtomic(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	registerDefaults()
	viper.Set(keyClusters, map[string]any{"a": map[string]any{"password": "hunter2"}})

	dir := t.TempDir()
	path := filepath.Join(dir, configFileName)
	if err := seedConfigFile(path); err != nil {
		t.Fatalf("seedConfigFile() error = %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() == 0 {
		t.Error("the published config is empty")
	}
	if got := info.Mode().Perm(); got != secretConfigFileMode {
		t.Errorf("mode = %v, want %v", got, secretConfigFileMode)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != configFileName {
			t.Errorf("staging file was left behind: %s", e.Name())
		}
	}

	// Viper must still be pointed at the destination, not at the staging file.
	if got := viper.ConfigFileUsed(); got != path {
		t.Errorf("viper.ConfigFileUsed() = %q, want %q", got, path)
	}
}

// TestInitConfig_NeverWritesOverAnUnreadableConfigFile pins the rule that
// protects a user's file from a typo in it: when config.yaml exists but cannot
// be parsed its contents are unknown, so the repair passes must not populate
// viper from defaults and write the result straight over it. The file is still
// hardened, because an unreadable file is exactly as likely to hold a plaintext
// password as a readable one.
func TestInitConfig_NeverWritesOverAnUnreadableConfigFile(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	dir := t.TempDir()
	path := filepath.Join(dir, configFileName)
	malformed := "clusters:\n\tqa1225:\n  broken: [\n"
	if err := os.WriteFile(path, []byte(malformed), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Cleanup(OverrideConfigDir(dir))
	loadedConfigDir = ""
	configDir = dir

	InitConfig()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(raw) != malformed {
		t.Errorf("config file was rewritten:\ngot:\n%s\nwant:\n%s", raw, malformed)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if got := info.Mode().Perm(); got != secretConfigFileMode {
		t.Errorf("mode = %#o, want the file hardened to %#o", got, secretConfigFileMode)
	}
}

func TestPullPushRegistry_UnsetByDefault(t *testing.T) {
	tests := []struct {
		name string
		init bool
	}{
		{name: "after InitConfig seeds a config", init: true},
		{name: "without InitConfig"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			if tt.init {
				configDir = filepath.Join(t.TempDir(), ".golem")
				if err := InitConfig(); err != nil {
					t.Fatalf("InitConfig() = %v", err)
				}
			}

			if got := PullRegistry(); got != "" {
				t.Errorf("PullRegistry() = %q, want none", got)
			}
			if got := PushRegistry(); got != "" {
				t.Errorf("PushRegistry() = %q, want none", got)
			}
		})
	}
}

func TestPullPushRegistry_RespectUserOverride(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(configDir, "config.yaml")
	cfg := "registries:\n  pull: ghcr.io\n  push: ghcr.io/example\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}

	InitConfig()

	if got := PullRegistry(); got != "ghcr.io" {
		t.Errorf("PullRegistry() = %q, want %q", got, "ghcr.io")
	}
	if got := PushRegistry(); got != "ghcr.io/example" {
		t.Errorf("PushRegistry() = %q, want %q", got, "ghcr.io/example")
	}
}

func TestCompletionFile_DefaultUnderConfigDir(t *testing.T) {
	resetViper()

	tmp := t.TempDir()
	configDir = filepath.Join(tmp, "golem")

	InitConfig()

	got := CompletionFile()
	want := filepath.Join(configDir, "gol.completion")
	if got != want {
		t.Errorf("CompletionFile() = %q, want %q", got, want)
	}
}

func TestEffectiveConfigDir_ExistingReadOnlyXDGNotRedirected(t *testing.T) {
	orig := goosFn
	goosFn = func() string { return "linux" }
	t.Cleanup(func() { goosFn = orig })
	xdg := t.TempDir()
	dir := filepath.Join(xdg, xdgDirName)
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv(EnvConfigDir, "")
	configDirExplicit = false
	if got := effectiveDefaultConfigDir(); got != dir {
		t.Errorf("effectiveDefaultConfigDir() = %q, want %q", got, dir)
	}
}

func TestEffectiveConfigDir_UnwritableXDGFallsBack(t *testing.T) {
	tests := []struct {
		name     string
		goos     string
		unusable bool
		envDir   bool
		want     func(xdg, home, env string) string
	}{
		{"linux writable xdg", "linux", false, false, func(x, _, _ string) string { return filepath.Join(x, xdgDirName) }},
		{"linux unwritable xdg", "linux", true, false, func(_, h, _ string) string { return filepath.Join(h, ".config", xdgDirName) }},
		{"darwin ignores xdg", "darwin", true, false, func(_, h, _ string) string { return filepath.Join(h, userConfigDirName) }},
		{"explicit env never redirected", "linux", true, true, func(_, _, e string) string { return e }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := goosFn
			goosFn = func() string { return tt.goos }
			t.Cleanup(func() { goosFn = orig })
			xdg := t.TempDir()
			if tt.unusable {
				// A regular file makes <xdg>/golem uncreatable even for root.
				xdg = filepath.Join(xdg, "not-a-dir")
				if err := os.WriteFile(xdg, nil, 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
			}
			home := t.TempDir()
			env := ""
			if tt.envDir {
				env = filepath.Join(t.TempDir(), "explicit")
			}
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", xdg)
			t.Setenv(EnvConfigDir, env)
			configDirExplicit = false
			want := tt.want(xdg, home, env)
			if got := effectiveDefaultConfigDir(); got != want {
				t.Errorf("effectiveDefaultConfigDir() = %q, want %q", got, want)
			}
			if _, err := os.Stat(want); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("resolver created %s (stat err %v)", want, err)
			}
		})
	}
}

func TestDirUsable(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		dir  string
		want bool
	}{
		{"existing dir", root, true},
		{"missing under writable parent", filepath.Join(root, "a", "b"), true},
		{"under a regular file", filepath.Join(file, "x"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := dirUsable(tt.dir); got != tt.want {
				t.Errorf("dirUsable(%q) = %v, want %v", tt.dir, got, tt.want)
			}
		})
	}
}

// A root-created 0700 directory (a CI runner's /opt/config/golem after a
// root run) is neither listable nor traversable for another uid, so the
// writable home fallback must be chosen; a read-only directory stays usable.
func TestDirUsable_PermissionModes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not restrict root")
	}
	tests := []struct {
		name string
		mode os.FileMode
		want bool
	}{
		{"read-only", 0o500, true},
		{"no access (root-owned 0700 seen by another uid)", 0o000, false},
		{"write-only", 0o300, false},
		{"read without search", 0o400, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "golem")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, tt.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			if got := dirUsable(dir); got != tt.want {
				t.Errorf("dirUsable(mode %o) = %v, want %v", tt.mode, got, tt.want)
			}
		})
	}
}

// A "~/" completion-file, as the documentation writes it, names a file under
// HOME rather than a directory called "~".
func TestCompletionFile_ExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tests := []struct{ name, value, want string }{
		{name: "tilde", value: "~/x/comp.sh", want: filepath.Join(home, "x", "comp.sh")},
		{name: "absolute", value: "/x/comp.sh", want: "/x/comp.sh"},
		{name: "another user", value: "~other/comp.sh", want: "~other/comp.sh"},
		{name: "empty", value: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			viper.Set(keyCompletionFile, tt.value)
			if got := CompletionFile(); got != tt.want {
				t.Errorf("CompletionFile() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompletionFile_WithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	resetViper()
	t.Cleanup(resetViper)
	viper.Set(keyCompletionFile, "~/comp.sh")
	if got := CompletionFile(); got != "~/comp.sh" {
		t.Errorf("CompletionFile() = %q, want the value unchanged", got)
	}
}
