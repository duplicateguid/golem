package build

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"

	"github.com/spf13/cobra"
)

// Package-level function variables for Java build external calls.
var (
	buildJavaProjectFn      = builder.BuildJavaProject
	detectJavaProjectTypeFn = builder.DetectJavaProjectType
)

func newJavaCmd() *cobra.Command {
	var (
		javaProjectDir     string
		javaProjectName    string
		javaArtifactDir    string
		javaBuildImage     string
		javaBuildArgs      string
		javaContainerMount string
		javaProjectType    string
		javaPullPolicy     string
		javaEnv            []string
	)

	cmd := &cobra.Command{
		Use:   "java [name]",
		Short: "Build a Java/Maven project",
		Long: `Build a Java/Maven project using a containerized Maven build.

This command replaces the generic java.yml task file, building Java
projects directly without requiring Taskfile includes. It runs Maven
inside Docker, with optional Spotless code formatting (local only).

Project type is automatically detected (executable vs library) based on
the pom.xml packaging element. Use --type to override.

For both types: Maven goal is 'package'. The main benefit of type
detection is inference and messaging.

The project directory should contain a pom.xml file. Spotless formatting
requires the M2_HOME environment variable to be set locally.

Examples:
  gol build java myapp
  gol build java myapp --type library
  gol build java myapp --skip-validation
  gol build java --project-dir ./projects/myapp --project-name myapp
  gol build java --project-dir ./projects/myapp --project-name myapp --skip-validation
  gol build java --project-dir . --project-name myapp --build-args "-Pproduction"
  gol build java --project-dir ./projects/myapp --project-name myapp --artifact-dir ./artifacts/projects/myapp
  gol build java myapp --env MAVEN_OPTS=-Xmx2g -- -DskipITs

Pass-through support:
  --env KEY=VALUE (repeatable) forwards an extra "-e KEY=VALUE" to the
  build container, after golem's own -e flags so the caller wins.
  A trailing "--" forwards everything after it verbatim to the container
  entrypoint, after any --build-args.`,
		Args: maxPositionalArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, cmdrunner.LiveRunE("Build", "project", func(cmd *cobra.Command, args []string) error {
			positional, passthrough := splitDashArgs(cmd, args)
			if err := executeJavaBuild(positional, javaBuildParams{
				projectDir:     javaProjectDir,
				projectName:    javaProjectName,
				artifactDir:    javaArtifactDir,
				buildImage:     javaBuildImage,
				buildArgs:      javaBuildArgs,
				containerMount: javaContainerMount,
				projectType:    javaProjectType,
				pullPolicy:     javaPullPolicy,
				extraArgs:      passthrough,
				extraEnv:       javaEnv,
			}); err != nil {
				return err
			}
			cmdlog.Println("Java build complete")
			return nil
		})),
	}

	cmd.Flags().StringVar(&javaProjectDir, "project-dir", "", "Path to the Java project directory (derived from positional name if not set)")
	cmd.Flags().StringVar(&javaProjectName, "project-name", "", "Project name for build output (derived from positional name if not set)")
	cmd.Flags().StringVar(&javaArtifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/<name>)")
	cmd.Flags().StringVar(&javaBuildImage, "build-image", "", "Docker image for Maven builds (default: "+builder.DefaultJavaBuildImage+")")
	cmd.Flags().StringVar(&javaBuildArgs, "build-args", "", "Additional Maven arguments")
	cmd.Flags().StringVar(&javaContainerMount, "container-mount-dir", "", "Mount directory inside container (default: "+builder.DefaultJavaContainerMountDir+")")
	cmd.Flags().StringVar(&javaProjectType, "type", "", "Project type: executable or library (auto-detected if not specified)")
	cmd.Flags().StringVar(&javaPullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the build image (always, missing, never)")
	cmd.Flags().StringVar(&javaPullPolicy, "pull", builder.DefaultPullPolicy, "Alias for --pull-policy")
	addPassthroughFlags(cmd, &javaEnv)

	return cmd
}

// javaBuildParams bundles the java command flags to keep
// executeJavaBuild's signature small.
type javaBuildParams struct {
	projectDir     string
	projectName    string
	artifactDir    string
	buildImage     string
	buildArgs      string
	containerMount string
	projectType    string
	pullPolicy     string
	// extraArgs are the arguments given after "--"; they are forwarded to
	// the build container's entrypoint after --build-args.
	extraArgs []string
	// extraEnv holds the repeatable --env values, forwarded to the build
	// container as `-e KEY=VALUE`.
	extraEnv []string
}

// executeJavaBuild contains the extracted logic from the java Run closure.
func executeJavaBuild(args []string, p javaBuildParams) error {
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
		return fmt.Errorf("project directory is required: use a positional name (gol build java <name>) or --project-dir")
	}
	if projectName == "" {
		projectName = filepath.Base(projectDir)
	}

	pType, err := resolveProjectType(p.projectType, projectDir, detectJavaProjectTypeFn)
	if err != nil {
		return err
	}

	_, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.ProgramVersion()

	opts := builder.JavaBuildOptions{
		ProjectDir:        projectDir,
		ProjectName:       projectName,
		ArtifactDir:       p.artifactDir,
		BuildImage:        p.buildImage,
		ContainerMountDir: p.containerMount,
		BuildArgs:         p.buildArgs,
		SkipValidation:    skipBuildValidation,
		IsCI:              detectCI(),
		Semver:            semver,
		M2Home:            os.Getenv("M2_HOME"),
		ProjectType:       pType,
		PullPolicy:        p.pullPolicy,
		ExtraArgs:         p.extraArgs,
		ExtraEnv:          p.extraEnv,
	}

	cmdlog.Printf("Building Java project %s (%s) with version %s\n", projectName, pType, semver)

	if err := buildJavaProjectFn(opts); err != nil {
		return fmt.Errorf("failed to build Java project: %w", err)
	}

	return nil
}
