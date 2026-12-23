package builder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDotnetBuildOptions_ResolveDefaults(t *testing.T) {
	opts := DotnetBuildOptions{
		ProjectDir:  "/some/project",
		ProjectName: "myapp",
	}
	opts.resolveDotnetDefaults()

	expectedArtifact := filepath.Join("artifacts", "projects", "myapp")
	if opts.ArtifactDir != expectedArtifact {
		t.Errorf("expected ArtifactDir %q, got %q", expectedArtifact, opts.ArtifactDir)
	}
	if opts.BuildImage != DefaultDotnetBuildImage {
		t.Errorf("expected BuildImage %q, got %q", DefaultDotnetBuildImage, opts.BuildImage)
	}
}

func TestDotnetBuildOptions_PreservesExplicitValues(t *testing.T) {
	opts := DotnetBuildOptions{
		ProjectDir:  "/some/project",
		ProjectName: "myapp",
		ArtifactDir: "/custom/artifacts",
		BuildImage:  "custom-dotnet:v1",
	}
	opts.resolveDotnetDefaults()

	if opts.ArtifactDir != "/custom/artifacts" {
		t.Errorf("expected ArtifactDir to remain '/custom/artifacts', got %q", opts.ArtifactDir)
	}
	if opts.BuildImage != "custom-dotnet:v1" {
		t.Errorf("expected BuildImage to remain 'custom-dotnet:v1', got %q", opts.BuildImage)
	}
}

func TestDotnetBuildOptions_PullPolicyDefaultsToAlways(t *testing.T) {
	opts := DotnetBuildOptions{ProjectDir: "/some/project", ProjectName: "myapp"}
	opts.resolveDotnetDefaults()

	if opts.PullPolicy != DefaultPullPolicy {
		t.Errorf("expected PullPolicy %q, got %q", DefaultPullPolicy, opts.PullPolicy)
	}
}

func TestDotnetBuildOptions_PreservesExplicitPullPolicy(t *testing.T) {
	opts := DotnetBuildOptions{ProjectDir: "/some/project", ProjectName: "myapp", PullPolicy: "never"}
	opts.resolveDotnetDefaults()

	if opts.PullPolicy != "never" {
		t.Errorf("expected PullPolicy %q, got %q", "never", opts.PullPolicy)
	}
}

