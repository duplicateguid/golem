package build

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/version"
)

// runBloodCmd executes "blood" with args against a stubbed builder and returns
// the options it received. The project holds the given package.blood.
func runBloodCmd(t *testing.T, manifest string, buildErr error, args ...string) (builder.BloodBuildOptions, error) {
	t.Helper()
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
	}
	stubTestRunnerFactory(t)

	project := filepath.Join(t.TempDir(), "tool")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "package.blood"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	var captured builder.BloodBuildOptions
	orig := buildBloodProjectFn
	buildBloodProjectFn = func(opts builder.BloodBuildOptions) error {
		captured = opts
		return buildErr
	}
	t.Cleanup(func() { buildBloodProjectFn = orig })

	cmd := mustFindSubCmd(t, newTestCmd(), bloodVerb)
	cmd.SetArgs(nil)
	root := cmd.Root()
	root.SetArgs(append([]string{bloodVerb, "--project-dir", project}, args...))
	err := root.Execute()
	captured.ProjectDir = strings.Replace(captured.ProjectDir, project, "PROJECT", 1)
	return captured, err
}

func TestBuildBloodCmdOptions(t *testing.T) {
	const (
		program = "Package {\n    entry: \"tool.main\"\n}\n"
		library = "Package {}\n"
	)
	empty, dir := "", "/opt/blood"
	defaults := builder.BloodBuildOptions{
		ProjectDir:  "PROJECT",
		ProjectName: "tool",
		ProjectType: builder.ProjectTypeExecutable,
		PullPolicy:  builder.DefaultPullPolicy,
	}
	with := func(edit func(o *builder.BloodBuildOptions)) builder.BloodBuildOptions {
		o := defaults
		edit(&o)
		return o
	}
	tests := []struct {
		name     string
		manifest string
		args     []string
		want     builder.BloodBuildOptions
	}{
		{name: "defaults", manifest: program, want: defaults},
		{name: "library", manifest: library, want: with(func(o *builder.BloodBuildOptions) {
			o.ProjectType = builder.ProjectTypeLibrary
		})},
		{name: "positional name", manifest: program, args: []string{"named"}, want: with(func(o *builder.BloodBuildOptions) {
			o.ProjectName = "named"
		})},
		{name: "every flag", manifest: library, args: []string{
			"--project-name", "n", "--artifact-dir", "out", "--build-image", "img", "--type", "executable",
			"--entry", "tool.cli", "--update-blood", "--blood-dir", dir, "--skip-lint", "--pull", "never",
			"--env", "A=1", "--env", "B", "--", "--test-arg", "-k",
		}, want: with(func(o *builder.BloodBuildOptions) {
			o.ProjectName, o.ArtifactDir, o.BuildImage, o.Entry = "n", "out", "img", "tool.cli"
			o.UpdateBlood, o.SkipLint, o.BloodDir, o.PullPolicy = true, true, &dir, builder.PullPolicyNever
			o.ExtraEnv, o.ExtraArgs = []string{"A=1", "B"}, []string{"--test-arg", "-k"}
		})},
		{name: "empty blood-dir", manifest: program, args: []string{"--blood-dir", ""}, want: with(func(o *builder.BloodBuildOptions) {
			o.BloodDir = &empty
		})},
		{name: "entry ignored for a library", manifest: program, args: []string{"--type", "library", "--entry", "tool.cli"},
			want: with(func(o *builder.BloodBuildOptions) {
				o.ProjectType, o.Entry = builder.ProjectTypeLibrary, "tool.cli"
			})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := runBloodCmd(t, tt.manifest, nil, tt.args...)
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("options = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBuildBloodCmdSkipValidation(t *testing.T) {
	orig := skipBuildValidation
	t.Cleanup(func() { skipBuildValidation = orig })
	got, err := runBloodCmd(t, "Package {}\n", nil, "--skip-validation")
	if err != nil || !got.SkipValidation {
		t.Errorf("SkipValidation = %v, err = %v", got.SkipValidation, err)
	}
}

func TestBuildBloodCmdErrors(t *testing.T) {
	tests := []struct {
		name     string
		buildErr error
		args     []string
		want     string
	}{
		{name: "build fails", buildErr: errors.New("boom"), want: "failed to build Blood project: boom"},
		{name: "bad type", args: []string{"--type", "plugin"}, want: "invalid --type value"},
		{name: "bad pull policy", args: []string{"--pull-policy", "often"}, want: "invalid pull policy"},
		{name: "bad env", args: []string{"--env", "1=x"}, want: "invalid environment variable"},
		{name: "two names", args: []string{"a", "b"}, want: "at most 1 positional arg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runBloodCmd(t, "Package {}\n", tt.buildErr, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestExecuteBloodBuildNeedsProject(t *testing.T) {
	err := executeBloodBuild(nil, bloodBuildParams{})
	if err == nil || !strings.Contains(err.Error(), "gol build blood <name>") {
		t.Errorf("error = %v", err)
	}
}

func TestExecuteBloodBuildNotAGolemRepo(t *testing.T) {
	initTestDeps(t)
	t.Chdir(t.TempDir())
	err := executeBloodBuild(nil, bloodBuildParams{projectDir: t.TempDir()})
	if err == nil {
		t.Error("expected an error outside a golem repository")
	}
}
