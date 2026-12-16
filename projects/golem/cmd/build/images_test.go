package build

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestBuildImagesCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "images")
	if cmd == nil {
		t.Error("images sub-command should exist")
	}
}

func TestBuildImagesCmd_RegisteredUnderBuild(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "images")
	if cmd == nil {
		t.Error("images should be registered under buildCmd")
	}
}

func TestBuildImagesCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	expected := "images [name...]"
	if cmd.Use != expected {
		t.Errorf("expected Use to be %q, got %q", expected, cmd.Use)
	}
}

func TestBuildImagesCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	if cmd.Short == "" {
		t.Error("buildImagesCmd.Short should not be empty")
	}
}

func TestBuildImagesCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	if cmd.Long == "" {
		t.Error("buildImagesCmd.Long should not be empty")
	}
}

func TestBuildImagesCmd_AcceptsNoArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{}); err != nil {
			t.Errorf("buildImagesCmd should accept zero args, got error: %v", err)
		}
	}
}

func TestBuildImagesCmd_AcceptsOneArg(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{"my-app"}); err != nil {
			t.Errorf("buildImagesCmd should accept one arg, got error: %v", err)
		}
	}
}

func TestBuildImagesCmd_AcceptsMultipleArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	if cmd.Args != nil {
		if err := cmd.Args(cmd, []string{"my-app", "sidecar"}); err != nil {
			t.Errorf("buildImagesCmd should accept multiple args, got error: %v", err)
		}
	}
}

func TestBuildImagesCmd_HasContainerDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("buildContainerImagesCmd should have a --container-dir flag")
	}
	if flag.DefValue != "./containers" {
		t.Errorf("expected --container-dir default to be './containers', got %q", flag.DefValue)
	}
}

func TestBuildImagesCmd_ContainerDirFlagType(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("--container-dir flag not found")
	}
	if flag.Value.Type() != "string" {
		t.Errorf("expected --container-dir to be string, got %q", flag.Value.Type())
	}
}

func TestBuildImagesCmd_RunIsSet(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	if cmd.RunE == nil {
		t.Error("buildContainerImagesCmd.RunE should be set")
	}
}

func TestContainerDirVar_DefaultValue(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("--container-dir flag not found on buildImagesCmd")
	}
	if flag.DefValue != "./containers" {
		t.Errorf("expected containerDir default to be './containers', got %q", flag.DefValue)
	}
}

func TestBuildImagesCmd_InheritsSkipValidation(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.InheritedFlags().Lookup("skip-validation")
	if flag == nil {
		t.Error("images should inherit --skip-validation from parent buildCmd")
	}
}

func TestBuildImagesCmd_InheritsGenerateSBOM(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.InheritedFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Error("images should inherit --generate-sbom from parent buildCmd")
	}
}

func TestBuildImagesCmd_ContainerDirCanBeSet(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("--container-dir flag not found")
	}
	if err := flag.Value.Set("/custom/path"); err != nil {
		t.Fatalf("failed to set --container-dir: %v", err)
	}
	if flag.Value.String() != "/custom/path" {
		t.Errorf("expected container-dir to be '/custom/path', got %q", flag.Value.String())
	}
}

func TestBuildImagesCmd_NoSkipProjectBuildFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "images")
	flag := cmd.Flags().Lookup("skip-project-build")
	if flag != nil {
		t.Error("--skip-project-build flag should not exist")
	}
}

func TestExecuteContainerImagesBuild(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		versionErr  error
		getwdErr    error
		findOneErr  error
		stageErr    error
		buildOneErr error
		buildAllErr error
		wantErr     string
	}{
		{
			name: "success-build-all",
			args: nil,
		},
		{
			name: "success-build-named",
			args: []string{"my-app"},
		},
		{
			name: "success-build-all-with-aliases",
			args: nil,
		},
		{
			name: "success-build-named-with-aliases",
			args: []string{"my-app"},
		},
		{
			name:     "getwd-error",
			args:     nil,
			getwdErr: fmt.Errorf("no cwd"),
			wantErr:  "failed to get working directory",
		},
		{
			name:       "version-error",
			args:       nil,
			versionErr: fmt.Errorf("bad version"),
			wantErr:    "failed to compute version",
		},
		{
			name:       "find-one-error",
			args:       []string{"missing"},
			findOneErr: fmt.Errorf("not found"),
			wantErr:    "failed to find container image",
		},
		{
			name:        "build-all-error",
			args:        nil,
			buildAllErr: fmt.Errorf("docker fail"),
			wantErr:     "failed to build container images",
		},
		{
			name:        "build-one-error",
			args:        []string{"my-app"},
			buildOneErr: fmt.Errorf("build failed"),
			wantErr:     "failed to build container image my-app",
		},
		{
			name:     "stage-all-error",
			args:     nil,
			stageErr: fmt.Errorf("stage fail"),
			wantErr:  "stage-artifacts task failed",
		},
		{
			name:     "stage-named-error",
			args:     []string{"my-app"},
			stageErr: fmt.Errorf("stage fail"),
			wantErr:  "stage-artifacts-my-app task failed",
		},
		{
			name:     "stage-named-nested-error",
			args:     []string{"team/secure/go"},
			stageErr: fmt.Errorf("stage fail"),
			wantErr:  "stage-artifacts-team-secure-go task failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)

			// For alias test cases, override findOneFn and discoverDockerfilesFn
			// to return images with Aliases populated
			if tt.name == "success-build-all-with-aliases" || tt.name == "success-build-named-with-aliases" {
				findOneFn = func(_, name string) (*builder.DockerImage, error) {
					return &builder.DockerImage{
						Name:    name,
						Aliases: []string{"alt-" + name},
					}, nil
				}
				discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
					return []builder.DockerImage{
						{Name: "my-app", Aliases: []string{"alt-my-app"}},
					}, nil
				}
			}

			if tt.getwdErr != nil {
				getwdFn = func() (string, error) { return "", tt.getwdErr }
			}
			if tt.versionErr != nil {
				deps.ResolveVersion = func(string) (*version.VersionResult, error) {
					return nil, tt.versionErr
				}
			}
			if tt.findOneErr != nil {
				findOneFn = func(string, string) (*builder.DockerImage, error) {
					return nil, tt.findOneErr
				}
			}
			if tt.buildOneErr != nil {
				buildOneFn = func(string, string, string, string, string, bool, builder.ImageLabels) error { return tt.buildOneErr }
			}
			if tt.buildAllErr != nil {
				buildAllFn = func(string, string, string, string, bool, builder.ImageLabels) error { return tt.buildAllErr }
			}
			if tt.stageErr != nil {
				deps.TaskRunner = taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
					if len(cmd.Args) > 1 && strings.HasPrefix(cmd.Args[1], "stage-") {
						return tt.stageErr
					}
					return nil
				})
			}

			err := executeContainerImagesBuild(tt.args)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
