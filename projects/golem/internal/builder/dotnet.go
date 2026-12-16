package builder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"
)

const (
	// DefaultDotnetBuildImage is the default Docker image for .NET builds.
	DefaultDotnetBuildImage = ImageRegistryPrefix + "build-dotnet" + defaultImageTag
)

// ErrBuildConfigNotFound is returned when project-build-config.yaml does not exist.
var ErrBuildConfigNotFound = errors.New("project-build-config.yaml not found")

// DotnetBuildConfigEntry represents a single project entry in a publish or pack list.
type DotnetBuildConfigEntry struct {
	Project   string `yaml:"project"`
	ExtraArgs string `yaml:"extraArgs,omitempty"`
}

// DotnetBuildConfig represents the contents of project-build-config.yaml.
type DotnetBuildConfig struct {
	Publish        []DotnetBuildConfigEntry `yaml:"publish,omitempty"`
	Pack           []DotnetBuildConfigEntry `yaml:"pack,omitempty"`
	TestCategories []string                 `yaml:"testCategories,omitempty"`
	ExtraCommands  []string                 `yaml:"extraCommands,omitempty"`
}

// ParseDotnetBuildConfig reads and parses project-build-config.yaml from projectDir.
// Returns ErrBuildConfigNotFound if the file does not exist.
func ParseDotnetBuildConfig(projectDir string) (*DotnetBuildConfig, error) {
	configPath := filepath.Join(projectDir, "project-build-config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrBuildConfigNotFound
		}
		return nil, fmt.Errorf("reading project-build-config.yaml: %w", err)
	}

	var config DotnetBuildConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("parsing project-build-config.yaml: %w", err)
	}
	return &config, nil
}

// SuggestBuildConfig returns a suggested project-build-config.yaml content string.
// It uses csproj detection to tailor the suggestion. Defaults to publish.
func SuggestBuildConfig(projectDir string) string {
	pt, reason := DetectDotnetProjectType(projectDir)
	// Only suggest pack if a csproj was explicitly detected as a library.
	// When no csproj files exist or detection is ambiguous, default to publish.
	if pt == ProjectTypeLibrary && !strings.Contains(reason, "no .csproj") {
		return `pack:
  - project: <YourProject>/<YourProject>.csproj`
	}
	return `publish:
  - project: <YourProject>/<YourProject>.csproj
    extraArgs: "" # optional extra args to pass to the publish command`
}

// DotnetBuildOptions configures a .NET project build.
type DotnetBuildOptions struct {
	// ProjectDir is the path to the .NET project directory (contains .sln + project-build-config.yaml).
	ProjectDir string
	// ProjectName is the project name for artifact output.
	ProjectName string
	// ArtifactDir is the output directory for build artifacts.
	// Defaults to artifacts/projects/<ProjectName> if empty.
	ArtifactDir string
	// BuildImage is the Docker image for builds (entrypoint: build_test_publish.sh).
	// Defaults to DefaultDotnetBuildImage if empty.
	BuildImage string
	// SkipValidation skips running tests and other validation steps.
	SkipValidation bool
	// Semver is the semantic version string passed to the build.
	Semver string
	// PullPolicy controls the Docker pull behaviour ("always", "missing", or "never").
	// Defaults to DefaultPullPolicy if empty.
	PullPolicy string
	// ExtraArgs are pass-through arguments forwarded verbatim to the build
	// container's entrypoint, appended after golem's own arguments.
	ExtraArgs []string
	// ExtraEnv are extra "KEY=VALUE" (or bare "KEY") environment variables
	// forwarded to the container as "-e KEY=VALUE", appended after golem's
	// own -e flags so caller-supplied values win.
	ExtraEnv []string
}

// resolveDotnetDefaults fills in default values for unset optional fields.
func (o *DotnetBuildOptions) resolveDotnetDefaults() {
	if o.ArtifactDir == "" {
		o.ArtifactDir = filepath.Join("artifacts", "projects", o.ProjectName)
	}
	if o.BuildImage == "" {
		o.BuildImage = ResolveDefaultImage(DefaultDotnetBuildImage)
	} else {
		o.BuildImage = qualifyBuildImage(o.BuildImage)
	}
	if o.PullPolicy == "" {
		o.PullPolicy = DefaultPullPolicy
	}
	o.PullPolicy = EffectivePullPolicy(o.BuildImage, o.PullPolicy)
}

// BuildDotnetProject builds a .NET project using the dotnet-sdk container.
// The container's entrypoint (build_test_publish.sh) handles solution discovery,
// building, testing, and publishing/packing.
//
// Commands are determined from project-build-config.yaml:
//   - publish entries → append "publish"
//   - pack entries → append "pack"
//   - both → append "publish,pack"
//
// The yaml file must exist; if missing the command fails with a suggested example.
func BuildDotnetProject(opts DotnetBuildOptions) error {
	opts.resolveDotnetDefaults()

	if err := ValidatePullPolicy(opts.PullPolicy); err != nil {
		return err
	}
	if err := ValidateEnvVars(opts.ExtraEnv); err != nil {
		return err
	}

	absDir, err := filepath.Abs(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("resolving project directory: %w", err)
	}

	// Validate that a .sln file exists
	slnMatches, err := filepath.Glob(filepath.Join(absDir, "*.sln"))
	if err != nil {
		return fmt.Errorf("searching for .sln files: %w", err)
	}
	if len(slnMatches) == 0 {
		return fmt.Errorf("no .sln file found in %s", opts.ProjectDir)
	}

	// Parse project-build-config.yaml to determine commands
	config, err := ParseDotnetBuildConfig(absDir)
	if err != nil {
		if errors.Is(err, ErrBuildConfigNotFound) {
			suggestion := SuggestBuildConfig(absDir)
			return fmt.Errorf("project-build-config.yaml not found in %s.\nThis file is required. Create one with the following content:\n\n%s", opts.ProjectDir, suggestion)
		}
		return err
	}

	if len(config.Publish) == 0 && len(config.Pack) == 0 {
		return fmt.Errorf("project-build-config.yaml in %s must have at least one 'publish' or 'pack' entry", opts.ProjectDir)
	}

	// Build commands list: always build, optionally test, then publish/pack from config
	cmdParts := []string{"build"}
	if !opts.SkipValidation {
		cmdParts = append(cmdParts, "test")
	}
	if len(config.Publish) > 0 {
		cmdParts = append(cmdParts, "publish")
	}
	if len(config.Pack) > 0 {
		cmdParts = append(cmdParts, "pack")
	}
	commands := strings.Join(cmdParts, ",")

	log.Infof("Building %s (.NET) with commands: %s", opts.ProjectName, commands)

	// Run build via Docker
	args := []string{
		"run", "--rm", "--pull", opts.PullPolicy,
	}
	args = append(args, DockerEnvArgs(opts.ExtraEnv)...)
	args = append(args,
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/app", filepath.ToSlash(absDir)),
		opts.BuildImage,
		"--commands", commands,
		"--version", opts.Semver,
	)
	args = append(args, opts.ExtraArgs...)

	if err := runDockerWithLabel(fmt.Sprintf("dotnet build %s", opts.ProjectName), args...); err != nil {
		return fmt.Errorf("dotnet build failed: %w", err)
	}

	if err := copyBuildArtifacts(filepath.Join(absDir, "artifacts"), opts.ArtifactDir); err != nil {
		return err
	}

	return nil
}
