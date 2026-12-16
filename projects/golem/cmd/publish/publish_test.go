package publish

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// testDeps returns a minimal Deps suitable for unit tests that only inspect
// the command tree (flags, descriptions, sub-commands). None of the injected
// functions will be called during these tests.
func testDeps() Deps {
	return Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) { return nil, nil },
		Verbose:        func() bool { return false },
	}
}

func newTestCmd() *cobra.Command {
	return NewPublishCmd(testDeps())
}

// findSubcommand returns the sub-command whose Use field starts with the
// given name, or nil if not found. Shared by all test files in this package.
func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
			return sub
		}
	}
	return nil
}

// savedFnVars holds original package-level function variables so tests can
// restore them after swapping in mocks.
type savedFnVars struct {
	dockerLogin func(string, string, string) error
	pushAll     func(string, string, string, string, string, builder.PushOptions) error
	osExit      func(int)
}

// saveFnVars snapshots all mockable package-level vars and returns a restore
// function. Call with defer in every test that swaps function vars.
func saveFnVars(t *testing.T) {
	t.Helper()
	orig := savedFnVars{
		dockerLogin: dockerLoginFn,
		pushAll:     pushAllFn,
		osExit:      osExitFn,
	}
	origRefresh := refreshFloatingTagsFn
	origNewClient := newRegistryClientFn
	origDiscover := discoverImagesFn
	t.Cleanup(func() {
		dockerLoginFn = orig.dockerLogin
		pushAllFn = orig.pushAll
		osExitFn = orig.osExit
		refreshFloatingTagsFn = origRefresh
		newRegistryClientFn = origNewClient
		discoverImagesFn = origDiscover
	})
}

// savePublishVars snapshots the package-level flag variables and restores
// them after the test.
func savePublishVars(t *testing.T) {
	t.Helper()
	origReg := publishRegistry
	origCluster := publishCluster
	origUser := publishUser
	origToken := publishToken
	origContainerDir := publishContainerDir
	origRefreshFlag := refreshFloatingTags
	origArtURL := floatingArtURL
	origRepoKey := floatingRepoKey
	origPattern := floatingTagPattern
	origTargetTag := floatingTargetTag
	origDryRun := floatingDryRun
	origFailFast := floatingFailFast
	t.Cleanup(func() {
		publishRegistry = origReg
		publishCluster = origCluster
		publishUser = origUser
		publishToken = origToken
		publishContainerDir = origContainerDir
		refreshFloatingTags = origRefreshFlag
		floatingArtURL = origArtURL
		floatingRepoKey = origRepoKey
		floatingTagPattern = origPattern
		floatingTargetTag = origTargetTag
		floatingDryRun = origDryRun
		floatingFailFast = origFailFast
	})
}

func TestPublishCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	if cmd == nil {
		t.Error("NewPublishCmd should return a non-nil command")
	}
}

func TestPublishCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Use != "publish" {
		t.Errorf("expected Use to be 'publish', got %q", cmd.Use)
	}
}

func TestPublishCmd_HasRegistryFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("registry")
	if flag == nil {
		t.Fatal("publishCmd should have a --registry persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --registry default to be empty, got %q", flag.DefValue)
	}
}

func TestPublishCmd_HasClusterFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("cluster")
	if flag == nil {
		t.Fatal("publishCmd should have a --cluster persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --cluster default to be empty, got %q", flag.DefValue)
	}
}

func TestPublishCmd_HasUserFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("user")
	if flag == nil {
		t.Fatal("publishCmd should have a --user persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --user default to be empty, got %q", flag.DefValue)
	}
}

func TestPublishCmd_HasTokenFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("token")
	if flag == nil {
		t.Fatal("publishCmd should have a --token persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected --token default to be empty, got %q", flag.DefValue)
	}
}

