package builder

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"udit.ca/golem/internal/preflight"
)

const (
	// DefaultBloodBuildImage is the default Docker image for Blood builds.
	DefaultBloodBuildImage = ImageRegistryPrefix + "build-blood" + defaultImageTag

	bloodPackageManifest   = "package.blood"
	bloodWorkspaceManifest = "workspace.blood"

	bloodStepCheck = "check"
	bloodStepTest  = "test"
	bloodStepLint  = "lint"
	bloodStepBuild = "build"

	// bloodArtifactsDir is where build.sh writes inside the project.
	bloodArtifactsDir = "artifacts"
	// bloodTestResultsDir is build.sh's folder for the test report.
	bloodTestResultsDir = "test-results"
	bloodUpdateKey      = "BLOOD_UPDATE"
	// bloodUpdateOn is the one value of BLOOD_UPDATE that build.sh acts on.
	bloodUpdateOn   = "1"
	bloodUpdateEnv  = bloodUpdateKey + "=" + bloodUpdateOn
	bloodVersionKey = "BLOOD_VERSION"

	// bloodBuildLabel starts the build's step name and its errors.
	bloodBuildLabel = "blood build"
)

// bloodContainerEnv is what golem sets in every Blood build container. The
// image runs as the host user, who has no home in it.
var bloodContainerEnv = []string{
	"HOME=/tmp",
	"BLOOD_CACHE_DIR=/tmp/blood-cache",
	"BLOOD_TOOLCHAIN_AUTO=1",
}

// BloodBuildOptions configures a Blood project build.
type BloodBuildOptions struct {
	// ProjectDir is the project directory (contains package.blood or
	// workspace.blood).
	ProjectDir string
	// ProjectName is the project name for artifact output and the name of
	// the program an executable build writes. Defaults to the base name of the
	// resolved project directory if empty.
	ProjectName string
	// ArtifactDir is the output directory for build artifacts.
	// Defaults to artifacts/projects/<ProjectName> if empty.
	ArtifactDir string
	// BuildImage is the Docker image for builds.
	// Defaults to DefaultBloodBuildImage if empty.
	BuildImage string
	// ProjectType decides whether a program is built. Detected if empty.
	ProjectType ProjectType
	// Entry is the entry point passed to "blood build". Empty leaves the
	// manifest's own entry.
	Entry string
	// UpdateBlood installs the latest Blood release even when no check is due.
	// Without it a CI build uses the release in the build image.
	UpdateBlood bool
	// BloodDir is the value of --blood-dir: nil when not given, empty to
	// mount nothing from the host.
	BloodDir *string
	// SkipValidation skips check, test and lint. A library still runs check.
	SkipValidation bool
	// SkipLint skips the lint step. Ignored when SkipValidation is set.
	SkipLint bool
	// PullPolicy controls the Docker pull behaviour ("always", "missing", or
	// "never"). Defaults to DefaultPullPolicy if empty.
	PullPolicy string
	// ExtraArgs are arguments forwarded verbatim to the image's build.sh after
	// golem's own, typically from a trailing "--".
	ExtraArgs []string
	// ExtraEnv are "KEY=VALUE" (or bare "KEY") entries appended after golem's
	// own environment, so a caller's value wins.
	ExtraEnv []string
}

// resolveBloodDefaults fills in default values for unset optional fields.
func (o *BloodBuildOptions) resolveBloodDefaults() {
	if o.ProjectName == "" {
		if abs, err := filepath.Abs(o.ProjectDir); err == nil {
			o.ProjectName = filepath.Base(abs)
		} else {
			o.ProjectName = filepath.Base(o.ProjectDir)
		}
	}
	if o.ArtifactDir == "" {
		o.ArtifactDir = filepath.Join(bloodArtifactsDir, "projects", o.ProjectName)
	}
	if o.BuildImage == "" {
		o.BuildImage = ResolveDefaultImage(DefaultBloodBuildImage)
	} else {
		o.BuildImage = qualifyBuildImage(o.BuildImage)
	}
	if o.PullPolicy == "" {
		o.PullPolicy = DefaultPullPolicy
	}
	o.PullPolicy = EffectivePullPolicy(o.BuildImage, o.PullPolicy)
}

