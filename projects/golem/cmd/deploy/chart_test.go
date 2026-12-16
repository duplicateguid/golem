package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestChartCmd_Exists(t *testing.T) {
	cmd := newChartCmd()
	if cmd == nil {
		t.Fatal("newChartCmd should return a non-nil command")
	}
}

func TestChartCmd_UseField(t *testing.T) {
	cmd := newChartCmd()
	expected := "chart <name>"
	if cmd.Use != expected {
		t.Errorf("expected Use to be %q, got %q", expected, cmd.Use)
	}
}

func TestChartCmd_Args(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"zero args rejected", []string{}, true},
		{"one arg accepted", []string{"my-chart"}, false},
		{"two args rejected", []string{"a", "b"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newChartCmd()
			err := cmd.Args(cmd, tt.args)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for args %v, got nil", tt.args)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for args %v: %v", tt.args, err)
			}
		})
	}
}

func TestChartCmd_Flags(t *testing.T) {
	cmd := newChartCmd()

	if cmd.Flags().Lookup("overrides") != nil {
		t.Error("--overrides must not be registered: it was removed in favour of --profile")
	}

	timeoutFlag := cmd.Flags().Lookup("timeout")
	if timeoutFlag == nil {
		t.Fatal("should have --timeout flag")
	}
	if timeoutFlag.DefValue != "5m" {
		t.Errorf("expected --timeout default to be '5m', got %q", timeoutFlag.DefValue)
	}

	repoFlag := cmd.Flags().Lookup("repo")
	if repoFlag == nil {
		t.Fatal("should have --repo flag")
	}
	if repoFlag.DefValue != "" {
		t.Errorf("expected --repo default to be empty, got %q", repoFlag.DefValue)
	}

	versionFlag := cmd.Flags().Lookup("version")
	if versionFlag == nil {
		t.Fatal("should have --version flag")
	}
	if versionFlag.DefValue != "" {
		t.Errorf("expected --version default to be empty, got %q", versionFlag.DefValue)
	}

	namespaceFlag := cmd.Flags().Lookup("namespace")
	if namespaceFlag == nil {
		t.Fatal("should have --namespace flag")
	}
	if namespaceFlag.DefValue != "" {
		t.Errorf("expected --namespace default to be empty, got %q", namespaceFlag.DefValue)
	}
	if namespaceFlag.Shorthand != "n" {
		t.Errorf("expected --namespace shorthand to be 'n', got %q", namespaceFlag.Shorthand)
	}

	createNSFlag := cmd.Flags().Lookup("create-namespace")
	if createNSFlag == nil {
		t.Fatal("should have --create-namespace flag")
	}
	if createNSFlag.DefValue != "false" {
		t.Errorf("expected --create-namespace default to be 'false', got %q", createNSFlag.DefValue)
	}
}

func TestChartCmd_InheritsClusterFlag(t *testing.T) {
	cmd := NewDeployCmd(testDeps())
	chartCmd := findSubcommand(cmd, "chart")
	if chartCmd == nil {
		t.Fatal("chart sub-command not found")
	}
	flag := chartCmd.InheritedFlags().Lookup("cluster")
	if flag == nil {
		t.Error("should inherit --cluster from parent")
	}
}

// writeProfileFile creates chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml
// beneath root and returns its repo-relative, forward-slash path — the exact
// form Resolve reports and Helm receives as a -f argument.
//
// It also creates charts/<chart>/, so the file belongs to a known chart: a
// local deploy validates the whole override tree against charts/, and
// a fixture whose override file matches no chart would be a broken tree.
// Tests of a --repo chart, which is deliberately absent from charts/, write
// their override file with writeRepoChartOverride instead.
func writeProfileFile(t *testing.T, root, cluster, profileName, chart string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, chartsDirName, chart), 0o755); err != nil {
		t.Fatalf("failed to create chart dir: %v", err)
	}
	return writeRepoChartOverride(t, root, cluster, profileName, chart)
}

// writeRepoChartOverride creates an override file for chart without adding
// chart to charts/, the shape of a chart installed with 'deploy chart --repo'.
func writeRepoChartOverride(t *testing.T, root, cluster, profileName, chart string) string {
	t.Helper()
	rel := chartprofile.Dir(cluster, profileName) + "/" + chartprofile.FileName(chart)
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("failed to create profile dir: %v", err)
	}
	if err := os.WriteFile(abs, []byte("replicaCount: 1\n"), 0o644); err != nil {
		t.Fatalf("failed to write override file: %v", err)
	}
	return rel
}