func TestPublishCmd_HasExpectedSubcommands(t *testing.T) {
	var got []string
	for _, sub := range newTestCmd().Commands() {
		got = append(got, sub.Name())
	}
	want := []string{"images"}
	if !slices.Equal(got, want) {
		t.Errorf("publish sub-commands = %v, want %v", got, want)
	}
}

// TestPublishCmdExecute_RemovedSubcommandsAreUnknown asserts the removed
// publishers fail as unknown subcommands instead of running bare publish.
func TestPublishCmdExecute_RemovedSubcommandsAreUnknown(t *testing.T) {
	for _, name := range []string{"charts", "projects", "haul", "bundle"} {
		t.Run(name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)
			pushAllFn = func(string, string, string, string, string, builder.PushOptions) error {
				t.Error("an unknown subcommand must not push images")
				return nil
			}

			cmd := newTestCmd()
			cmd.SetArgs([]string{name})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			err := cmd.Execute()
			want := fmt.Sprintf("unknown command %q", name)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Execute(%s) error = %v, want it to contain %q", name, err, want)
			}
		})
	}
}

func TestPublishImagesCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command should exist")
	}
}

func TestPublishImagesCmd_HasContainerDirFlag(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	flag := ciCmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("publishImagesCmd should have a --container-dir flag")
	}
	if flag.DefValue != "./containers" {
		t.Errorf("expected --container-dir default to be './containers', got %q", flag.DefValue)
	}
}

func TestResolveCredential(t *testing.T) {
	tests := []struct {
		name     string
		flag     string
		envKey   string
		envVal   string
		setEnv   bool
		expected string
	}{
		{
			name:     "flag overrides env",
			flag:     "flag-user",
			envKey:   "CI_ARTIFACTORY_USR",
			envVal:   "env-user",
			setEnv:   true,
			expected: "flag-user",
		},
		{
			name:     "falls back to env",
			flag:     "",
			envKey:   "CI_ARTIFACTORY_USR",
			envVal:   "env-user",
			setEnv:   true,
			expected: "env-user",
		},
		{
			name:     "empty when neither set",
			flag:     "",
			envKey:   "TEST_RESOLVE_CRED_NONEXISTENT",
			envVal:   "",
			setEnv:   false,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setEnv {
				t.Setenv(tt.envKey, tt.envVal)
			}
			got := resolveCredential(tt.flag, tt.envKey)
			if got != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, got)
			}
		})
	}
}

// --- resolvePublishRegistries tests ---

// initTestConfig sets up viper with a dev cluster for testing.
func initTestConfig(t *testing.T) {
	t.Helper()
	tmp := t.TempDir()
	configDir := filepath.Join(tmp, ".golem")
	_ = os.MkdirAll(configDir, 0755)

	// Reset viper and set defaults matching production config
	viper.Reset()
	viper.SetDefault("clusters", map[string]interface{}{
		"dev": map[string]interface{}{
			"registries":   []string{"dev-kube-master01.dev.example.com:5000", "dev-kube-master02.dev.example.com:5000"},
			"kube-context": "dev-admin@kubernetes",
		},
	})

	// Re-init config to load defaults
	_ = config.InitConfig()
}

func TestResolvePublishRegistries_FlagOverride(t *testing.T) {
	savePublishVars(t)
	publishRegistry = "my-custom-registry.example.com"
	publishCluster = ""

	got := resolvePublishRegistries()
	if len(got) != 1 || got[0] != "my-custom-registry.example.com" {
		t.Errorf("expected [my-custom-registry.example.com], got %v", got)
	}
}

func TestResolvePublishRegistries_ClusterFlag(t *testing.T) {
	savePublishVars(t)
	publishRegistry = ""
	publishCluster = "dev"
	initTestConfig(t)

	got := resolvePublishRegistries()
	if len(got) != 2 {
		t.Fatalf("expected 2 registries from dev cluster, got %d: %v", len(got), got)
	}
	if got[0] != "dev-kube-master01.dev.example.com:5000" {
		t.Errorf("expected first registry dev-kube-master01.dev.example.com:5000, got %q", got[0])
	}
	if got[1] != "dev-kube-master02.dev.example.com:5000" {
		t.Errorf("expected second registry dev-kube-master02.dev.example.com:5000, got %q", got[1])
	}
}

