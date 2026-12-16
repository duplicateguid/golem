package deploy

import (
	"fmt"
	"os/exec"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestImagesCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command should exist")
	}
}

func TestImagesCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	expected := "images [name...]"
	if ciCmd.Use != expected {
		t.Errorf("expected Use to be %q, got %q", expected, ciCmd.Use)
	}
}

func TestImagesCmd_ShortDescription(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	if ciCmd.Short == "" {
		t.Error("Short should not be empty")
	}
}

func TestImagesCmd_LongDescription(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	if ciCmd.Long == "" {
		t.Error("Long should not be empty")
	}
}

func TestImagesCmd_AcceptsArgs(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	tests := []struct {
		name string
		args []string
	}{
		{"zero args", []string{}},
		{"one arg", []string{"my-app"}},
		{"multiple args", []string{"my-app", "sidecar"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ciCmd.Args(ciCmd, tt.args); err != nil {
				t.Errorf("should accept %s, got error: %v", tt.name, err)
			}
		})
	}
}

func TestImagesCmd_Flags(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	tests := []struct {
		name     string
		flagName string
		defVal   string
		flagType string
	}{
		{"container-dir", "container-dir", "./containers", "string"},
		{"skip-build", "skip-build", "false", "bool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flag := ciCmd.Flags().Lookup(tt.flagName)
			if flag == nil {
				t.Fatalf("--%s flag not found", tt.flagName)
			}
			if flag.DefValue != tt.defVal {
				t.Errorf("expected --%s default %q, got %q", tt.flagName, tt.defVal, flag.DefValue)
			}
			if flag.Value.Type() != tt.flagType {
				t.Errorf("expected --%s type %q, got %q", tt.flagName, tt.flagType, flag.Value.Type())
			}
		})
	}
}

func TestImagesCmd_InheritsClusterFlag(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	flag := ciCmd.InheritedFlags().Lookup("cluster")
	if flag == nil {
		t.Error("should inherit --cluster from parent")
	}
}

func TestImagesCmd_RunEIsSet(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	if ciCmd.RunE == nil {
		t.Error("RunE should be set")
	}
}

func TestImagesCmd_ContainerDirCanBeSet(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	flag := ciCmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("--container-dir flag not found")
	}
	if err := flag.Value.Set("/custom/containers"); err != nil {
		t.Fatalf("failed to set --container-dir: %v", err)
	}
	if flag.Value.String() != "/custom/containers" {
		t.Errorf("expected container-dir to be '/custom/containers', got %q", flag.Value.String())
	}
}

// ciTestDeps returns Deps wired for container-images tests.
func ciTestDeps(vr *version.VersionResult, verErr error) Deps {
	return Deps{
		RunFullBuild: func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "", nil },
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return vr, verErr
		},
		Verbose:      func() bool { return false },
		GenerateSBOM: func() bool { return false },
		ContainerDir: func() string { return "./containers" },
	}
}

func TestDeployContainerImages_SkipBuildPushAll(t *testing.T) {
	tests := []struct {
		name       string
		registries []string
		pushErr    error
		wantErr    string
	}{
		{
			name:       "single registry",
			registries: []string{"reg1.example.com"},
		},
		{
			name:       "multi registry",
			registries: []string{"reg1.example.com", "reg2.example.com"},
		},
		{
			name:       "push error",
			registries: []string{"reg1.example.com"},
			pushErr:    fmt.Errorf("push timeout"),
			wantErr:    "failed to push images",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{Registries: tt.registries, KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
			defer stubGuard(&ciBuilderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return tt.pushErr })()

			err := deployContainerImages(d, "test", "./containers", true, nil)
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
		})
	}
}

func TestDeployContainerImages_SkipBuildPushNamed(t *testing.T) {
	tests := []struct {
		name       string
		names      []string
		registries []string
		pushErr    error
		wantErr    string
	}{
		{
			name:       "single name single registry",
			names:      []string{"my-app"},
			registries: []string{"reg1.example.com"},
		},
		{
			name:       "multiple names multiple registries",
			names:      []string{"app-a", "app-b"},
			registries: []string{"reg1.example.com", "reg2.example.com"},
		},
		{
			name:       "push error named",
			names:      []string{"my-app"},
			registries: []string{"reg1.example.com"},
			pushErr:    fmt.Errorf("auth failed"),
			wantErr:    "failed to push image",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{Registries: tt.registries, KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
			defer stubGuard(&builderPushOne, func(_, _, _, _, _, _ string, _ builder.PushOptions) error { return tt.pushErr })()

			err := deployContainerImages(d, "test", "./containers", true, tt.names)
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
		})
	}
}