// valuesArgs extracts the ordered -f/--values paths from a captured helm
// argument list. Order is the assertion that matters: Helm applies later files
// on top of earlier ones, so a correct set in the wrong order is a wrong deploy.
func valuesArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--values" {
			out = append(out, args[i+1])
		}
	}
	return out
}

func TestDeployHelmChart_Success(t *testing.T) {
	tests := []struct {
		name         string
		chartName    string
		timeout      string
		clusterName  string
		profile      string
		writeDefault bool
		writeProfile bool
		// writeProfileForOtherChart materialises the named profile directory
		// with an override belonging to a *different* chart. That is the state
		// "the profile exists and simply does not override this chart", which
		// must still resolve to the default layer alone — as distinct from
		// "the profile does not exist", which is now a hard error.
		writeProfileForOtherChart bool
		namespace                 string
		createNamespace           bool
		wantLayers                []string
		wantTimeout               string
		wantNamespace             string
		wantCreateNS              bool
	}{
		{
			name:        "cluster resolved",
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "staging",
			wantTimeout: "5m",
		},
		{
			name:        "no cluster resolved at all",
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "",
			wantTimeout: "5m",
		},
		{
			name:         "default layer only",
			chartName:    "my-app",
			timeout:      "5m",
			clusterName:  "dev",
			writeDefault: true,
			wantLayers:   []string{"default"},
			wantTimeout:  "5m",
		},
		{
			name:                      "profile exists but overrides a different chart",
			chartName:                 "my-app",
			timeout:                   "5m",
			clusterName:               "dev",
			profile:                   "qa-example-1",
			writeDefault:              true,
			writeProfileForOtherChart: true,
			wantLayers:                []string{"default"},
			wantTimeout:               "5m",
		},
		{
			name:         "profile layers on top of default, in order",
			chartName:    "my-app",
			timeout:      "5m",
			clusterName:  "dev",
			profile:      "qa-example-1",
			writeDefault: true,
			writeProfile: true,
			wantLayers:   []string{"default", "qa-example-1"},
			wantTimeout:  "5m",
		},
		{
			name:         "profile layer alone when no default exists",
			chartName:    "my-app",
			timeout:      "5m",
			clusterName:  "dev",
			profile:      "qa-example-1",
			writeProfile: true,
			wantLayers:   []string{"qa-example-1"},
			wantTimeout:  "5m",
		},
		{
			// A profile whose directory exists but holds nothing for this
			// chart, with no default layer either: zero -f arguments, and not
			// an error. The profile was found; it simply has no opinion here.
			name:                      "profile exists, overrides neither this chart nor a default",
			chartName:                 "my-app",
			timeout:                   "5m",
			clusterName:               "dev",
			profile:                   "qa-example-1",
			writeProfileForOtherChart: true,
			wantTimeout:               "5m",
		},
		{
			// --profile default is legal and idempotent: it names the layer
			// that is always applied anyway, so it must not double-apply.
			name:         "explicit default profile is idempotent",
			chartName:    "my-app",
			timeout:      "5m",
			clusterName:  "dev",
			profile:      chartprofile.DefaultProfile,
			writeDefault: true,
			wantLayers:   []string{"default"},
			wantTimeout:  "5m",
		},
		{
			name:        "custom timeout",
			chartName:   "my-app",
			timeout:     "10m",
			clusterName: "staging",
			wantTimeout: "10m",
		},
		{
			name:          "with namespace",
			chartName:     "my-app",
			timeout:       "5m",
			namespace:     "cert-infra",
			wantTimeout:   "5m",
			wantNamespace: "cert-infra",
		},
		{
			name:            "with namespace and create-namespace",
			chartName:       "my-app",
			timeout:         "5m",
			namespace:       "cert-infra",
			createNamespace: true,
			wantTimeout:     "5m",
			wantNamespace:   "cert-infra",
			wantCreateNS:    true,
		},
		{
			name:            "create-namespace without namespace",
			chartName:       "my-app",
			timeout:         "5m",
			createNamespace: true,
			wantTimeout:     "5m",
			wantCreateNS:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			var capturedArgs []string

			d := hcTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

			defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "test-ctx"}, nil
			})()
			defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
				capturedArgs = append([]string{name}, args...)
				return exec.Command("echo", "mock")
			})()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				return nil
			}))()

			var want []string
			if tt.writeDefault {
				writeProfileFile(t, tmpDir, tt.clusterName, chartprofile.DefaultProfile, tt.chartName)
			}
			if tt.writeProfile {
				writeProfileFile(t, tmpDir, tt.clusterName, tt.profile, tt.chartName)
			}
			if tt.writeProfileForOtherChart {
				writeProfileFile(t, tmpDir, tt.clusterName, tt.profile, "some-other-chart")
			}
			for _, layer := range tt.wantLayers {
				want = append(want, chartprofile.Dir(tt.clusterName, layer)+"/"+chartprofile.FileName(tt.chartName))
			}

			err := deployHelmChart(d, chartInstallOpts{
				chartName:       tt.chartName,
				timeout:         tt.timeout,
				profile:         tt.profile,
				clusterName:     tt.clusterName,
				namespace:       tt.namespace,
				createNamespace: tt.createNamespace,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			joined := strings.Join(capturedArgs, " ")

			if got := valuesArgs(capturedArgs); !slices.Equal(got, want) {
				t.Errorf("helm -f sequence = %v, want %v (args: %s)", got, want, joined)
			}

			// The kube-context follows the *resolved* cluster, so it is
			// expected exactly when one resolved. Deriving it here rather than
			// carrying a per-row flag is deliberate: the flag used to track
			// whether --cluster was typed, and a row could disagree with the
			// cluster it declared.
			if tt.clusterName != "" {
				if !contains(joined, "--kube-context test-ctx") {
					t.Errorf("expected --kube-context in helm args, got: %s", joined)
				}
			} else if contains(joined, "--kube-context") {
				t.Errorf("did not expect --kube-context in helm args, got: %s", joined)
			}

			expectedTimeout := "--timeout " + tt.wantTimeout
			if !contains(joined, expectedTimeout) {
				t.Errorf("expected %q in helm args, got: %s", expectedTimeout, joined)
			}

			if tt.wantNamespace != "" {
				expectedNS := "--namespace " + tt.wantNamespace
				if !contains(joined, expectedNS) {
					t.Errorf("expected %q in helm args, got: %s", expectedNS, joined)
				}
			} else if contains(joined, "--namespace") {
				t.Errorf("did not expect --namespace in helm args, got: %s", joined)
			}

			if tt.wantCreateNS {
				if !contains(joined, "--create-namespace") {
					t.Errorf("expected --create-namespace in helm args, got: %s", joined)
				}
			} else if contains(joined, "--create-namespace") {
				t.Errorf("did not expect --create-namespace in helm args, got: %s", joined)
			}
		})
	}
}