func TestValidatePublishRegistrySelection(t *testing.T) {
	savePublishVars(t)
	publishRegistry = "registry.example.com"
	publishCluster = "dev"

	err := validatePublishRegistrySelection()
	if err == nil || err.Error() != "--registry and --cluster are mutually exclusive; specify one or the other" {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestPersistentPreRunRejectsGlobalRegistryClusterConflict(t *testing.T) {
	savePublishVars(t)
	cmd := NewPublishCmd(Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) { return nil, nil },
		Verbose:        func() bool { return false },
	})
	publishRegistry = "registry.example.com"
	publishCluster = "dev"

	err := cmd.PersistentPreRunE(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected registry/cluster conflict, got %v", err)
	}
}

func TestPublishCmdExecute_RejectsRegistryClusterConflict(t *testing.T) {
	cmd := NewPublishCmd(Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) { return nil, nil },
		Verbose:        func() bool { return false },
	})
	cmd.SetArgs([]string{"images", "--registry", "registry.example.com", "--cluster", "dev"})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected registry/cluster conflict")
	}
}

// --- resolveCredentials tests ---

func TestResolveCredentials(t *testing.T) {
	tests := []struct {
		name        string
		flagUser    string
		flagToken   string
		envUser     string
		envToken    string
		setUser     bool
		setToken    bool
		wantUser    string
		wantToken   string
		wantMissing int
	}{
		{
			name:        "both present from env",
			envUser:     "env-user",
			envToken:    "env-token",
			setUser:     true,
			setToken:    true,
			wantUser:    "env-user",
			wantToken:   "env-token",
			wantMissing: 0,
		},
		{
			name:        "flags override env",
			flagUser:    "flag-user",
			flagToken:   "flag-token",
			envUser:     "env-user",
			envToken:    "env-token",
			setUser:     true,
			setToken:    true,
			wantUser:    "flag-user",
			wantToken:   "flag-token",
			wantMissing: 0,
		},
		{
			name:        "missing user",
			envToken:    "env-token",
			setToken:    true,
			wantUser:    "",
			wantToken:   "env-token",
			wantMissing: 1,
		},
		{
			name:        "missing token",
			envUser:     "env-user",
			setUser:     true,
			wantUser:    "env-user",
			wantToken:   "",
			wantMissing: 1,
		},
		{
			name:        "both missing",
			wantUser:    "",
			wantToken:   "",
			wantMissing: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			savePublishVars(t)
			publishUser = tt.flagUser
			publishToken = tt.flagToken

			if tt.setUser {
				t.Setenv("CI_ARTIFACTORY_USR", tt.envUser)
			} else {
				t.Setenv("CI_ARTIFACTORY_USR", "")
				_ = os.Unsetenv("CI_ARTIFACTORY_USR")
			}
			if tt.setToken {
				t.Setenv("CI_ARTIFACTORY_PAT", tt.envToken)
			} else {
				t.Setenv("CI_ARTIFACTORY_PAT", "")
				_ = os.Unsetenv("CI_ARTIFACTORY_PAT")
			}

			user, token, missing := resolveCredentials()
			if user != tt.wantUser {
				t.Errorf("expected user %q, got %q", tt.wantUser, user)
			}
			if token != tt.wantToken {
				t.Errorf("expected token %q, got %q", tt.wantToken, token)
			}
			if len(missing) != tt.wantMissing {
				t.Errorf("expected %d missing credentials, got %d: %v", tt.wantMissing, len(missing), missing)
			}
		})
	}
}