func TestBuildDotnetProject_PullPolicyInDockerArgs(t *testing.T) {
	tests := []struct {
		name       string
		pullPolicy string
	}{
		{name: "default-pull-policy", pullPolicy: ""},
		{name: "explicit-never", pullPolicy: "never"},
		{name: "explicit-missing", pullPolicy: "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeSln(t, tmp)
			writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildDotnetProject(DotnetBuildOptions{
				ProjectDir:     tmp,
				ProjectName:    "myapp",
				SkipValidation: true,
				Semver:         "1.0.0",
				PullPolicy:     tt.pullPolicy,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			expectedPolicy := tt.pullPolicy
			if expectedPolicy == "" {
				expectedPolicy = DefaultPullPolicy
			}

			if len(fake.Args) == 0 {
				t.Fatal("expected at least one command invocation")
			}
			args := fake.Args[0]
			found := false
			for i, arg := range args {
				if arg == "--pull" && i+1 < len(args) && args[i+1] == expectedPolicy {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected docker args to contain --pull %s, got %v", expectedPolicy, args)
			}
		})
	}
}

// TestBuildDotnetProject_NoPassthroughArgsUnchanged locks in that omitting
// ExtraArgs/ExtraEnv produces the exact same docker argument slice as before
// pass-through support was added.
func TestBuildDotnetProject_NoPassthroughArgsUnchanged(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	absDir, err := filepath.Abs(tmp)
	if err != nil {
		t.Fatalf("resolving abs dir: %v", err)
	}

	err = BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: true,
		Semver:         "1.0.0",
		PullPolicy:     "never",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command invocation")
	}
	want := []string{
		"docker", "run", "--rm", "--pull", "never",
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/app", filepath.ToSlash(absDir)),
		DefaultDotnetBuildImage,
		"--commands", "build,publish",
		"--version", "1.0.0",
	}
	got := fake.Args[0]
	if len(got) != len(want) {
		t.Fatalf("expected docker args %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("docker arg[%d]: expected %q, got %q (full: %v)", i, want[i], got[i], got)
		}
	}
}

// TestBuildDotnetProject_PassthroughEnvAndArgs covers the ordering and
// validation rules for ExtraEnv/ExtraArgs pass-through.
func TestBuildDotnetProject_PassthroughEnvAndArgs(t *testing.T) {
	tests := []struct {
		name        string
		extraEnv    []string
		extraArgs   []string
		wantErr     string
		wantEnvArgs []string // expected "-e" pairs in order, appended after --pull policy
	}{
		{
			name:        "single-env",
			extraEnv:    []string{"FOO=bar"},
			wantEnvArgs: []string{"-e", "FOO=bar"},
		},
		{
			name:        "multiple-env",
			extraEnv:    []string{"FOO=bar", "BAZ=qux"},
			wantEnvArgs: []string{"-e", "FOO=bar", "-e", "BAZ=qux"},
		},
		{
			name:        "env-value-with-comma-survives-intact",
			extraEnv:    []string{"FLAGS=a,b,c"},
			wantEnvArgs: []string{"-e", "FLAGS=a,b,c"},
		},
		{
			name:     "invalid-env-rejected",
			extraEnv: []string{"1BAD=nope"},
			wantErr:  "invalid environment variable",
		},
		{
			name:      "passthrough-args-present",
			extraArgs: []string{"--no-restore", "-v"},
		},
		{
			name:      "empty-passthrough-args-nil",
			extraArgs: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeSln(t, tmp)
			writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			err := BuildDotnetProject(DotnetBuildOptions{
				ProjectDir:     tmp,
				ProjectName:    "myapp",
				SkipValidation: true,
				Semver:         "1.0.0",
				PullPolicy:     "never",
				ExtraEnv:       tt.extraEnv,
				ExtraArgs:      tt.extraArgs,
			})

			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) == 0 {
				t.Fatal("expected at least one command invocation")
			}
			got := fake.Args[0]

			// The -e flags (if any) must come immediately after "--pull never".
			pullIdx := -1
			for i, arg := range got {
				if arg == "--pull" {
					pullIdx = i
					break
				}
			}
			if pullIdx < 0 {
				t.Fatalf("expected --pull in docker args, got %v", got)
			}
			envStart := pullIdx + 2 // skip "--pull" and its value
			gotEnvArgs := got[envStart : envStart+len(tt.wantEnvArgs)]
			for i := range tt.wantEnvArgs {
				if gotEnvArgs[i] != tt.wantEnvArgs[i] {
					t.Errorf("env arg[%d]: expected %q, got %q (full: %v)", i, tt.wantEnvArgs[i], gotEnvArgs[i], got)
				}
			}
			// Anything right after the expected -e block must be --mount, not
			// another -e, proving caller env doesn't leak past golem's own args.
			afterEnv := got[envStart+len(tt.wantEnvArgs)]
			if afterEnv != "--mount" {
				t.Errorf("expected --mount immediately after env args, got %q (full: %v)", afterEnv, got)
			}

			// ExtraArgs must be the trailing suffix of the docker args, after
			// "--version <semver>".
			if len(tt.extraArgs) == 0 {
				last := got[len(got)-1]
				if last == "--no-restore" || last == "-v" {
					t.Errorf("did not expect extra args in %v", got)
				}
				return
			}
			gotTail := got[len(got)-len(tt.extraArgs):]
			for i := range tt.extraArgs {
				if gotTail[i] != tt.extraArgs[i] {
					t.Errorf("extra arg[%d]: expected %q, got %q (full: %v)", i, tt.extraArgs[i], gotTail[i], got)
				}
			}
			versionIdx := len(got) - len(tt.extraArgs) - 1
			if got[versionIdx-1] != "--version" {
				t.Errorf("expected extra args to follow --version <semver>, got %v", got)
			}
		})
	}
}