func TestDeployHelmChart_Errors(t *testing.T) {
	tests := []struct {
		name        string
		profile     string
		clusterName string
		verErr      error
		clusterErr  error
		runErr      error
		wantErr     string
	}{
		{
			name:        "version resolution error",
			clusterName: "test",
			verErr:      fmt.Errorf("git error"),
			wantErr:     "failed to compute version",
		},
		{
			name:        "cluster config error",
			clusterName: "test",
			clusterErr:  fmt.Errorf("cluster not found"),
			wantErr:     "cluster configuration error",
		},
		{
			name:        "helm execution error",
			clusterName: "test",
			runErr:      fmt.Errorf("helm upgrade failed"),
			wantErr:     "helm upgrade failed",
		},
		{
			// A profile cannot be resolved without a cluster to resolve it
			// under. Silently ignoring the flag would deploy default values
			// while the user believes a profile was applied.
			name:        "profile named with no cluster",
			profile:     "qa-example-1",
			clusterName: "",
			wantErr:     "cannot resolve profile",
		},
		{
			name:        "profile name that is not a single path segment",
			profile:     "../escape",
			clusterName: "test",
			wantErr:     "must be a single path segment",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vr := &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}
			if tt.verErr != nil {
				vr = nil
			}
			d := hcTestDeps(vr, tt.verErr)
			tmpDir := t.TempDir()

			defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				if tt.clusterErr != nil {
					return nil, tt.clusterErr
				}
				return &config.ClusterConfig{KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
				return exec.Command("echo", "mock")
			})()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				return tt.runErr
			}))()

			err := deployHelmChart(d, chartInstallOpts{
				chartName:   "my-app",
				timeout:     "5m",
				profile:     tt.profile,
				clusterName: tt.clusterName,
			})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestDeployHelmChartFromRepo_Success(t *testing.T) {
	tests := []struct {
		name            string
		chartName       string
		repo            string
		version         string
		profile         string
		timeout         string
		clusterName     string
		writeDefault    bool
		writeProfile    bool
		namespace       string
		createNamespace bool
		wantKubeContext bool
		wantLayers      []string
		wantRegistry    bool
		wantNamespace   string
		wantCreateNS    bool
		wantHelmCalls   int
	}{
		{
			name:          "basic repo deploy",
			chartName:     "collab-api",
			repo:          "artifactory",
			version:       "1.0.0-alpha.22.hdb0084b8",
			timeout:       "5m",
			clusterName:   "dev",
			wantRegistry:  true,
			wantHelmCalls: 2,
		},
		{
			name:            "repo deploy with explicit cluster",
			chartName:       "collab-api",
			repo:            "artifactory",
			version:         "1.0.0",
			timeout:         "10m",
			clusterName:     "dev",
			wantKubeContext: true,
			wantRegistry:    true,
			wantHelmCalls:   2,
		},
		{
			name:          "repo deploy layers default then profile",
			chartName:     "my-app",
			repo:          "my-repo",
			version:       "2.0.0",
			profile:       "qa-example-1",
			timeout:       "5m",
			clusterName:   "staging",
			writeDefault:  true,
			writeProfile:  true,
			wantLayers:    []string{"default", "qa-example-1"},
			wantRegistry:  false,
			wantHelmCalls: 1,
		},
		{
			name:            "repo deploy with namespace",
			chartName:       "my-app",
			repo:            "my-repo",
			version:         "3.0.0",
			timeout:         "5m",
			clusterName:     "dev",
			namespace:       "cert-infra",
			createNamespace: true,
			wantRegistry:    false,
			wantNamespace:   "cert-infra",
			wantCreateNS:    true,
			wantHelmCalls:   1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			var allCalls [][]string

			defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{KubeContext: "test-ctx"}, nil
			})()
			defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
				allCalls = append(allCalls, append([]string{name}, args...))
				return exec.Command("echo", "mock")
			})()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				return nil
			}))()
			defer stubGuard(&scConfigGetDockerRemote, func(name string) (*config.DockerRemoteConfig, error) {
				if name == "artifactory" {
					return &config.DockerRemoteConfig{URL: "registry.example.com"}, nil
				}
				return nil, fmt.Errorf("docker remote %q not found", name)
			})()
			defer stubGuard(&scConfigGetHelmRemote, func(name string) (*config.HelmRemoteConfig, error) {
				if name == "artifactory" {
					return &config.HelmRemoteConfig{URL: "https://charts.example.com/helm"}, nil
				}
				return nil, fmt.Errorf("helm remote %q not found", name)
			})()

			var wantValueArgs []string
			if tt.writeDefault {
				writeProfileFile(t, tmpDir, tt.clusterName, chartprofile.DefaultProfile, tt.chartName)
			}
			if tt.writeProfile {
				writeProfileFile(t, tmpDir, tt.clusterName, tt.profile, tt.chartName)
			}
			for _, layer := range tt.wantLayers {
				wantValueArgs = append(wantValueArgs, chartprofile.Dir(tt.clusterName, layer)+"/"+chartprofile.FileName(tt.chartName))
			}

			err := deployHelmChartFromRepo(repoChartInstallOpts{
				chartInstallOpts: chartInstallOpts{
					chartName:       tt.chartName,
					timeout:         tt.timeout,
					profile:         tt.profile,
					clusterName:     tt.clusterName,
					namespace:       tt.namespace,
					createNamespace: tt.createNamespace,
				},
				repo:    tt.repo,
				version: tt.version,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(allCalls) != tt.wantHelmCalls {
				t.Fatalf("expected %d helm call(s), got %d", tt.wantHelmCalls, len(allCalls))
			}

			installCall := strings.Join(allCalls[len(allCalls)-1], " ")

			expectedChartRef := tt.repo + "/" + tt.chartName
			if !contains(installCall, expectedChartRef) {
				t.Errorf("expected chart ref %q in helm args, got: %s", expectedChartRef, installCall)
			}

			expectedVersion := "--version " + tt.version
			if !contains(installCall, expectedVersion) {
				t.Errorf("expected %q in helm args, got: %s", expectedVersion, installCall)
			}

			if tt.wantRegistry {
				if !contains(installCall, "--set global.registry=registry.example.com") {
					t.Errorf("expected --set global.registry in helm args, got: %s", installCall)
				}
			} else {
				if contains(installCall, "--set global.registry") {
					t.Errorf("did not expect --set global.registry in helm args, got: %s", installCall)
				}
			}

			if tt.wantKubeContext {
				if !contains(installCall, "--kube-context test-ctx") {
					t.Errorf("expected --kube-context in helm args, got: %s", installCall)
				}
			}

			if got := valuesArgs(allCalls[len(allCalls)-1]); !slices.Equal(got, wantValueArgs) {
				t.Errorf("helm -f sequence = %v, want %v (args: %s)", got, wantValueArgs, installCall)
			}

			if tt.wantNamespace != "" {
				expectedNS := "--namespace " + tt.wantNamespace
				if !contains(installCall, expectedNS) {
					t.Errorf("expected %q in helm args, got: %s", expectedNS, installCall)
				}
			} else {
				if contains(installCall, "--namespace") {
					t.Errorf("did not expect --namespace in helm args, got: %s", installCall)
				}
			}

			if tt.wantCreateNS {
				if !contains(installCall, "--create-namespace") {
					t.Errorf("expected --create-namespace in helm args, got: %s", installCall)
				}
			} else {
				if contains(installCall, "--create-namespace") {
					t.Errorf("did not expect --create-namespace in helm args, got: %s", installCall)
				}
			}
		})
	}
}