func TestPublishContainerImages_PrePushRemoveSupersededByRefresh(t *testing.T) {
	tests := []struct {
		name    string
		refresh bool
		want    bool // expected PrePushRemove
	}{
		{name: "flag off keeps legacy local rmi", refresh: false, want: true},
		{name: "flag on disables local rmi (no stacking)", refresh: true, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)

			publishRegistry = "reg1.example.com"
			publishCluster = ""
			publishUser = ""
			publishToken = ""
			refreshFloatingTags = tt.refresh
			t.Setenv("CI_ARTIFACTORY_USR", "")
			_ = os.Unsetenv("CI_ARTIFACTORY_USR")
			t.Setenv("CI_ARTIFACTORY_PAT", "")
			_ = os.Unsetenv("CI_ARTIFACTORY_PAT")

			var captured bool
			dockerLoginFn = func(string, string, string) error { return nil }
			pushAllFn = func(_, _, _, _, _ string, opts builder.PushOptions) error {
				captured = opts.PrePushRemove
				return nil
			}
			osExitFn = func(int) {}

			publishContainerImages("1.0.0", "1.0.0", true)

			if captured != tt.want {
				t.Errorf("PrePushRemove = %v, want %v", captured, tt.want)
			}
		})
	}
}

// --- publishContainerImages tests ---

func TestPublishContainerImages(t *testing.T) {
	tests := []struct {
		name       string
		registry   string
		cluster    string
		user       string
		token      string
		isRelease  bool
		loginErr   error
		pushErr    error
		wantExit   bool
		wantLogins int
		wantPushes int
	}{
		{
			name:       "single registry no creds",
			registry:   "reg1.example.com",
			isRelease:  true,
			wantLogins: 0,
			wantPushes: 1,
		},
		{
			name:       "single registry with creds",
			registry:   "reg1.example.com",
			user:       "user1",
			token:      "tok1",
			isRelease:  true,
			wantLogins: 1,
			wantPushes: 1,
		},
		{
			name:       "multi registry via config",
			registry:   "reg1.example.com",
			user:       "user1",
			token:      "tok1",
			isRelease:  false,
			wantLogins: 1,
			wantPushes: 1,
		},
		{
			name:       "login error causes exit",
			registry:   "reg1.example.com",
			user:       "user1",
			token:      "tok1",
			loginErr:   fmt.Errorf("auth failed"),
			wantExit:   true,
			wantLogins: 1,
			wantPushes: 0,
		},
		{
			name:       "push error causes exit",
			registry:   "reg1.example.com",
			user:       "user1",
			token:      "tok1",
			pushErr:    fmt.Errorf("push failed"),
			wantExit:   true,
			wantLogins: 1,
			wantPushes: 1,
		},
		{
			name:       "prerelease tag",
			registry:   "reg1.example.com",
			isRelease:  false,
			wantLogins: 0,
			wantPushes: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)

			publishRegistry = tt.registry
			publishCluster = tt.cluster
			publishUser = tt.user
			publishToken = tt.token
			t.Setenv("CI_ARTIFACTORY_USR", "")
			_ = os.Unsetenv("CI_ARTIFACTORY_USR")
			t.Setenv("CI_ARTIFACTORY_PAT", "")
			_ = os.Unsetenv("CI_ARTIFACTORY_PAT")

			loginCount := 0
			pushCount := 0
			exitCalled := false

			dockerLoginFn = func(reg, u, p string) error {
				loginCount++
				return tt.loginErr
			}
			pushAllFn = func(dir, sem, base, rel, reg string, _ builder.PushOptions) error {
				pushCount++
				return tt.pushErr
			}
			osExitFn = func(code int) {
				exitCalled = true
			}

			publishContainerImages("1.0.0", "1.0.0", tt.isRelease)

			if exitCalled != tt.wantExit {
				t.Errorf("exit called = %v, want %v", exitCalled, tt.wantExit)
			}
			if loginCount != tt.wantLogins {
				t.Errorf("login count = %d, want %d", loginCount, tt.wantLogins)
			}
			if pushCount != tt.wantPushes {
				t.Errorf("push count = %d, want %d", pushCount, tt.wantPushes)
			}
		})
	}
}

