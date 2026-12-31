package builder

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/charmbracelet/log"
)

const (
	// DefaultPythonBuildImage is the default Docker image for Python builds.
	// It resolves to the shell-capable build-python image.
	DefaultPythonBuildImage = ImageRegistryPrefix + "build-python" + defaultImageTag
)

// pythonProjectNamePattern matches the safe distribution-name charset the
// hardened build image enforces for --name (letters, digits, '.', '_', '-').
// Validating up front gives a friendlier error than the image's exit-1
// backstop when a project directory contains spaces or other unsafe
// characters.
var pythonProjectNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// pythonProjectNameAlnum requires at least one alphanumeric character. Names
// composed solely of '.', '_', or '-' (e.g. ".", "..", "-") pass the charset
// check yet are dangerous: when the artifact directory is derived from the
// name, a value of ".." collapses the joined path back up a level once it is
// cleaned, escaping the per-project directory (path traversal). Requiring a
// real alphanumeric character blocks reserved path names like "." and "..".
var pythonProjectNameAlnum = regexp.MustCompile(`[A-Za-z0-9]`)

// PythonOutput selects an optional distributable artifact produced by the
// build. When empty, the build runs validation only (no distributable).
type PythonOutput string

const (
	// PythonOutputNone produces no distributable (validation only).
	PythonOutputNone PythonOutput = ""
	// PythonOutputWheel builds a wheel into the artifacts directory.
	PythonOutputWheel PythonOutput = "wheel"
	// PythonOutputOnefile builds a PyInstaller single-file binary.
	PythonOutputOnefile PythonOutput = "onefile"
)

// PythonLinter selects the lint toolchain used by the build image's lint
// step. Empty defers the choice to the build image default (ruff).
type PythonLinter string

const (
	// PythonLinterDefault defers linter selection to the build image
	// (currently ruff). No --linter flag is passed to the image.
	PythonLinterDefault PythonLinter = ""
	// PythonLinterRuff runs ruff check + ruff format --check.
	PythonLinterRuff PythonLinter = "ruff"
	// PythonLinterPylint runs the legacy pylint + black --check.
	PythonLinterPylint PythonLinter = "pylint"
)

// PythonBuildOptions configures a Python project build.
type PythonBuildOptions struct {
	// ProjectDir is the path to the Python project directory (contains
	// pyproject.toml or requirements.txt).
	ProjectDir string
	// ProjectName is the project name for artifact output. Defaults to the
	// base name of the resolved project directory if empty.
	ProjectName string
	// ArtifactDir is the output directory for build artifacts.
	// Defaults to artifacts/projects/<ProjectName> if empty.
	ArtifactDir string
	// BuildImage is the Docker image for builds.
	// Defaults to DefaultPythonBuildImage if empty.
	BuildImage string
	// BuildSystem is the Python toolchain (uv, poetry, requirements, auto).
	// Defaults to PythonBuildAuto if empty.
	BuildSystem PythonBuildSystem
	// Output selects an optional distributable (wheel or onefile). Empty
	// means validation only.
	Output PythonOutput
	// Linter selects the lint toolchain (ruff or pylint). Empty defers to
	// the build image default (ruff). Only forwarded to the image when the
	// lint step actually runs (see SkipLint and SkipValidation).
	Linter PythonLinter
	// SkipValidation skips all validation (pytest and lint).
	SkipValidation bool
	// SkipLint runs pytest but skips the lint step. Ignored when
	// SkipValidation is set.
	SkipLint bool
	// PytestMarker is an optional pytest marker expression forwarded to the
	// image as --pytest-marker (pytest -m <expr>). Empty keeps the image
	// default (run all collected tests). Only forwarded when the test step
	// actually runs (see SkipValidation).
	PytestMarker string
	// Semver is the semantic version string passed to the build.
	Semver string
	// PullPolicy controls the Docker pull behaviour ("always", "missing", or
	// "never"). Defaults to DefaultPullPolicy if empty.
	PullPolicy string
	// ExtraArgs are additional arguments forwarded verbatim to the build
	// image's entrypoint, after all of golem's own arguments (including
	// --linter and --pytest-marker). Typically populated from a trailing
	// "--" on the command line.
	ExtraArgs []string
	// ExtraEnv are additional "KEY=VALUE" (or bare "KEY") entries rendered as
	// Docker "-e" flags and appended after pythonCacheEnvArgs(), so a caller
	// can deliberately override a cache-related variable (Docker's last -e
	// for a given key wins). Typically populated from repeatable --env flags.
	ExtraEnv []string
}