func TestDeployHelmChartFromRepo_Errors(t *testing.T) {
	tests := []struct {
		name       string
		profile    string
		clusterErr error
		installErr error
		wantErr    string
	}{
		{
			name:       "cluster config error",
			clusterErr: fmt.Errorf("cluster not found"),
			wantErr:    "cluster configuration error",
		},
		{
			name:       "helm install error (non-index)",
			installErr: fmt.Errorf("helm upgrade failed"),
			wantErr:    "helm upgrade failed",
		},
		{
			name:    "profile name that is not a single path segment",
			profile: "a/b",
			wantErr: "must be a single path segment",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				if tt.clusterErr != nil {
					return nil, tt.clusterErr
				}
				return &config.ClusterConfig{KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
				return exec.Command("echo", "mock")
			})()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				return tt.installErr
			}))()
			defer stubGuard(&scConfigGetDockerRemote, func(name string) (*config.DockerRemoteConfig, error) {
				if name == "artifactory" {
					return &config.DockerRemoteConfig{URL: "registry.example.com"}, nil
				}
				return nil, fmt.Errorf("not configured")
			})()
			defer stubGuard(&scConfigGetHelmRemote, func(name string) (*config.HelmRemoteConfig, error) {
				return nil, fmt.Errorf("not configured")
			})()

			err := deployHelmChartFromRepo(repoChartInstallOpts{
				chartInstallOpts: chartInstallOpts{
					chartName:   "my-app",
					timeout:     "5m",
					profile:     tt.profile,
					clusterName: "test",
				},
				repo:    "artifactory",
				version: "1.0.0",
			})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestDeployHelmChartFromRepo_RetryOnStaleIndex(t *testing.T) {
	var allCalls [][]string
	callCount := 0

	defer stubGuard(&scOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		allCalls = append(allCalls, append([]string{name}, args...))
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		callCount++
		if callCount == 1 {
			return fmt.Errorf(`chart "my-app" matching 1.0.0 not found in artifactory index`)
		}
		return nil
	}))()
	defer stubGuard(&scConfigGetDockerRemote, func(name string) (*config.DockerRemoteConfig, error) {
		if name == "artifactory" {
			return &config.DockerRemoteConfig{URL: "registry.example.com"}, nil
		}
		return nil, fmt.Errorf("not configured")
	})()
	defer stubGuard(&scConfigGetHelmRemote, func(name string) (*config.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("not configured")
	})()

	err := deployHelmChartFromRepo(repoChartInstallOpts{
		chartInstallOpts: chartInstallOpts{
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "dev",
		},
		repo:    "artifactory",
		version: "1.0.0",
	})
	if err != nil {
		t.Fatalf("expected retry to succeed, got: %v", err)
	}

	if len(allCalls) != 3 {
		t.Fatalf("expected 3 helm calls (install + repo update + retry), got %d", len(allCalls))
	}

	updateCall := strings.Join(allCalls[1], " ")
	if !contains(updateCall, "repo update artifactory") {
		t.Errorf("expected second call to be repo update, got: %s", updateCall)
	}

	retryCall := strings.Join(allCalls[2], " ")
	if !contains(retryCall, "upgrade --install") {
		t.Errorf("expected third call to be install retry, got: %s", retryCall)
	}
}