// validate checks the options that need no file system access.
func (o *BloodBuildOptions) validate() error {
	if !isSafeProjectName(o.ProjectName) {
		return fmt.Errorf("%s: invalid project name %q: must contain only letters, digits, '.', '_', or '-' "+
			"and include at least one letter or digit. Rename the project directory or pass a valid --project-name",
			bloodBuildLabel, o.ProjectName)
	}
	switch o.ProjectType {
	case "", ProjectTypeExecutable, ProjectTypeLibrary:
	default:
		return fmt.Errorf("%s: unknown project type %q", bloodBuildLabel, o.ProjectType)
	}
	return ValidatePullPolicy(o.PullPolicy)
}

// buildsProgram reports whether the build step runs.
func (o *BloodBuildOptions) buildsProgram() bool {
	return o.ProjectType == ProjectTypeExecutable
}

// buildCommands assembles the comma-separated step list passed to build.sh.
func (o *BloodBuildOptions) buildCommands() string {
	if o.SkipValidation {
		if o.buildsProgram() {
			return bloodStepBuild
		}
		return bloodStepCheck
	}
	steps := []string{bloodStepCheck, bloodStepTest}
	if !o.SkipLint {
		steps = append(steps, bloodStepLint)
	}
	if o.buildsProgram() {
		steps = append(steps, bloodStepBuild)
	}
	return strings.Join(steps, ",")
}

// containerEnv returns the environment golem sets, before the host's and the
// caller's.
func (o *BloodBuildOptions) containerEnv() []string {
	env := append([]string{}, bloodContainerEnv...)
	if o.UpdateBlood {
		env = append(env, bloodUpdateEnv)
	}
	return env
}

// choosesRelease reports whether the caller picks the Blood release: with
// --update-blood, or with a non-empty BLOOD_VERSION or BLOOD_UPDATE=1 among the
// --env entries.
func (o *BloodBuildOptions) choosesRelease() bool {
	return o.UpdateBlood || o.extraEnvValue(bloodVersionKey) != "" ||
		o.extraEnvValue(bloodUpdateKey) == bloodUpdateOn
}

// extraEnvValue returns the value the --env entries give key in the container,
// empty when none does. As for "docker run", the last entry wins and one without
// "=" takes the host's value, or changes nothing when the host does not set it.
func (o *BloodBuildOptions) extraEnvValue(key string) string {
	value := ""
	for _, entry := range o.ExtraEnv {
		name, assigned, found := strings.Cut(entry, "=")
		if name != key {
			continue
		}
		if !found {
			if assigned, found = os.LookupEnv(key); !found {
				continue
			}
		}
		value = assigned
	}
	return value
}

// dockerArgs assembles the "docker run" arguments, creating the host folders
// the build mounts.
func (o *BloodBuildOptions) dockerArgs(absDir string) ([]string, error) {
	host, err := resolveLocalBloodHost(o.BloodDir, absDir, o.choosesRelease())
	if err != nil {
		return nil, err
	}
	hostArgs, err := host.DockerArgs()
	if err != nil {
		return nil, err
	}

	args := []string{"run", "--rm", "--pull", o.PullPolicy}
	args = append(args, DockerUserFlag()...)
	args = append(args, SupplementaryGroupArgs()...)
	args = append(args, DockerEnvArgs(o.containerEnv())...)
	args = append(args, hostArgs...)
	args = append(args, DockerEnvArgs(o.ExtraEnv)...)
	args = append(args,
		flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(absDir)),
		o.BuildImage,
		"--commands", o.buildCommands(),
		"--name", o.ProjectName,
	)
	if o.Entry != "" && o.buildsProgram() {
		args = append(args, "--entry", o.Entry)
	}
	return append(args, o.ExtraArgs...), nil
}

// resolveLocalBloodHost reads this machine's Blood install and package folder
// for a build of the project in projectDir, an absolute path.
// The user's folders are looked up only when something may be mounted, so that
// a CI build does not depend on them.
func resolveLocalBloodHost(bloodDir *string, projectDir string, choosesRelease bool) (BloodHost, error) {
	in := BloodHostInput{
		GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Getenv: os.Getenv,
		ProjectDir: projectDir, BloodDir: bloodDir, ChoosesRelease: choosesRelease,
	}
	if !preflight.IsCI() && (bloodDir == nil || *bloodDir != "") {
		var err error
		if in.HomeDir, err = os.UserHomeDir(); err != nil {
			return BloodHost{}, fmt.Errorf("%s: finding the home folder: %w; set HOME, or %s",
				bloodBuildLabel, err, bloodNoHostHint)
		}
		if in.CacheDir, err = os.UserCacheDir(); err != nil {
			return BloodHost{}, fmt.Errorf("%s: finding the cache folder: %w; set HOME or an absolute XDG_CACHE_HOME, or %s",
				bloodBuildLabel, err, bloodNoHostHint)
		}
	}
	return ResolveBloodHost(in)
}

