package validate

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	internalvalidate "github.com/duplicateguid/golem/projects/golem/internal/validate"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Keep the real chart validator; replace only Docker execution and security scans.
func newHelmImageValidateCmd(t *testing.T) (*cobra.Command, *[][]string) {
	t.Helper()
	// CI skips the local-image check, so the host's image store has no say.
	t.Setenv("CI", "true")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "helm-charts", "example"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	mockGetwd(t, dir)
	mockValidateCharts(t, internalvalidate.ValidateCharts)
	mockScanSecurity(t, func(string, string) error { return nil })
	viper.Reset()
	t.Cleanup(viper.Reset)
	cmd := newTestCmd()

	var commands [][]string
	runner := taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		commands = append(commands, slices.Clone(cmd.Args))
		return nil
	})
	oldFactory, oldBuilderRunner, oldValidateRunner := newTaskRunnerFn, builder.Runner, internalvalidate.Runner
	t.Cleanup(func() {
		newTaskRunnerFn = oldFactory
		builder.Runner = oldBuilderRunner
		internalvalidate.Runner = oldValidateRunner
	})
	newTaskRunnerFn = func(w io.Writer) *taskrunner.TaskRunner {
		if w == nil {
			return nil
		}
		return runner
	}
	return cmd, &commands
}

func assertHelmValidationCommand(t *testing.T, commands [][]string, image, policy string) {
	t.Helper()
	dir, err := getwdFn()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docker", "run", "--pull", policy, "--rm"}
	want = append(want, builder.DockerUserFlag()...)
	want = append(want, builder.SupplementaryGroupArgs()...)
	want = append(want, "--mount", "type=bind,src="+filepath.ToSlash(dir)+",dst=/app/repo",
		"-e", "SEMVER=0.0.0-test", image, "validate")
	if len(commands) != 1 {
		t.Fatalf("expected one Docker validation command, got %q", commands)
	}
	if !slices.Equal(commands[0], want) {
		t.Errorf("validation argv = %q, want %q", commands[0], want)
	}
}

func TestValidateCommands_HelmImageSelection(t *testing.T) {
	tests := []struct {
		name, pull, image, want string
		pipeline                bool
	}{
		{"unset without registry", "", "", builder.DefaultHelmBuildImage, false},
		{"unset with registry", "registry.example.com", "", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest", false},
		{"explicit custom", "registry.example.com", "custom.example/helm:v2", "custom.example/helm:v2", false},
		{"explicit original default", "registry.example.com", builder.DefaultHelmBuildImage, builder.DefaultHelmBuildImage, false},
		{"pipeline without registry", "", "", builder.DefaultHelmBuildImage, true},
		{"pipeline with registry", "registry.example.com", "", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, commands := newHelmImageValidateCmd(t)
			// Config loads after command construction in the real root command.
			viper.Set("registries.pull", tt.pull)
			args := []string{}
			if !tt.pipeline {
				args = append(args, "charts")
			}
			if tt.image != "" {
				args = append(args, "--helm-image", tt.image)
			}
			cmd.SetArgs(args)
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if validateHelmImage != tt.image {
				t.Errorf("image override = %q, want %q", validateHelmImage, tt.image)
			}
			assertHelmValidationCommand(t, *commands, tt.want, builder.DefaultPullPolicy)
		})
	}
}

func TestValidateChartsCmd_HelmImageReset(t *testing.T) {
	cmd, commands := newHelmImageValidateCmd(t)
	viper.Set("registries.pull", "registry.example.com")
	cmd.SetArgs([]string{"charts", "--helm-image", builder.DefaultHelmBuildImage})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	assertHelmValidationCommand(t, *commands, builder.DefaultHelmBuildImage, builder.DefaultPullPolicy)

	*commands = nil
	fresh := newTestCmd()
	charts := mustFindSubcommand(t, fresh, "charts")
	flag := charts.Flags().Lookup("helm-image")
	if flag == nil || flag.Changed || flag.Value.String() != "" || validateHelmImage != "" {
		t.Fatal("fresh command must clear the explicit image override")
	}
	if flag.DefValue != builder.DefaultHelmBuildImage {
		t.Errorf("help default = %q, want %q", flag.DefValue, builder.DefaultHelmBuildImage)
	}
	fresh.SetArgs([]string{"charts"})
	if err := fresh.Execute(); err != nil {
		t.Fatal(err)
	}
	assertHelmValidationCommand(t, *commands, "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest", builder.DefaultPullPolicy)
}

func TestRunHelmValidation_ImageSelection(t *testing.T) {
	tests := []struct {
		name, pull, flagImage, image, want string
	}{
		{"unset without registry", "", "", "", builder.DefaultHelmBuildImage},
		{"unset with registry", "registry.example.com", "", "", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest"},
		{"explicit custom", "registry.example.com", "", "custom.example/helm:v2", "custom.example/helm:v2"},
		{"explicit original default", "registry.example.com", "", builder.DefaultHelmBuildImage, builder.DefaultHelmBuildImage},
		{"fallback to flag", "registry.example.com", "flag.example/helm:v3", "", "flag.example/helm:v3"},
		{"argument overrides flag", "registry.example.com", "flag.example/helm:v3", builder.DefaultHelmBuildImage, builder.DefaultHelmBuildImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, commands := newHelmImageValidateCmd(t)
			viper.Set("registries.pull", tt.pull)
			charts := mustFindSubcommand(t, cmd, "charts")
			if err := charts.ParseFlags([]string{"--helm-image", tt.flagImage}); err != nil {
				t.Fatal(err)
			}
			wireRunners(io.Discard)
			defer wireRunners(nil)
			dir, err := getwdFn()
			if err != nil {
				t.Fatal(err)
			}
			if err := RunHelmValidation(dir, "0.0.0-test", tt.image, "never"); err != nil {
				t.Fatal(err)
			}
			assertHelmValidationCommand(t, *commands, tt.want, "never")
		})
	}
}