func TestDeployHelmChartFromRepo_RetryUpdateFails(t *testing.T) {
	callCount := 0

	defer stubGuard(&scOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		callCount++
		if callCount == 1 {
			return fmt.Errorf(`chart "my-app" matching 1.0.0 not found in artifactory index`)
		}
		return fmt.Errorf("repo artifactory not found")
	}))()
	defer stubGuard(&scConfigGetDockerRemote, func(name string) (*config.DockerRemoteConfig, error) {
		if name == "artifactory" {
			return &config.DockerRemoteConfig{URL: "registry.example.com"}, nil
		}
		return nil, fmt.Errorf("not configured")
	})()
	defer stubGuard(&scConfigGetHelmRemote, func(name string) (*config.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("not configured")
	})()

	err := deployHelmChartFromRepo(repoChartInstallOpts{
		chartInstallOpts: chartInstallOpts{
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "dev",
		},
		repo:    "artifactory",
		version: "1.0.0",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to update helm repo") {
		t.Fatalf("expected repo update error, got: %v", err)
	}
}

func TestChartCmd_EmptyRepoFlag(t *testing.T) {
	defer stubGuard(&scOsGetwd, func() (string, error) { return "/w", nil })()

	cmd := newChartCmd()
	cmd.SetArgs([]string{"my-chart", "--repo", "", "--version", "1.0.0"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for empty --repo, got nil")
	}
	if !contains(err.Error(), "--repo cannot be empty") {
		t.Errorf("expected '--repo cannot be empty' error, got: %v", err)
	}
}

func TestAppendCommonHelmArgs(t *testing.T) {
	tests := []struct {
		name            string
		opts            helmCommonOpts
		writeLayers     []string
		clusterErr      error
		wantLayers      []string
		wantKubeContext bool
		wantNamespace   string
		wantCreateNS    bool
		wantErr         string
	}{
		{
			name: "namespace only",
			opts: helmCommonOpts{
				chartName: "my-app",
				namespace: "cert-infra",
			},
			wantNamespace: "cert-infra",
		},
		{
			name: "namespace and create-namespace",
			opts: helmCommonOpts{
				chartName:       "my-app",
				namespace:       "cert-infra",
				createNamespace: true,
			},
			wantNamespace: "cert-infra",
			wantCreateNS:  true,
		},
		{
			name: "create-namespace alone",
			opts: helmCommonOpts{
				chartName:       "my-app",
				createNamespace: true,
			},
			wantCreateNS: true,
		},
		{
			name: "cluster explicit",
			opts: helmCommonOpts{
				chartName:   "my-app",
				clusterName: "staging",
			},
			wantKubeContext: true,
		},
		{
			name: "cluster config error",
			opts: helmCommonOpts{
				chartName:   "my-app",
				clusterName: "bad",
			},
			clusterErr: fmt.Errorf("cluster not found"),
			wantErr:    "cluster configuration error",
		},
		{
			name: "default layer resolves to one -f",
			opts: helmCommonOpts{
				chartName:   "my-app",
				clusterName: "dev",
			},
			writeLayers: []string{"default"},
			wantLayers:  []string{"default"},
		},
		{
			name: "profile layers after default",
			opts: helmCommonOpts{
				chartName:   "my-app",
				clusterName: "dev",
				profile:     "qa-example-1",
			},
			writeLayers: []string{"default", "qa-example-1"},
			wantLayers:  []string{"default", "qa-example-1"},
		},
		{
			name: "missing override files are not an error",
			opts: helmCommonOpts{
				chartName:   "my-app",
				clusterName: "dev",
			},
		},
		{
			name: "profile without a cluster is an error",
			opts: helmCommonOpts{
				chartName: "my-app",
				profile:   "qa-example-1",
			},
			wantErr: "cannot resolve profile",
		},
		{
			name: "no flags set",
			opts: helmCommonOpts{
				chartName: "my-app",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				if tt.clusterErr != nil {
					return nil, tt.clusterErr
				}
				return &config.ClusterConfig{KubeContext: "test-ctx"}, nil
			})()

			opts := tt.opts
			opts.repoRoot = t.TempDir()
			for _, layer := range tt.writeLayers {
				writeProfileFile(t, opts.repoRoot, opts.clusterName, layer, opts.chartName)
			}
			var wantValueArgs []string
			for _, layer := range tt.wantLayers {
				wantValueArgs = append(wantValueArgs, chartprofile.Dir(opts.clusterName, layer)+"/"+chartprofile.FileName(opts.chartName))
			}

			base := []string{"upgrade", "--install", "my-app", "chart.tgz", "--wait", "--timeout", "5m"}
			result, err := appendCommonHelmArgs(base, opts)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			joined := strings.Join(result, " ")

			if got := valuesArgs(result); !slices.Equal(got, wantValueArgs) {
				t.Errorf("helm -f sequence = %v, want %v (args: %s)", got, wantValueArgs, joined)
			}
			if tt.wantKubeContext {
				if !contains(joined, "--kube-context test-ctx") {
					t.Errorf("expected --kube-context in args, got: %s", joined)
				}
			}
			if tt.wantNamespace != "" {
				if !contains(joined, "--namespace "+tt.wantNamespace) {
					t.Errorf("expected --namespace %s in args, got: %s", tt.wantNamespace, joined)
				}
			} else {
				if contains(joined, "--namespace") {
					t.Errorf("did not expect --namespace in args, got: %s", joined)
				}
			}
			if tt.wantCreateNS {
				if !contains(joined, "--create-namespace") {
					t.Errorf("expected --create-namespace in args, got: %s", joined)
				}
			} else {
				if contains(joined, "--create-namespace") {
					t.Errorf("did not expect --create-namespace in args, got: %s", joined)
				}
			}
		})
	}
}