func TestDeployContainerImages_ClusterConfigError(t *testing.T) {
	d := ciTestDeps(nil, nil)
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return nil, fmt.Errorf("cluster not configured")
	})()

	err := deployContainerImages(d, "bad", "./containers", false, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "cluster configuration error") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployContainerImages_ClusterWithoutRegistriesFails(t *testing.T) {
	d := ciTestDeps(nil, nil)
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "mine-ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) {
		t.Fatal("must fail before resolving the working directory")
		return "", nil
	})()

	err := deployContainerImages(d, "mine", "./containers", true, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "has no registries configured") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployContainerImages_GetwdError(t *testing.T) {
	d := ciTestDeps(nil, nil)
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "", fmt.Errorf("no cwd") })()

	err := deployContainerImages(d, "test", "./containers", false, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployContainerImages_VersionError(t *testing.T) {
	d := ciTestDeps(nil, fmt.Errorf("version fail"))
	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()

	err := deployContainerImages(d, "test", "./containers", false, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "failed to compute version") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployContainerImages_BuildAllPath(t *testing.T) {
	tests := []struct {
		name        string
		discoverErr error
		buildErr    error
		wantErr     string
	}{
		{
			name: "discover and build succeed",
		},
		{
			name:        "discover error",
			discoverErr: fmt.Errorf("no dockerfiles"),
			wantErr:     "failed to discover",
		},
		{
			name:     "build all error",
			buildErr: fmt.Errorf("docker build failed"),
			wantErr:  "failed to build container images",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
			defer stubGuard(&builderDiscoverDockerfiles, func(string) ([]builder.DockerImage, error) {
				if tt.discoverErr != nil {
					return nil, tt.discoverErr
				}
				return []builder.DockerImage{}, nil
			})()
			defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, _ string) error { return nil }))()
			defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
			defer stubGuard(&builderBuildAll, func(_, _, _, _ string, _ bool, _ builder.ImageLabels) error { return tt.buildErr })()
			defer stubGuard(&ciBuilderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()

			err := deployContainerImages(d, "test", "./containers", false, nil)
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
		})
	}
}

func TestDeployContainerImages_BuildAllDependencies(t *testing.T) {
	var builtTasks []string
	d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderDiscoverDockerfiles, func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{
			{Name: "app1", DependsOn: []string{"proj-a", "proj-b"}},
			{Name: "app2", DependsOn: []string{"proj-b", "proj-c"}},
		}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, task string) error {
		builtTasks = append(builtTasks, task)
		return nil
	}))()
	defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
	defer stubGuard(&builderBuildAll, func(string, string, string, string, bool, builder.ImageLabels) error { return nil })()
	defer stubGuard(&ciBuilderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()

	if err := deployContainerImages(d, "test", "./containers", false, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// proj-b should only be built once (dedup)
	expected := []string{"build-proj-a", "build-proj-b", "build-proj-c", "stage-artifacts"}
	if len(builtTasks) != len(expected) {
		t.Fatalf("expected %d tasks, got %d: %v", len(expected), len(builtTasks), builtTasks)
	}
	for i, want := range expected {
		if builtTasks[i] != want {
			t.Errorf("task[%d] = %q, want %q", i, builtTasks[i], want)
		}
	}
}

func TestDeployContainerImages_BuildDependencyError(t *testing.T) {
	d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderDiscoverDockerfiles, func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{
			{Name: "app1", DependsOn: []string{"proj-a"}},
		}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, task string) error {
		return fmt.Errorf("compile failed")
	}))()

	err := deployContainerImages(d, "test", "./containers", false, nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "build task") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployContainerImages_NamedBuild(t *testing.T) {
	tests := []struct {
		name     string
		findErr  error
		buildErr error
		wantErr  string
	}{
		{
			name: "find and build succeed",
		},
		{
			name:    "find error",
			findErr: fmt.Errorf("not found"),
			wantErr: "failed to find container image",
		},
		{
			name:     "build one error",
			buildErr: fmt.Errorf("build failed"),
			wantErr:  "failed to build container image",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

			defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
				return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
			})()
			defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
			defer stubGuard(&builderFindOne, func(_, _ string) (*builder.DockerImage, error) {
				if tt.findErr != nil {
					return nil, tt.findErr
				}
				return &builder.DockerImage{Name: "my-app"}, nil
			})()
			defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, _ string) error { return nil }))()
			defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
			defer stubGuard(&builderBuildOne, func(_, _, _, _, _ string, _ bool, _ builder.ImageLabels) error { return tt.buildErr })()
			defer stubGuard(&builderPushOne, func(_, _, _, _, _, _ string, _ builder.PushOptions) error { return nil })()

			err := deployContainerImages(d, "test", "./containers", false, []string{"my-app"})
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
		})
	}
}