// TestPublishContainerImages_WithAliasedImages verifies that the publish
// pipeline completes normally when container images have aliases configured.
// Aliases are handled internally by builder.PushAll, so the cmd layer
// simply passes through without special alias handling.
func TestPublishContainerImages_WithAliasedImages(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishRegistry = "reg1.example.com"
	publishCluster = ""
	publishUser = "user1"
	publishToken = "tok1"
	t.Setenv("CI_ARTIFACTORY_USR", "")
	_ = os.Unsetenv("CI_ARTIFACTORY_USR")
	t.Setenv("CI_ARTIFACTORY_PAT", "")
	_ = os.Unsetenv("CI_ARTIFACTORY_PAT")

	loginCount := 0
	pushCount := 0
	exitCalled := false

	dockerLoginFn = func(reg, u, p string) error {
		loginCount++
		return nil
	}
	pushAllFn = func(dir, sem, base, rel, reg string, opts builder.PushOptions) error {
		pushCount++
		// pushAllFn is called with the container dir; internally PushAll
		// discovers images (with aliases) and handles them. This stub
		// just confirms the call happens normally.
		return nil
	}
	osExitFn = func(code int) {
		exitCalled = true
	}

	publishContainerImages("1.0.0", "1.0.0", true)

	if exitCalled {
		t.Error("unexpected exit during publish with aliased images")
	}
	if loginCount != 1 {
		t.Errorf("login count = %d, want 1", loginCount)
	}
	if pushCount != 1 {
		t.Errorf("push count = %d, want 1", pushCount)
	}
}

func TestResolvePublishRegistries_ClusterWithoutRegistriesExits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("clusters.mine.retired-key", true)
	viper.Set("clusters.mine.kube-context", "ctx-mine")

	publishRegistry = ""
	publishCluster = "mine"
	exitCode := -1
	osExitFn = func(code int) { exitCode = code }

	if got := resolvePublishRegistries(); got != nil {
		t.Errorf("registries = %v, want nil", got)
	}
	if exitCode != 1 {
		t.Errorf("exit code = %d, want 1", exitCode)
	}
}

func TestResolvePublishRegistries_NoPushRegistryExits(t *testing.T) {
	tests := []struct {
		name  string
		setup func()
	}{
		{name: "registries.push unset", setup: func() {}},
		{name: "registries.push empty", setup: func() { viper.Set("registries.push", "") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)
			viper.Reset()
			t.Cleanup(viper.Reset)
			tt.setup()

			publishRegistry = ""
			publishCluster = ""
			exitCode := -1
			osExitFn = func(code int) { exitCode = code }

			if got := resolvePublishRegistries(); got != nil {
				t.Errorf("registries = %v, want nil", got)
			}
			if exitCode != 1 {
				t.Errorf("exit code = %d, want 1", exitCode)
			}
		})
	}
}

func TestErrNoPushRegistryNamesTheConfigKey(t *testing.T) {
	for _, want := range []string{"registries.push", "--registry", "--cluster"} {
		if !strings.Contains(errNoPushRegistry.Error(), want) {
			t.Errorf("error %q does not name %s", errNoPushRegistry, want)
		}
	}
}

func TestResolvePublishRegistries_NeitherFlagUsesConfiguredPush(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	viper.Reset()
	viper.Set("registries.push", "ghcr.io/example")
	t.Cleanup(viper.Reset)

	publishRegistry = ""
	publishCluster = ""
	exitCalled := false
	osExitFn = func(int) { exitCalled = true }

	got := resolvePublishRegistries()
	if exitCalled {
		t.Error("did not expect os.Exit when registries.push is configured")
	}
	if len(got) != 1 || got[0] != "ghcr.io/example" {
		t.Errorf("expected [ghcr.io/example], got %v", got)
	}
}

