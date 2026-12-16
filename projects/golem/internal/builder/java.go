package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"
)

const (
	// DefaultJavaBuildImage is the default Docker image for Maven builds.
	DefaultJavaBuildImage = ImageRegistryPrefix + "build-maven" + defaultImageTag
	// DefaultJavaContainerMountDir is the default mount directory inside the container.
	DefaultJavaContainerMountDir = "/home/build"
)

// JavaBuildOptions configures a Java/Maven project build.
type JavaBuildOptions struct {
	// ProjectDir is the path to the Java project directory (contains pom.xml).
	ProjectDir string
	// ProjectName is the project name for build output.
	ProjectName string
	// ArtifactDir is the output directory for build artifacts.
	// Defaults to artifacts/projects/<ProjectName> if empty.
	ArtifactDir string
	// BuildImage is the Docker image for Maven builds.
	// Defaults to DefaultJavaBuildImage if empty.
	BuildImage string
	// ContainerMountDir is the mount directory inside the container.
	// Defaults to DefaultJavaContainerMountDir if empty.
	ContainerMountDir string
	// BuildArgs contains additional Maven arguments.
	BuildArgs string
	// SkipValidation skips tests by passing -DskipTests to Maven.
	SkipValidation bool
	// IsCI indicates a CI environment (skips Spotless formatting).
	IsCI bool
	// Semver is the semantic version string passed to the build.
	Semver string
	// M2Home is the local Maven repository path (required for Spotless).
	M2Home string
	// ProjectType indicates whether this is an executable or library project.
	ProjectType ProjectType
	// PullPolicy controls the Docker pull behaviour ("always", "missing", or "never").
	// Defaults to DefaultPullPolicy if empty.
	PullPolicy string
	// ExtraArgs are pass-through arguments (from a trailing "--" on the CLI)
	// appended verbatim to the container entrypoint's argument list, after
	// the args produced by BuildArgs. Unlike BuildArgs, which is a single
	// space-split string, ExtraArgs preserves each argument exactly as
	// given (no re-splitting), which matters for values containing spaces.
	ExtraArgs []string
	// ExtraEnv are extra "-e KEY=VALUE" (or bare "-e KEY") entries appended
	// to the docker run invocation after golem's own -e flags, so that
	// caller-supplied values win (Docker's last -e for a given key wins).
	ExtraEnv []string
}

// resolveJavaDefaults fills in default values for unset optional fields.
func (o *JavaBuildOptions) resolveJavaDefaults() {
	if o.ProjectName == "" && o.ProjectDir != "" {
		if abs, err := filepath.Abs(o.ProjectDir); err == nil {
			o.ProjectName = filepath.Base(abs)
		}
	}
	if o.ArtifactDir == "" && o.ProjectName != "" {
		o.ArtifactDir = filepath.Join("artifacts", "projects", o.ProjectName)
	}
	if o.BuildImage == "" {
		o.BuildImage = ResolveDefaultImage(DefaultJavaBuildImage)
	} else {
		o.BuildImage = qualifyBuildImage(o.BuildImage)
	}
	if o.ContainerMountDir == "" {
		o.ContainerMountDir = DefaultJavaContainerMountDir
	}
	if o.PullPolicy == "" {
		o.PullPolicy = DefaultPullPolicy
	}
	o.PullPolicy = EffectivePullPolicy(o.BuildImage, o.PullPolicy)
}

// BuildJavaProject builds a Java project using Maven inside Docker.
// It runs Spotless formatting first (local only), then executes the
// Maven build via the containerized build image.
func BuildJavaProject(opts JavaBuildOptions) error {
	opts.resolveJavaDefaults()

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

	// Verify pom.xml exists
	if _, err := os.Stat(filepath.Join(absDir, "pom.xml")); err != nil {
		return fmt.Errorf("pom.xml not found in %s: %w", opts.ProjectDir, err)
	}

	// Run Spotless formatting (local only)
	if !opts.IsCI {
		if err := runSpotless(absDir, opts.M2Home); err != nil {
			return fmt.Errorf("spotless formatting failed: %w", err)
		}
	}

	// Construct container entrypoint arguments
	// These args are passed to the container's entrypoint script, not directly to mvn.
	var containerArgs []string
	if opts.SkipValidation {
		containerArgs = append(containerArgs, "-DskipTests,package")
	} else {
		containerArgs = append(containerArgs, "package")
	}
	containerArgs = append(containerArgs, "--version", opts.Semver, "--name", opts.ProjectName)
	if opts.BuildArgs != "" {
		containerArgs = append(containerArgs, strings.Fields(opts.BuildArgs)...)
	}
	containerArgs = append(containerArgs, opts.ExtraArgs...)

	log.Infof("Building %s (Java/Maven, %s)", opts.ProjectName, opts.ProjectType)

	// Build m2 mount arg if M2_HOME is available
	dockerArgs := []string{
		"run", "--rm", "--pull", opts.PullPolicy,
	}
	if opts.M2Home != "" {
		dockerArgs = append(dockerArgs,
			"--mount", fmt.Sprintf("type=bind,src=%s,dst=/app/.m2", filepath.ToSlash(opts.M2Home)))
	}
	dockerArgs = append(dockerArgs, DockerEnvArgs(opts.ExtraEnv)...)
	dockerArgs = append(dockerArgs,
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=%s", filepath.ToSlash(absDir), opts.ContainerMountDir),
		opts.BuildImage,
	)
	dockerArgs = append(dockerArgs, containerArgs...)

	if err := runDockerWithLabel(fmt.Sprintf("maven build %s", opts.ProjectName), dockerArgs...); err != nil {
		return fmt.Errorf("maven build failed: %w", err)
	}

	return copyBuildArtifacts(filepath.Join(absDir, "artifacts"), opts.ArtifactDir)
}

// runSpotless applies Spotless code formatting locally.
// Requires Maven (mvn) to be installed and M2_HOME to be set.
func runSpotless(absDir, m2Home string) error {
	if m2Home == "" {
		log.Warnf("M2_HOME not set, skipping Spotless formatting")
		return nil
	}

	pomPath := filepath.Join(absDir, "pom.xml")
	log.Infof("Applying Spotless formatting")

	cmd := exec.Command("mvn", "spotless:apply", "-f", pomPath)
	return Runner.RunCmd("spotless:apply", cmd)
}