func TestDeployContainerImages_NamedBuildDepsBuilt(t *testing.T) {
	var builtTasks []string
	d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderFindOne, func(_, _ string) (*builder.DockerImage, error) {
		return &builder.DockerImage{Name: "my-app", DependsOn: []string{"proj-x", "proj-y"}}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, task string) error {
		builtTasks = append(builtTasks, task)
		return nil
	}))()
	defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
	defer stubGuard(&builderBuildOne, func(_, _, _, _, _ string, _ bool, _ builder.ImageLabels) error { return nil })()
	defer stubGuard(&builderPushOne, func(_, _, _, _, _, _ string, _ builder.PushOptions) error { return nil })()

	if err := deployContainerImages(d, "test", "./containers", false, []string{"my-app"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should build deps + stage + (taskrunner calls)
	expected := []string{"build-proj-x", "build-proj-y", "stage-artifacts-my-app"}
	if len(builtTasks) != len(expected) {
		t.Fatalf("expected %d tasks, got %d: %v", len(expected), len(builtTasks), builtTasks)
	}
	for i, want := range expected {
		if builtTasks[i] != want {
			t.Errorf("task[%d] = %q, want %q", i, builtTasks[i], want)
		}
	}
}

func TestDeployContainerImages_NamedBuildDepError(t *testing.T) {
	d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderFindOne, func(_, _ string) (*builder.DockerImage, error) {
		return &builder.DockerImage{Name: "my-app", DependsOn: []string{"proj-x"}}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, _ string) error { return fmt.Errorf("build fail") }))()

	err := deployContainerImages(d, "test", "./containers", false, []string{"my-app"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !contains(err.Error(), "build task") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeployContainerImages_PrereleaseTag(t *testing.T) {
	var capturedTag string
	d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0-rc.1", IsRelease: false}, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&ciBuilderPushAll, func(_, _, _, tag, _ string, _ builder.PushOptions) error {
		capturedTag = tag
		return nil
	})()

	if err := deployContainerImages(d, "test", "./containers", true, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedTag != "latest-dev" {
		t.Errorf("expected release tag 'latest-dev', got %q", capturedTag)
	}
}

func TestDeployContainerImages_NestedNameStageTask(t *testing.T) {
	var builtTasks []string
	d := ciTestDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil)

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&ciOsGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderFindOne, func(_, _ string) (*builder.DockerImage, error) {
		return &builder.DockerImage{Name: "org/secure/go"}, nil
	})()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRun(func(_, task string) error {
		builtTasks = append(builtTasks, task)
		return nil
	}))()
	defer stubGuard(&ciBuildImageLabelsFn, func(string, string) builder.ImageLabels { return builder.ImageLabels{} })()
	defer stubGuard(&builderBuildOne, func(_, _, _, _, _ string, _ bool, _ builder.ImageLabels) error { return nil })()
	defer stubGuard(&builderPushOne, func(_, _, _, _, _, _ string, _ builder.PushOptions) error { return nil })()

	if err := deployContainerImages(d, "test", "./containers", false, []string{"org/secure/go"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Stage task name should sanitize slashes to dashes.
	found := false
	for _, task := range builtTasks {
		if task == "stage-artifacts-org-secure-go" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'stage-artifacts-org-secure-go' in tasks, got: %v", builtTasks)
	}
}

// Prevent unused import warnings - exec and cobra used in other test files.
var _ = (*exec.Cmd)(nil)