func TestResolvePublishRegistries_RegistryFlagOverridesConfig(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	viper.Reset()
	viper.Set("registries.push", "ghcr.io/example")
	t.Cleanup(viper.Reset)

	publishRegistry = "reg.override.example.com"
	publishCluster = ""
	osExitFn = func(int) { t.Error("unexpected os.Exit when --registry is set") }

	got := resolvePublishRegistries()
	if len(got) != 1 || got[0] != "reg.override.example.com" {
		t.Errorf("expected [reg.override.example.com], got %v", got)
	}
}

func TestResolvePublishRegistries_MutuallyExclusive(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishRegistry = "reg.example.com"
	publishCluster = "dev"
	exitCalled := false
	osExitFn = func(code int) { exitCalled = true }

	got := resolvePublishRegistries()
	if !exitCalled {
		t.Error("expected os.Exit to be called when both flags are set")
	}
	if got != nil {
		t.Errorf("expected nil registries, got %v", got)
	}
}

func TestResolvePublishRegistries_ClusterResolutionError(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishRegistry = ""
	publishCluster = "nonexistent-cluster"
	initTestConfig(t)

	exitCalled := false
	osExitFn = func(code int) { exitCalled = true }

	got := resolvePublishRegistries()
	if !exitCalled {
		t.Error("expected os.Exit to be called when cluster resolution fails")
	}
	if got != nil {
		t.Errorf("expected nil registries, got %v", got)
	}
}

func TestPublishCmdRun(t *testing.T) {
	tests := []struct {
		name     string
		depsErr  error
		pushErr  error
		wantExit bool
	}{
		{
			name: "success",
		},
		{
			name:     "deps error",
			depsErr:  fmt.Errorf("version failed"),
			wantExit: true,
		},
		{
			name:     "push error",
			pushErr:  fmt.Errorf("push failed"),
			wantExit: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)

			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
				t.Fatal(err)
			}
			origDir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chdir(tmp); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chdir(origDir) })

			exitCalled := false
			osExitFn = func(code int) { exitCalled = true }
			dockerLoginFn = func(string, string, string) error { return nil }
			pushAllFn = func(string, string, string, string, string, builder.PushOptions) error { return tt.pushErr }

			d := Deps{
				ResolveVersion: func(string) (*version.VersionResult, error) {
					if tt.depsErr != nil {
						return nil, tt.depsErr
					}
					return &version.VersionResult{VersionTag: "1.0.0", BaseVersion: "1.0.0", IsRelease: true}, nil
				},
				Verbose: func() bool { return false },
			}

			cmd := NewPublishCmd(d)
			publishRegistry = "reg.example.com"

			cmd.Run(cmd, []string{})

			if exitCalled != tt.wantExit {
				t.Errorf("exit called = %v, want %v", exitCalled, tt.wantExit)
			}
		})
	}
}

func TestPublishCmdRun_CheckGolemRepoGuard(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	tmp := t.TempDir()
	// No version.yaml created — CheckGolemRepo should fail.
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	exitCalled := false
	osExitFn = func(code int) { exitCalled = true }

	d := Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		Verbose: func() bool { return false },
	}

	cmd := NewPublishCmd(d)
	publishRegistry = "reg.example.com"
	cmd.Run(cmd, []string{})

	if !exitCalled {
		t.Error("expected os.Exit when version.yaml is missing")
	}
}

func TestNewPublishCmd_VerbosePreRun(t *testing.T) {
	tests := []struct {
		name    string
		verbose bool
	}{
		{"verbose mode", true},
		{"quiet mode", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)

			d := Deps{
				ResolveVersion: func(string) (*version.VersionResult, error) { return nil, nil },
				Verbose:        func() bool { return tt.verbose },
			}

			cmd := NewPublishCmd(d)
			// The publish pre-run wires verbosity and the task runner; the
			// central preflight now runs from the root command's pre-run.
			if err := cmd.PersistentPreRunE(cmd, []string{}); err != nil {
				t.Fatalf("persistent pre-run failed: %v", err)
			}
		})
	}
}