// resolvePythonDefaults fills in default values for unset optional fields.
func (o *PythonBuildOptions) resolvePythonDefaults() {
	if o.ProjectName == "" && o.ProjectDir != "" {
		if abs, err := filepath.Abs(o.ProjectDir); err == nil {
			o.ProjectName = filepath.Base(abs)
		} else {
			o.ProjectName = filepath.Base(o.ProjectDir)
		}
	}
	if o.ArtifactDir == "" && o.ProjectName != "" {
		o.ArtifactDir = filepath.Join("artifacts", "projects", o.ProjectName)
	}
	if o.BuildImage == "" {
		o.BuildImage = ResolveDefaultImage(DefaultPythonBuildImage)
	} else {
		o.BuildImage = qualifyBuildImage(o.BuildImage)
	}
	if o.BuildSystem == "" {
		o.BuildSystem = PythonBuildAuto
	}
	if o.PullPolicy == "" {
		o.PullPolicy = DefaultPullPolicy
	}
	o.PullPolicy = EffectivePullPolicy(o.BuildImage, o.PullPolicy)
}

// buildCommands assembles the comma-separated command list passed to the
// build image. Order is fixed (test, lint, then the distributable) regardless
// of option ordering.
func (o *PythonBuildOptions) buildCommands() string {
	var parts []string
	if !o.SkipValidation {
		parts = append(parts, "test")
		if !o.SkipLint {
			parts = append(parts, "lint")
		}
	}
	switch o.Output {
	case PythonOutputWheel:
		parts = append(parts, "wheel")
	case PythonOutputOnefile:
		parts = append(parts, "onefile")
	case PythonOutputNone:
		// No distributable requested (validation only).
	}
	return strings.Join(parts, ",")
}

// lintEnabled reports whether the lint step runs for these options.
func (o *PythonBuildOptions) lintEnabled() bool {
	return !o.SkipValidation && !o.SkipLint
}

// testEnabled reports whether the pytest step runs for these options.
func (o *PythonBuildOptions) testEnabled() bool {
	return !o.SkipValidation
}

// BuildPythonProject builds a Python project using the hardened
// build-python container. The container's entrypoint (build.sh)
// resolves the build system, installs dependencies, runs validation, and
// produces any requested distributable into /app/artifacts.
func BuildPythonProject(opts PythonBuildOptions) error {
	if strings.TrimSpace(opts.ProjectDir) == "" {
		return fmt.Errorf("python build: project directory is required")
	}
	if opts.SkipValidation && opts.Output == PythonOutputNone {
		return fmt.Errorf("python build: nothing to do: --skip-validation was set with no distributable; drop --skip-validation or pass --output wheel|onefile")
	}
	if err := validatePythonOutput(opts.Output); err != nil {
		return err
	}
	if err := ValidateEnvVars(opts.ExtraEnv); err != nil {
		return err
	}

	opts.resolvePythonDefaults()

	if err := validatePythonProjectName(opts.ProjectName); err != nil {
		return err
	}

	if err := ValidatePullPolicy(opts.PullPolicy); err != nil {
		return err
	}

	absDir, err := filepath.Abs(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("resolving project directory: %w", err)
	}

	if err := validatePythonProject(absDir, opts.ProjectDir); err != nil {
		return err
	}

	commands := opts.buildCommands()

	log.Infof("Building %s (Python, %s) with commands: %s", opts.ProjectName, opts.BuildSystem, commands)

	args := []string{
		"run", "--rm", "--pull", opts.PullPolicy,
	}
	// Run the hardened image as the host user (mirroring runHelmBuildContainer)
	// so bind-mounted artifacts are owned by the caller, not root, and redirect
	// HOME plus every Python toolchain cache to a writable location. Without
	// this the image runs as a user whose home is unwritable on the bind mount
	// and the uv/pip/poetry/ruff caches fail.
	args = append(args, DockerUserFlag()...)
	args = append(args, SupplementaryGroupArgs()...)
	args = append(args, pythonCacheEnvArgs()...)
	args = append(args, DockerEnvArgs(opts.ExtraEnv)...)
	args = append(args,
		"--mount", fmt.Sprintf("type=bind,src=%s,dst=/app", filepath.ToSlash(absDir)),
		opts.BuildImage,
		"--commands", commands,
		"--version", opts.Semver,
		"--name", opts.ProjectName,
		"--build-system", string(opts.BuildSystem),
	)

	// Forward an explicit linter only when the lint step runs. An empty
	// Linter defers to the image default (ruff), keeping the default path
	// compatible with images that predate the --linter flag.
	if opts.Linter != PythonLinterDefault && opts.lintEnabled() {
		args = append(args, "--linter", string(opts.Linter))
	}

	// Forward a pytest marker expression only when the test step runs. The
	// image applies it as `pytest -m <expr>`; a no-match stays lenient
	// (exit 0) on the image side.
	if opts.PytestMarker != "" && opts.testEnabled() {
		args = append(args, "--pytest-marker", opts.PytestMarker)
	}

	// Extra pass-through args are forwarded last, after every golem-owned
	// flag, so the build image's entrypoint sees caller args last.
	args = append(args, opts.ExtraArgs...)

	if err := runDockerWithLabel(fmt.Sprintf("python build %s", opts.ProjectName), args...); err != nil {
		return fmt.Errorf("python build failed: %w", err)
	}

	srcArtifacts := filepath.Join(absDir, "artifacts")
	if err := assertDistributableProduced(srcArtifacts, opts.Output); err != nil {
		return err
	}

	return copyBuildArtifacts(srcArtifacts, opts.ArtifactDir)
}

