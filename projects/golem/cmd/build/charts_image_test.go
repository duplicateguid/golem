package build

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	cmdvalidate "github.com/duplicateguid/golem/projects/golem/cmd/validate"
	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	internalvalidate "github.com/duplicateguid/golem/projects/golem/internal/validate"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Keep the real chart build and validation stack; replace only Docker execution.
func newHelmImageBuildCmd(t *testing.T) (*cobra.Command, *[][]string) {
	t.Helper()
	// CI skips the local-image check, so the host's image store has no say.
	t.Setenv("CI", "true")
	initTestDeps(t)
	dir, err := getwdFn()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	viper.Reset()
	t.Cleanup(viper.Reset)
	buildChartsFn = builder.BuildCharts
	d := testDeps()
	d.RunHelmValidation = cmdvalidate.RunHelmValidation
	root := &cobra.Command{Use: "gol"}
	root.AddCommand(NewBuildCmd(d))
	root.AddCommand(cmdvalidate.NewValidateCmd(cmdvalidate.Deps{ResolveVersion: d.ResolveVersion}))

	var commands [][]string
	runner := taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		if cmd.Args[0] == "docker" {
			commands = append(commands, slices.Clone(cmd.Args))
		}
		return nil
	})
	oldFactory, oldBuilderRunner, oldValidateRunner := newTaskRunnerForCmd, builder.Runner, internalvalidate.Runner
	t.Cleanup(func() {
		newTaskRunnerForCmd = oldFactory
		builder.Runner = oldBuilderRunner
		internalvalidate.Runner = oldValidateRunner
	})
	newTaskRunnerForCmd = func(w io.Writer) *taskrunner.TaskRunner {
		if w == nil {
			return nil
		}
		return runner
	}
	return root, &commands
}

func assertHelmBuildCommands(t *testing.T, commands [][]string, image, policy string) {
	t.Helper()
	dir, err := getwdFn()
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 2 {
		t.Fatalf("expected validation then build, got %q", commands)
	}
	for i, action := range []string{"validate", "build"} {
		want := []string{"docker", "run", "--pull", policy, "--rm"}
		want = append(want, builder.DockerUserFlag()...)
		want = append(want, builder.SupplementaryGroupArgs()...)
		want = append(want, "--mount", "type=bind,src="+filepath.ToSlash(dir)+",dst=/app/repo",
			"-e", "SEMVER=0.0.0-test", image, action)
		if !slices.Equal(commands[i], want) {
			t.Errorf("%s argv = %q, want %q", action, commands[i], want)
		}
	}
}

func TestBuildChartsCmd_HelmImageSelection(t *testing.T) {
	tests := []struct {
		name, pull, image, want string
	}{
		{"unset without registry", "", "", builder.DefaultHelmBuildImage},
		{"unset with registry", "registry.example.com", "", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest"},
		{"explicit custom", "registry.example.com", "custom.example/helm:v2", "custom.example/helm:v2"},
		{"explicit original default", "registry.example.com", builder.DefaultHelmBuildImage, builder.DefaultHelmBuildImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, commands := newHelmImageBuildCmd(t)
			// Config loads after command construction in the real root command.
			viper.Set("registries.pull", tt.pull)
			args := []string{"build", "charts", "--pull-policy", "never"}
			if tt.image != "" {
				args = append(args, "--helm-image", tt.image)
			}
			root.SetArgs(args)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if got := HelmBuildImage(); got != tt.image {
				t.Errorf("HelmBuildImage() = %q, want raw override %q", got, tt.image)
			}
			assertHelmBuildCommands(t, *commands, tt.want, "never")
		})
	}
}

func TestBuildChartsCmd_HelmImageReset(t *testing.T) {
	root, commands := newHelmImageBuildCmd(t)
	viper.Set("registries.pull", "registry.example.com")
	root.SetArgs([]string{"build", "charts", "--helm-image", builder.DefaultHelmBuildImage})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	assertHelmBuildCommands(t, *commands, builder.DefaultHelmBuildImage, builder.DefaultPullPolicy)

	*commands = nil
	fresh := NewBuildCmd(deps)
	charts := mustFindSubCmd(t, fresh, "charts")
	flag := charts.Flags().Lookup("helm-image")
	if flag == nil || flag.Changed || flag.Value.String() != "" || HelmBuildImage() != "" {
		t.Fatal("fresh command must clear the explicit image override")
	}
	if flag.DefValue != builder.DefaultHelmBuildImage {
		t.Errorf("help default = %q, want %q", flag.DefValue, builder.DefaultHelmBuildImage)
	}
	fresh.SetArgs([]string{"charts"})
	if err := fresh.Execute(); err != nil {
		t.Fatal(err)
	}
	assertHelmBuildCommands(t, *commands, "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest", builder.DefaultPullPolicy)
}

func TestBuildPipelines_HelmImageDefault(t *testing.T) {
	tests := []struct {
		name, pull, want string
	}{
		{"unset without registry", "", builder.DefaultHelmBuildImage},
		{"unset with registry", "registry.example.com", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Run("sequential", func(t *testing.T) {
				root, commands := newHelmImageBuildCmd(t)
				viper.Set("registries.pull", tt.pull)
				root.SetArgs([]string{"build"})
				if err := root.Execute(); err != nil {
					t.Fatal(err)
				}
				assertHelmBuildCommands(t, *commands, tt.want, builder.DefaultPullPolicy)
			})
			t.Run("timeline", func(t *testing.T) {
				_, commands := newHelmImageBuildCmd(t)
				viper.Set("registries.pull", tt.pull)
				wireRunners(io.Discard)
				defer wireRunners(nil)
				p := mustBuildPipeline(t, false, false)
				for _, step := range []int{0, 3} {
					if err := runStep(t, p, step); err != nil {
						t.Fatal(err)
					}
				}
				assertHelmBuildCommands(t, *commands, tt.want, builder.DefaultPullPolicy)
			})
		})
	}
}

// The language default runs a sub-command in-process, which must not leave the
// chart step after it without a runner.
func TestBuildCmd_ChartsAfterLanguageDefault(t *testing.T) {
	root, commands := newHelmImageBuildCmd(t)
	buildProjectByLangFn = defaultBuildProjectByLang
	// The stub repository has a build-projects task and a project of no language.
	if err := os.RemoveAll("projects"); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"taskfile.yml":               "version: '3'\ntasks: {}\n",
		"projects/app/go.mod":        "module app\n\ngo 1.21\n",
		"projects/app/main.go":       "package main\n\nfunc main() {}\n",
		"helm-charts/app/Chart.yaml": "apiVersion: v2\nname: app\nversion: 0.0.0\n",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root.SetArgs([]string{"build"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	assertHelmBuildCommands(t, *commands, builder.DefaultHelmBuildImage, builder.DefaultPullPolicy)
	if builder.Runner != nil || deps.TaskRunner != nil {
		t.Error("the outer command must still clear the runners when it ends")
	}
}