func TestDeployHelmChartFromRepo_NoDockerRemote(t *testing.T) {
	tmpDir := t.TempDir()
	var allCalls [][]string

	defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		allCalls = append(allCalls, append([]string{name}, args...))
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()
	defer stubGuard(&scConfigGetDockerRemote, func(name string) (*config.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("docker remote %q not found", name)
	})()
	defer stubGuard(&scConfigGetHelmRemote, func(name string) (*config.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("helm remote %q not found", name)
	})()

	err := deployHelmChartFromRepo(repoChartInstallOpts{
		chartInstallOpts: chartInstallOpts{
			chartName:   "my-app",
			timeout:     "5m",
			clusterName: "dev",
		},
		repo:    "custom-repo",
		version: "1.0.0",
	})
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}

	// Verify no --set global.registry was injected
	if len(allCalls) < 1 {
		t.Fatal("expected at least 1 helm call")
	}
	installCall := strings.Join(allCalls[0], " ")
	if contains(installCall, "global.registry") {
		t.Errorf("should NOT have --set global.registry when docker remote is missing, got: %s", installCall)
	}
}

func TestDeployHelmChart_VerboseAddsDebugFlag(t *testing.T) {
	origVerbose := taskrunner.IsVerbose()
	t.Cleanup(func() { taskrunner.SetVerbose(origVerbose) })
	taskrunner.SetVerbose(true)

	tmpDir := t.TempDir()
	var capturedArgs []string
	d := hcTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
	defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
		capturedArgs = append([]string{name}, args...)
		return exec.Command("echo", "mock")
	})()
	defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
		return nil
	}))()

	if err := deployHelmChart(d, chartInstallOpts{chartName: "my-app", timeout: "5m"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if joined := strings.Join(capturedArgs, " "); !contains(joined, "--debug") {
		t.Fatalf("expected helm args to contain --debug, got: %s", joined)
	}
}

// buildArchiveCase is one row of TestDeployHelmChart_BuildsMissingArchive.
type buildArchiveCase struct {
	name          string
	archivePre    bool
	noChartSource bool
	skipBuild     bool
	profile       string
	buildWrites   bool
	buildErr      error
	wantBuild     bool
	wantHelm      bool
	wantErr       string
}

const buildArchivePath = "artifacts/charts/my-app-1.2.3.tgz"

// TestDeployHelmChart_BuildsMissingArchive covers this: a local install whose
// chart archive does not exist builds the charts first, unless --skip-build,
// and only when charts/<name> exists to build it from.
func TestDeployHelmChart_BuildsMissingArchive(t *testing.T) {
	tests := []buildArchiveCase{
		{name: "existing archive is installed without building", archivePre: true, wantHelm: true},
		{name: "missing archive is built then installed", buildWrites: true, wantBuild: true, wantHelm: true},
		{name: "build failure stops the install", buildErr: fmt.Errorf("docker exploded"), wantBuild: true, wantErr: "failed to build Helm charts: docker exploded"},
		{name: "build that produces no archive fails clearly", wantBuild: true, wantErr: "building charts did not produce ./" + buildArchivePath},
		{name: "unknown chart is rejected without building", noChartSource: true, wantErr: "there is no charts/my-app to build it from"},
		{name: "skip-build with missing archive fails clearly", skipBuild: true, wantErr: "--skip-build is set"},
		{name: "skip-build with existing archive installs", archivePre: true, skipBuild: true, wantHelm: true},
		{name: "invalid profile fails before any build", profile: "qa-missing", wantErr: "cannot resolve profile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := setupBuildArchiveFixture(t, tt)
			var buildCalls []string
			helmRan := false
			d := hcTestDeps(&version.VersionResult{VersionTag: "1.2.3"}, nil)

			defer stubGuard(&scOsGetwd, func() (string, error) { return tmpDir, nil })()
			defer stubGuard(&scBuildChartsFn, func(root, semver, image, pull string) error {
				buildCalls = append(buildCalls, strings.Join([]string{root, semver, image, pull}, "|"))
				if tt.buildWrites {
					writeChartArchive(t, root, buildArchivePath)
				}
				return tt.buildErr
			})()
			defer stubGuard(&scEnsureChartArchiveFn, ensureChartArchive)()
			defer stubGuard(&scExecCommand, func(name string, args ...string) *exec.Cmd {
				return exec.Command("echo", "mock")
			})()
			defer stubGuard(&deps.TaskRunner, taskrunner.NewTestTaskRunner(func(_ string, _ *exec.Cmd) error {
				helmRan = true
				return nil
			}))()

			err := deployHelmChart(d, chartInstallOpts{chartName: "my-app", timeout: "5m", skipBuild: tt.skipBuild, profile: tt.profile})
			assertBuildArchiveOutcome(t, tt, tmpDir, err, buildCalls, helmRan)
		})
	}
}