// pythonCacheEnvArgs returns Docker `-e` flags that point HOME and every Python
// toolchain cache at writable locations under /tmp. The hardened
// build-python image is run as the host user (see DockerUserFlag), whose
// UID typically has no home directory inside the container; without these the
// uv / pip / poetry / ruff caches default to an unwritable ~/.cache and the
// build fails. /tmp is world-writable in the image, so this is safe regardless
// of which user the container ends up running as.
func pythonCacheEnvArgs() []string {
	return []string{
		"-e", "HOME=/tmp",
		"-e", "UV_CACHE_DIR=/tmp/uvcache",
		"-e", "PIP_CACHE_DIR=/tmp/pipcache",
		"-e", "POETRY_CACHE_DIR=/tmp/pypoetrycache",
		"-e", "RUFF_CACHE_DIR=/tmp/ruff_cache",
	}
}

// validatePythonProject verifies the project directory contains a recognized
// Python project marker, returning an actionable error otherwise. displayDir
// is the raw (possibly relative) path used in messages.
func validatePythonProject(absDir, displayDir string) error {
	for _, marker := range []string{"pyproject.toml", "requirements.txt"} {
		if fileExists(filepath.Join(absDir, marker)) {
			return nil
		}
	}
	return fmt.Errorf("no pyproject.toml or requirements.txt found in %s.\n"+
		"A Python project must contain one of:\n"+
		"  - pyproject.toml (uv or Poetry), or\n"+
		"  - requirements.txt (pip)", displayDir)
}

// validatePythonOutput rejects unrecognized output values before any Docker
// work is done.
func validatePythonOutput(output PythonOutput) error {
	switch output {
	case PythonOutputNone, PythonOutputWheel, PythonOutputOnefile:
		return nil
	default:
		return fmt.Errorf("python build: unknown output %q", output)
	}
}

// isSafeProjectName reports whether name can be passed to a build image as a
// file name and used as one folder level: only letters, digits, '.', '_' and
// '-', with at least one letter or digit.
func isSafeProjectName(name string) bool {
	return pythonProjectNamePattern.MatchString(name) && pythonProjectNameAlnum.MatchString(name)
}

// validatePythonProjectName rejects names containing anything outside the safe
// distribution-name charset the build image enforces (letters, digits, '.',
// '_', '-'), and additionally requires at least one alphanumeric character so
// reserved path names like "." and ".." (which would let a derived ArtifactDir
// escape the per-project directory) are blocked. It fails fast with an
// actionable message before any Docker work, so a project directory with
// spaces or path separators does not reach the image's own exit-1 backstop.
func validatePythonProjectName(name string) error {
	if isSafeProjectName(name) {
		return nil
	}
	return fmt.Errorf("python build: invalid project name %q: must contain only "+
		"letters, digits, '.', '_', or '-' and include at least one letter or "+
		"digit (PEP 503). Rename the project directory or pass a valid "+
		"--project-name", name)
}

// assertDistributableProduced fails when a wheel/onefile build produced no
// distributable artifact. Validation-only builds (output none) are exempt:
// copyBuildArtifacts already tolerates an empty/absent artifacts directory.
func assertDistributableProduced(srcArtifacts string, output PythonOutput) error {
	switch output {
	case PythonOutputNone:
		return nil
	case PythonOutputWheel, PythonOutputOnefile:
		if hasDistributableArtifact(srcArtifacts, output) {
			return nil
		}
		return fmt.Errorf("python build with --output %s produced no artifact in %s", output, srcArtifacts)
	default:
		return fmt.Errorf("python build: unknown output %q", output)
	}
}

// hasDistributableArtifact reports whether srcArtifacts contains at least one
// top-level regular file matching the requested distributable output.
func hasDistributableArtifact(srcArtifacts string, output PythonOutput) bool {
	entries, err := os.ReadDir(srcArtifacts)
	if err != nil {
		return false
	}

	switch output {
	case PythonOutputNone:
		// Validation-only builds have no distributable.
		return false
	case PythonOutputWheel:
		return hasArtifactMatching(entries, func(name string) bool {
			return strings.HasSuffix(name, ".whl")
		})
	case PythonOutputOnefile:
		return hasArtifactMatching(entries, func(name string) bool {
			return !strings.HasSuffix(name, ".whl")
		})
	default:
		return false
	}
}

func hasArtifactMatching(entries []os.DirEntry, matches func(string) bool) bool {
	for _, e := range entries {
		if e.IsDir() || !e.Type().IsRegular() {
			continue
		}
		if matches(e.Name()) {
			return true
		}
	}
	return false
}