// BuildBloodProject checks, tests, lints and builds a Blood project in the
// build-blood container, whose build.sh runs the steps and writes to
// /app/artifacts.
func BuildBloodProject(opts BloodBuildOptions) error {
	if strings.TrimSpace(opts.ProjectDir) == "" {
		return errors.New(bloodBuildLabel + ": project directory is required")
	}
	if err := ValidateEnvVars(opts.ExtraEnv); err != nil {
		return err
	}
	opts.resolveBloodDefaults()
	if err := opts.validate(); err != nil {
		return err
	}

	absDir, err := filepath.Abs(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("resolving project directory: %w", err)
	}
	if err := validateBloodProject(absDir, opts.ProjectDir); err != nil {
		return err
	}
	if opts.ProjectType == "" {
		opts.ProjectType, _ = DetectBloodProjectType(absDir, opts.Entry)
	}

	return opts.run(absDir)
}

// run executes the container and collects what it produced.
func (o *BloodBuildOptions) run(absDir string) error {
	args, err := o.dockerArgs(absDir)
	if err != nil {
		return err
	}
	srcArtifacts := filepath.Join(absDir, bloodArtifactsDir)
	program := filepath.Join(srcArtifacts, o.ProjectName)
	if o.buildsProgram() {
		if err := removeStaleProgram(program); err != nil {
			return err
		}
	}

	before := artifactTimes(srcArtifacts)

	log.Infof("Building %s (Blood) with commands: %s", o.ProjectName, o.buildCommands())
	if err := runDockerWithLabel(bloodBuildLabel+" "+o.ProjectName, args...); err != nil {
		return fmt.Errorf("%s failed: %w", bloodBuildLabel, err)
	}

	if o.buildsProgram() && !isRegularFile(program) {
		return fmt.Errorf("%s of executable %s produced no %s", bloodBuildLabel, o.ProjectName, program)
	}
	changed := changedArtifacts(before, artifactTimes(srcArtifacts))
	return copyArtifactsMatching(srcArtifacts, o.ArtifactDir, func(name string) bool {
		return changed[name] || o.isOwnOutput(name)
	})
}

// isOwnOutput reports whether the entry of the project's artifacts folder is
// one that build.sh itself writes for this build.
func (o *BloodBuildOptions) isOwnOutput(name string) bool {
	switch name {
	case o.ProjectName:
		return o.buildsProgram()
	case bloodTestResultsDir:
		return !o.SkipValidation
	default:
		return false
	}
}

// artifactTimes returns the modification time of everything below dir, keyed by
// its slash-separated path there. A missing dir holds nothing, and what cannot
// be read is left out.
func artifactTimes(dir string) map[string]time.Time {
	times := map[string]time.Time{}
	_ = fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			times[path] = info.ModTime()
		}
		return nil
	})
	return times
}

// changedArtifacts names the top-level entries that hold something new or
// modified since before. This is how files asked for through extra build
// arguments are told apart from those of earlier builds, which the project's
// artifacts folder keeps.
func changedArtifacts(before, after map[string]time.Time) map[string]bool {
	changed := map[string]bool{}
	for path, modified := range after {
		if old, found := before[path]; !found || !old.Equal(modified) {
			name, _, _ := strings.Cut(path, "/")
			changed[name] = true
		}
	}
	return changed
}

// removeStaleProgram deletes the program of an earlier build, so that the check
// after this build cannot pass on it.
func removeStaleProgram(path string) error {
	if !isRegularFile(path) {
		return nil
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("%s: removing the program of an earlier build: %w", bloodBuildLabel, err)
	}
	return nil
}

// isRegularFile reports whether path is a regular file, without following a
// symlink.
func isRegularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// findBloodManifest returns the name of the Blood manifest in dir.
func findBloodManifest(dir string) (string, bool) {
	for _, manifest := range []string{bloodPackageManifest, bloodWorkspaceManifest} {
		if fileExists(filepath.Join(dir, manifest)) {
			return manifest, true
		}
	}
	return "", false
}

// validateBloodProject verifies the directory holds a Blood manifest.
// displayDir is the path used in messages.
func validateBloodProject(absDir, displayDir string) error {
	if _, found := findBloodManifest(absDir); found {
		return nil
	}
	return fmt.Errorf("no %s or %s found in %s", bloodPackageManifest, bloodWorkspaceManifest, displayDir)
}