// --- ParseDotnetBuildConfig tests ---

func TestParseDotnetBuildConfig_PublishOnly(t *testing.T) {
	tmp := t.TempDir()
	yaml := `publish:
  - project: MyApp/MyApp.csproj
    extraArgs: ""
`
	if err := os.WriteFile(filepath.Join(tmp, "build-config.yaml"), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseDotnetBuildConfig(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(config.Publish) != 1 {
		t.Fatalf("expected 1 publish entry, got %d", len(config.Publish))
	}
	if config.Publish[0].Project != "MyApp/MyApp.csproj" {
		t.Errorf("expected project 'MyApp/MyApp.csproj', got %q", config.Publish[0].Project)
	}
	if len(config.Pack) != 0 {
		t.Errorf("expected 0 pack entries, got %d", len(config.Pack))
	}
}

func TestParseDotnetBuildConfig_PackOnly(t *testing.T) {
	tmp := t.TempDir()
	yaml := `pack:
  - project: MyLib/MyLib.csproj
`
	if err := os.WriteFile(filepath.Join(tmp, "build-config.yaml"), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseDotnetBuildConfig(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(config.Pack) != 1 {
		t.Fatalf("expected 1 pack entry, got %d", len(config.Pack))
	}
	if config.Pack[0].Project != "MyLib/MyLib.csproj" {
		t.Errorf("expected project 'MyLib/MyLib.csproj', got %q", config.Pack[0].Project)
	}
	if len(config.Publish) != 0 {
		t.Errorf("expected 0 publish entries, got %d", len(config.Publish))
	}
}

func TestParseDotnetBuildConfig_Both(t *testing.T) {
	tmp := t.TempDir()
	yaml := `publish:
  - project: MyApp/MyApp.csproj
pack:
  - project: MyLib/MyLib.csproj
`
	if err := os.WriteFile(filepath.Join(tmp, "build-config.yaml"), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseDotnetBuildConfig(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(config.Publish) != 1 {
		t.Errorf("expected 1 publish entry, got %d", len(config.Publish))
	}
	if len(config.Pack) != 1 {
		t.Errorf("expected 1 pack entry, got %d", len(config.Pack))
	}
}

func TestParseDotnetBuildConfig_Missing(t *testing.T) {
	tmp := t.TempDir()

	_, err := ParseDotnetBuildConfig(tmp)
	if err == nil {
		t.Fatal("expected error for missing config")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected 'not found' in error, got %q", err.Error())
	}
}

func TestParseDotnetBuildConfig_Invalid(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "build-config.yaml"), []byte(":\ninvalid: [yaml"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseDotnetBuildConfig(tmp)
	if err == nil {
		t.Fatal("expected error for invalid yaml")
	}
	if !strings.Contains(err.Error(), "parsing") {
		t.Errorf("expected 'parsing' in error, got %q", err.Error())
	}
}

// --- SuggestBuildConfig tests ---

func TestSuggestBuildConfig_Executable(t *testing.T) {
	tmp := t.TempDir()
	csproj := `<Project><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyApp.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	suggestion := SuggestBuildConfig(tmp)
	if !strings.Contains(suggestion, "publish") {
		t.Errorf("expected suggestion to contain 'publish', got %q", suggestion)
	}
}

func TestSuggestBuildConfig_Library(t *testing.T) {
	tmp := t.TempDir()
	csproj := `<Project><PropertyGroup><OutputType>Library</OutputType></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyLib.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	suggestion := SuggestBuildConfig(tmp)
	if !strings.Contains(suggestion, "pack") {
		t.Errorf("expected suggestion to contain 'pack', got %q", suggestion)
	}
}

func TestSuggestBuildConfig_NoCsproj(t *testing.T) {
	tmp := t.TempDir()

	suggestion := SuggestBuildConfig(tmp)
	if !strings.Contains(suggestion, "publish") {
		t.Errorf("expected suggestion to default to 'publish', got %q", suggestion)
	}
}

// --- BuildDotnetProject tests ---

// writeBuildConfigYaml is a test helper that writes a build-config.yaml in dir.
func writeBuildConfigYaml(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "build-config.yaml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// writeSln is a test helper that creates a dummy .sln file in dir.
func writeSln(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "Test.sln"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildDotnetProject_WithTests(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "dotnet build myapp" {
		t.Errorf("expected command 'dotnet build myapp', got %q", fake.Commands[0])
	}
}

func TestBuildDotnetProject_SkipValidation(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: true,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestBuildDotnetProject_PackWithTests(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "pack:\n  - project: MyLib/MyLib.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "mylib",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "dotnet build mylib" {
		t.Errorf("expected command 'dotnet build mylib', got %q", fake.Commands[0])
	}
}

func TestBuildDotnetProject_PackSkipValidation(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "pack:\n  - project: MyLib/MyLib.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "mylib",
		SkipValidation: true,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "dotnet build mylib" {
		t.Errorf("expected command 'dotnet build mylib', got %q", fake.Commands[0])
	}
}

func TestBuildDotnetProject_PublishWithTests(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "dotnet build myapp" {
		t.Errorf("expected command 'dotnet build myapp', got %q", fake.Commands[0])
	}
}

func TestBuildDotnetProject_BothPublishAndPack(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\npack:\n  - project: MyLib/MyLib.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(fake.Commands), fake.Commands)
	}

	if fake.Commands[0] != "dotnet build myapp" {
		t.Errorf("expected command 'dotnet build myapp', got %q", fake.Commands[0])
	}
}

func TestBuildDotnetProject_NoYaml(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error when build-config.yaml is missing")
	}
	if !strings.Contains(err.Error(), "build-config.yaml not found") {
		t.Errorf("expected 'build-config.yaml not found' in error, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "publish") {
		t.Errorf("expected suggestion containing 'publish' in error, got %q", err.Error())
	}
}

func TestBuildDotnetProject_RenamedYaml(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	if err := os.WriteFile(filepath.Join(tmp, "project-build-config.yaml"), []byte("publish:\n  - project: MyApp/MyApp.csproj\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{ProjectDir: tmp, ProjectName: "myapp", Semver: "1.0.0"})

	if err == nil {
		t.Fatal("expected error when only project-build-config.yaml exists")
	}
	if !strings.Contains(err.Error(), "Rename yours to build-config.yaml") {
		t.Errorf("expected the error to ask for a rename, got %q", err.Error())
	}
	if len(fake.Commands) != 0 {
		t.Errorf("expected no container to run, got %v", fake.Commands)
	}
}

func TestBuildDotnetProject_NoSln(t *testing.T) {
	tmp := t.TempDir()
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error when .sln is missing")
	}
	if !strings.Contains(err.Error(), ".sln") {
		t.Errorf("expected '.sln' in error, got %q", err.Error())
	}
}

func TestBuildDotnetProject_EmptyYaml(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "testCategories:\n  - UnitTest\n")

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: false,
		Semver:         "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error when yaml has no publish or pack entries")
	}
	if !strings.Contains(err.Error(), "at least one") {
		t.Errorf("expected 'at least one' in error, got %q", err.Error())
	}
}

// --- Additional coverage tests ---

func TestParseDotnetBuildConfig_EmptyFile(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "build-config.yaml"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseDotnetBuildConfig(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(config.Publish) != 0 || len(config.Pack) != 0 {
		t.Errorf("expected empty config, got publish=%d pack=%d", len(config.Publish), len(config.Pack))
	}
}

func TestSuggestBuildConfig_MalformedCsproj(t *testing.T) {
	tmp := t.TempDir()
	// Write a csproj that cannot be parsed as valid XML
	if err := os.WriteFile(filepath.Join(tmp, "Bad.csproj"), []byte("<Project><unclosed"), 0644); err != nil {
		t.Fatal(err)
	}

	suggestion := SuggestBuildConfig(tmp)
	// Malformed XML causes OutputType detection to fail, defaulting to library → "pack"
	if !strings.Contains(suggestion, "pack") {
		t.Errorf("expected suggestion to contain 'pack' for malformed csproj (defaults to library), got %q", suggestion)
	}
}

func TestBuildDotnetProject_ConfigSuggestionForLibrary(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	// Write a library-type csproj so the suggestion says "pack"
	csproj := `<Project><PropertyGroup><OutputType>Library</OutputType></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyLib.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "mylib",
		Semver:      "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error when build-config.yaml is missing")
	}
	if !strings.Contains(err.Error(), "pack") {
		t.Errorf("expected suggestion to contain 'pack' for library project, got %q", err.Error())
	}
}

func TestBuildDotnetProject_RunnerError(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	_, cleanup := installFakeRunner(errors.New("docker daemon not running"))
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:  tmp,
		ProjectName: "myapp",
		Semver:      "1.0.0",
	})

	if err == nil {
		t.Fatal("expected error from runner, got nil")
	}
	if !strings.Contains(err.Error(), "dotnet build failed") {
		t.Errorf("expected 'dotnet build failed' in error, got %q", err.Error())
	}
}

// ── BuildDotnetProject artifact copy test ──────────────────────────────────

// TestBuildDotnetProject_MountArgUsesForwardSlashes verifies that the --mount value
// passed to docker contains only forward slashes in the src= segment.
// On Windows, filepath.ToSlash converts backslashes; this test documents the
// contract and catches regressions if the ToSlash call is ever removed.
func TestBuildDotnetProject_MountArgUsesForwardSlashes(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		SkipValidation: true,
		Semver:         "1.0.0",
		BuildImage:     "test-image:latest",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	args := fake.Args[0]
	for i, arg := range args {
		if arg == "--mount" && i+1 < len(args) {
			mountVal := args[i+1]
			if strings.Contains(mountVal, `\`) {
				t.Errorf("mount arg contains backslash, want forward slashes only: %q", mountVal)
			}
			if !strings.HasPrefix(mountVal, "type=bind,src=") {
				t.Errorf("mount arg has unexpected format: %q", mountVal)
			}
			return
		}
	}
	t.Error("--mount flag not found in docker args")
}

func TestBuildDotnetProject_CopiesArtifacts(t *testing.T) {
	tmp := t.TempDir()
	writeSln(t, tmp)
	writeBuildConfigYaml(t, tmp, "publish:\n  - project: MyApp/MyApp.csproj\n")

	// The runner simulates the build creating artifacts inside the project dir
	srcArtifacts := filepath.Join(tmp, "artifacts")
	runner := &fileCreatingRunner{
		fakeRunner: &fakeRunner{},
		files: map[string]string{
			filepath.Join(srcArtifacts, "MyApp.dll"):          "binary-content",
			filepath.Join(srcArtifacts, "sub", "config.json"): "{}",
		},
	}
	orig := Runner
	Runner = runner
	defer func() { Runner = orig }()

	artifactDir := filepath.Join(t.TempDir(), "output")

	err := BuildDotnetProject(DotnetBuildOptions{
		ProjectDir:     tmp,
		ProjectName:    "myapp",
		ArtifactDir:    artifactDir,
		SkipValidation: true,
		Semver:         "1.0.0",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify artifacts were copied
	data, err := os.ReadFile(filepath.Join(artifactDir, "MyApp.dll"))
	if err != nil {
		t.Fatalf("expected MyApp.dll in artifact dir: %v", err)
	}
	if string(data) != "binary-content" {
		t.Errorf("expected 'binary-content', got %q", string(data))
	}
}
