package build

import (
	"fmt"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"

	"github.com/spf13/cobra"
)

// Package-level function variable for dotnet external calls.
var buildDotnetProjectFn = builder.BuildDotnetProject

func newDotnetCmd() *cobra.Command {
	var (
		dotnetProjectDir  string
		dotnetProjectName string
		dotnetArtifactDir string
		dotnetBuildImage  string
		dotnetPullPolicy  string
		dotnetEnv         []string
	)

	cmd := &cobra.Command{
		Use:   "dotnet [name]",
		Short: "Build a .NET project",
		Long: `Build a .NET project using the dotnet-sdk container.

This command replaces the generic dotnet.yml task file, building .NET
projects directly without requiring Taskfile includes. The dotnet-sdk
container's entrypoint (build_test_publish.sh) handles solution discovery,
building, testing, and publishing/packing.

The project directory must contain a .sln file and a project-build-config.yaml.
The yaml file determines which commands run:
  - publish entries → runs dotnet publish
  - pack entries   → runs dotnet pack
  - both           → runs both publish and pack

If project-build-config.yaml is missing, the command will fail with a
suggested example based on your project structure.

Use --env KEY=VALUE (repeatable) to forward extra environment variables to
the build container as "-e KEY=VALUE"; caller values are applied after
golem's own -e flags, so they win. Use a trailing "--" to forward arbitrary
arguments verbatim to the build container's entrypoint.

Examples:
  gol build dotnet myapp
  gol build dotnet myapp --skip-validation
  gol build dotnet --project-dir ./projects/myapp --project-name myapp
  gol build dotnet myapp --env NUGET_XMLDOC_MODE=skip -- --no-restore`,
		Args: maxPositionalArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, cmdrunner.LiveRunE("Build", "project", func(cmd *cobra.Command, args []string) error {
			positional, passthrough := splitDashArgs(cmd, args)
			if err := executeDotnetBuild(positional, dotnetBuildParams{
				projectDir:  dotnetProjectDir,
				projectName: dotnetProjectName,
				artifactDir: dotnetArtifactDir,
				buildImage:  dotnetBuildImage,
				pullPolicy:  dotnetPullPolicy,
				extraArgs:   passthrough,
				extraEnv:    dotnetEnv,
			}); err != nil {
				return err
			}
			cmdlog.Println(".NET build complete")
			return nil
		})),
	}

	cmd.Flags().StringVar(&dotnetProjectDir, "project-dir", "", "Path to the .NET project directory (derived from positional name if not set)")
	cmd.Flags().StringVar(&dotnetProjectName, "project-name", "", "Project name for artifact output (derived from positional name if not set)")
	cmd.Flags().StringVar(&dotnetArtifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/<name>)")
	cmd.Flags().StringVar(&dotnetBuildImage, "build-image", "", "Docker image for builds (default: "+builder.DefaultDotnetBuildImage+")")
	cmd.Flags().StringVar(&dotnetPullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the build image (always, missing, never)")
	cmd.Flags().StringVar(&dotnetPullPolicy, "pull", builder.DefaultPullPolicy, "Alias for --pull-policy")
	addPassthroughFlags(cmd, &dotnetEnv)

	return cmd
}

// dotnetBuildParams bundles the dotnet command flags to keep
// executeDotnetBuild's signature small.
type dotnetBuildParams struct {
	projectDir  string
	projectName string
	artifactDir string
	buildImage  string
	pullPolicy  string
	// extraArgs are the arguments given after "--"; they are forwarded
	// verbatim to the build container's entrypoint.
	extraArgs []string
	// extraEnv holds the repeatable --env values, forwarded to the build
	// container as `-e KEY=VALUE`.
	extraEnv []string
}

// executeDotnetBuild contains the extracted logic from the dotnet Run closure.
func executeDotnetBuild(args []string, p dotnetBuildParams) error {
	if p.pullPolicy != "" {
		if err := builder.ValidatePullPolicy(p.pullPolicy); err != nil {
			return err
		}
	}

	projectDir := p.projectDir
	projectName := p.projectName
	if len(args) > 0 {
		projectName = args[0]
	}

	if projectName != "" {
		if projectDir == "" {
			projectDir = resolveProjectDirFn(projectName, "")
		}
	}

	if projectDir == "" {
		return fmt.Errorf("project directory is required: use a positional name (gol build dotnet <name>) or --project-dir")
	}
	if projectName == "" {
		projectName = filepath.Base(projectDir)
	}

	_, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.VersionTag

	opts := builder.DotnetBuildOptions{
		ProjectDir:     projectDir,
		ProjectName:    projectName,
		ArtifactDir:    p.artifactDir,
		BuildImage:     p.buildImage,
		SkipValidation: skipBuildValidation,
		Semver:         semver,
		PullPolicy:     p.pullPolicy,
		ExtraArgs:      p.extraArgs,
		ExtraEnv:       p.extraEnv,
	}

	cmdlog.Printf("Building .NET project %s with version %s\n", projectName, semver)

	if err := buildDotnetProjectFn(opts); err != nil {
		return fmt.Errorf("failed to build .NET project: %w", err)
	}

	return nil
}