// setupBuildArchiveFixture creates the temp repo for one row: the prebuilt
// archive when archivePre is set and charts/my-app unless noChartSource is.
func setupBuildArchiveFixture(t *testing.T, tt buildArchiveCase) string {
	t.Helper()
	root := t.TempDir()
	if tt.archivePre {
		writeChartArchive(t, root, buildArchivePath)
	}
	if !tt.noChartSource {
		if err := os.MkdirAll(filepath.Join(root, chartsDirName, "my-app"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func assertBuildArchiveOutcome(t *testing.T, tt buildArchiveCase, root string, err error, buildCalls []string, helmRan bool) {
	t.Helper()
	if tt.wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Fatalf("error = %v, want containing %q", err, tt.wantErr)
		}
	} else if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantCalls := 0
	if tt.wantBuild {
		wantCalls = 1
	}
	if len(buildCalls) != wantCalls {
		t.Fatalf("build calls = %v, want %d", buildCalls, wantCalls)
	}
	// An empty image and pull policy let the builder resolve the configured
	// pull registry and default policy.
	if want := root + "|1.2.3||"; tt.wantBuild && buildCalls[0] != want {
		t.Errorf("build args = %q, want %q", buildCalls[0], want)
	}
	if helmRan != tt.wantHelm {
		t.Errorf("helm ran = %v, want %v", helmRan, tt.wantHelm)
	}
}

func TestChartCmd_SkipBuildFlag(t *testing.T) {
	root := NewDeployCmd(testDeps())
	chartCmd := findSubcommand(root, "chart")
	if chartCmd == nil {
		t.Fatal("chart sub-command not found")
	}
	flag := chartCmd.Flags().Lookup("skip-build")
	if flag == nil {
		t.Fatal("should have --skip-build flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("--skip-build default = %q, want false", flag.DefValue)
	}

	root = newTestCmd()
	stubClusterResolution(t)
	root.SetArgs([]string{"chart", "my-app", "--cluster", "dev", "--repo", "artifactory", "--version", "1.0.0", "--skip-build"})
	root.SilenceUsage = true
	root.SilenceErrors = true
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "skip-build") {
		t.Fatalf("expected --repo and --skip-build to be rejected together, got %v", err)
	}
}

func writeChartArchive(t *testing.T, root, rel string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("tgz"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestChartArchiveExists(t *testing.T) {
	const archive = "artifacts/charts/my-app-1.0.0.tgz"
	tests := []struct {
		name       string
		setup      func(t *testing.T, root string)
		wantExists bool
		wantErr    bool
	}{
		{name: "present archive exists", setup: func(t *testing.T, root string) { writeChartArchive(t, root, archive) }, wantExists: true},
		{name: "absent archive does not exist", setup: func(*testing.T, string) {}},
		{
			// A regular file where the charts directory should be makes Stat
			// fail with ENOTDIR, which must surface rather than trigger a build.
			name:    "non not-exist stat error is returned",
			setup:   func(t *testing.T, root string) { writeChartArchive(t, root, "artifacts/charts") },
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.setup(t, root)
			exists, err := chartArchiveExists(root, "./"+archive)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if exists != tt.wantExists {
				t.Errorf("exists = %v, want %v", exists, tt.wantExists)
			}
		})
	}
}
