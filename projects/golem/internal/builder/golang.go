package builder

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

const (
	// DefaultGoBuildImage is the default Docker image for Go container builds.
	DefaultGoBuildImage = ImageRegistryPrefix + "build-go" + defaultImageTag

	flagLDFlags        = "-ldflags"
	flagPull           = "--pull"
	flagMount          = "--mount"
	flagTestArg        = "--test-arg"
	fmtBindMount       = "type=bind,src=%s,dst=/app"
	fmtBindMountRO     = "type=bind,src=%s,dst=%s,readonly"
	envCGODisabled     = "CGO_ENABLED=0"
	envGoOSPrefix      = "GOOS="
	envGoArchPrefix    = "GOARCH="
	envGoToolchainAuto = "GOTOOLCHAIN=auto"

	// Cross-compile platform vocabulary.
	goosLinux         = "linux"
	goosWindows       = "windows"
	goarchAMD64       = "amd64"
	platformSeparator = "/"
	extWindows        = ".exe"

	// Container entrypoint commands.
	ciCommandBuild = "build"
	ciCommandTest  = "test"

	errInvalidPlatform = "invalid platform %q: expected \"<goos>/<goarch>\" (e.g. \"linux/amd64\")"

	// errNoValidatingPlatform is returned when a container build is asked to
	// validate a platform list that contains no linux/amd64 target. The build
	// image can only execute linux/amd64 binaries, so "go test" would compile
	// the test binary for the requested platform and then fail to exec it.
	errNoValidatingPlatform = "cannot run tests for platforms [%s]: the Go build image only executes linux/amd64 binaries; " +
		"re-run with --skip-validation to build without validating, or include \"linux/amd64\" in --platforms"

	// Shared directory name and error/warning format strings (SonarQube S1192).
	goModFilename        = "go.mod"
	dirTestResults       = "test-results"
	errCreateTestResults = "creating test-results directory: %w"
	warnCoverageRewrite  = "coverage path rewrite: %v"

	// Go cache mount paths and environment variables.
	fmtBindMountGoCache    = "type=bind,src=%s,dst=/tmp/go-cache"
	fmtBindMountGoModCache = "type=bind,src=%s,dst=/tmp/go-mod-cache"
	envGoCache             = "GOCACHE=/tmp/go-cache"
	envGoModCache          = "GOMODCACHE=/tmp/go-mod-cache"
)

// repoRootForDirFn resolves the git repository root that bounds local replace
// mounts. Overridable in tests.
var repoRootForDirFn = gitRepoRootForDir

// goPlatformComponentPattern matches a well-formed GOOS or GOARCH value.
// Every port Go ships is lowercase alphanumeric (linux, darwin, windows,
// js, wasip1, amd64, arm64, 386, ppc64le, riscv64, s390x, loong64, wasm,
// ...), so this accepts any legitimate value -- including ports added after
// this release -- without an allowlist that would need updating.
//
// Rejecting everything else keeps typos and stray quoting at the CLI
// boundary, where the message is actionable. Both components are
// interpolated into the output filename by platformBinaryName and then
// joined onto ArtifactDir, so a component containing path syntax (".."; a
// separator; a backslash) would otherwise produce a bizarre artifact name
// and a confusing downstream failure.
var goPlatformComponentPattern = regexp.MustCompile(`^[a-z0-9]+$`)

// GoPlatform is a single resolved cross-compile target, e.g. linux/amd64.
type GoPlatform struct {
	// OS is the GOOS value (e.g. "linux").
	OS string
	// Arch is the GOARCH value (e.g. "amd64").
	Arch string
}

// String renders the platform in its canonical "<goos>/<goarch>" form.
func (p GoPlatform) String() string {
	return p.OS + platformSeparator + p.Arch
}

// isDefaultTarget reports whether the platform is linux/amd64, the native
// platform of the Go build image. That target is special-cased throughout:
// it needs no GOOS/GOARCH/CGO_ENABLED overrides, keeps the unsuffixed binary
// name, and is the only platform whose tests can actually execute in the
// image.
func (p GoPlatform) isDefaultTarget() bool {
	return p.OS == goosLinux && p.Arch == goarchAMD64
}

// DefaultGoPlatformSpecs returns the platform list used when none is
// requested: the historical linux/amd64 + windows/amd64 pair.
func DefaultGoPlatformSpecs() []string {
	return []string{
		goosLinux + platformSeparator + goarchAMD64,
		goosWindows + platformSeparator + goarchAMD64,
	}
}

// ParseGoPlatforms converts raw "<goos>/<goarch>" specs into GoPlatform
// values, preserving order and dropping exact duplicates. A nil or empty
// slice yields DefaultGoPlatformSpecs; an entry that is empty, missing the
// "/" separator, or whose goos or goarch is not a valid component (see
// goPlatformComponentPattern) is rejected with an actionable error.
// Surrounding whitespace is trimmed.
func ParseGoPlatforms(specs []string) ([]GoPlatform, error) {
	if len(specs) == 0 {
		specs = DefaultGoPlatformSpecs()
	}
	platforms := make([]GoPlatform, 0, len(specs))
	seen := make(map[GoPlatform]bool, len(specs))
	for _, spec := range specs {
		platform, err := parseGoPlatform(spec)
		if err != nil {
			return nil, err
		}
		if seen[platform] {
			continue
		}
		seen[platform] = true
		platforms = append(platforms, platform)
	}
	return platforms, nil
}

// parseGoPlatform parses and validates one "<goos>/<goarch>" spec. Both
// components must satisfy goPlatformComponentPattern, which subsumes the
// non-empty and no-nested-separator checks a looser parse would need.
func parseGoPlatform(spec string) (GoPlatform, error) {
	goos, goarch, found := strings.Cut(strings.TrimSpace(spec), platformSeparator)
	goos = strings.TrimSpace(goos)
	goarch = strings.TrimSpace(goarch)
	if !found || !isGoPlatformComponent(goos) || !isGoPlatformComponent(goarch) {
		return GoPlatform{}, fmt.Errorf(errInvalidPlatform, spec)
	}
	return GoPlatform{OS: goos, Arch: goarch}, nil
}

// isGoPlatformComponent reports whether s is a well-formed GOOS or GOARCH
// value.
func isGoPlatformComponent(s string) bool {
	return goPlatformComponentPattern.MatchString(s)
}

// platformBinaryName resolves the output filename for a platform.
//
// The two historical targets keep their exact names so existing artifacts,
// packaging, and Helm/container specs are unaffected: linux/amd64 produces
// "<base>" and windows/amd64 produces "<base>.exe". Any additional platform
// is disambiguated with a "-<goos>-<goarch>" suffix, plus ".exe" on Windows.
func platformBinaryName(base string, platform GoPlatform) string {
	switch {
	case platform.isDefaultTarget():
		return base
	case platform.OS == goosWindows && platform.Arch == goarchAMD64:
		return base + extWindows
	}
	name := fmt.Sprintf("%s-%s-%s", base, platform.OS, platform.Arch)
	if platform.OS == goosWindows {
		name += extWindows
	}
	return name
}

// platformDockerEnvs returns the Docker "-e" values that pin the toolchain to
// a platform. linux/amd64 is the image's native target and deliberately emits
// nothing, matching the historical argument list exactly.
func platformDockerEnvs(platform GoPlatform) []string {
	if platform.isDefaultTarget() {
		return nil
	}
	return []string{
		envGoOSPrefix + platform.OS,
		envGoArchPrefix + platform.Arch,
		envCGODisabled,
	}
}

// validatingPlatformIndex returns the index of the platform that runs the
// container "test" command, or -1 when no platform should validate.
//
// Only linux/amd64 binaries can actually execute in the build image, so it
// wins whenever it is present, regardless of its position. When it is absent
// no platform can validate: the container-global GOOS/GOARCH overrides would
// make "go test" cross-compile the test binary and then fail to exec it. The
// CI path rejects that combination up front (see assertGoPlatformsCanValidate),
// so -1 here is a defensive fallback rather than a silent skip.
func validatingPlatformIndex(platforms []GoPlatform, skipValidation bool) int {
	if skipValidation || len(platforms) == 0 {
		return -1
	}
	for i, platform := range platforms {
		if platform.isDefaultTarget() {
			return i
		}
	}
	return -1
}

// formatGoPlatforms renders platforms as a comma-separated
// "<goos>/<goarch>" list for error messages, preserving caller order.
func formatGoPlatforms(platforms []GoPlatform) string {
	names := make([]string, 0, len(platforms))
	for _, platform := range platforms {
		names = append(names, platform.String())
	}
	return strings.Join(names, ", ")
}

// assertGoPlatformsCanValidate fails fast when a container build would be
// asked to validate a platform list that cannot run tests in the build image.
//
// The image is linux/amd64, and the GOOS/GOARCH overrides golem passes with
// "docker run -e" apply to the whole container, so a non-linux/amd64 target
// running the "test" command compiles the test binary for the requested
// platform and then fails to exec it. Rather than surface that as an opaque
// "exec format error" from inside the container, reject the combination
// before any docker command runs.
//
// The local (--local) path is unaffected: it cross-compiles with "go build"
// but runs "go test" natively on the host, so validation genuinely works
// there for any platform list.
func assertGoPlatformsCanValidate(platforms []GoPlatform, opts GoBuildOptions) error {
	if opts.SkipValidation || !opts.IsCI || len(platforms) == 0 {
		return nil
	}
	if slices.ContainsFunc(platforms, GoPlatform.isDefaultTarget) {
		return nil
	}
	return fmt.Errorf(errNoValidatingPlatform, formatGoPlatforms(platforms))
}

// GoBuildOptions configures a Go project build.
type GoBuildOptions struct {
	// ProjectDir is the path to the Go project directory (contains go.mod).
	ProjectDir string
	// BinaryName is the output binary name.
	BinaryName string
	// ArtifactDir is the output directory for build artifacts.
	// Defaults to artifacts/projects/<BinaryName> if empty.
	ArtifactDir string
	// BuildImage is the Docker image used for CI builds.
	// Defaults to DefaultGoBuildImage if empty.
	BuildImage string
	// SkipValidation skips running tests and other validation steps.
	SkipValidation bool
	// IsCI indicates a CI environment (uses Docker-based builds).
	IsCI bool
	// Semver is the semantic version string baked into the binary via ldflags.
	Semver string
	// GitCommit is the git commit hash baked into ldflags.
	GitCommit string
	// BuildDate is the build date string baked into ldflags.
	BuildDate string
	// CoveragePathPrefix, when set, rewrites paths in coverage.out.
	// Lines starting with the project dir basename (e.g. "golem/") are
	// rewritten to start with this prefix (e.g. "projects/golem/").
	CoveragePathPrefix string
	// ProjectType controls the build behaviour. Executable projects produce
	// Linux/Windows binaries. Library projects run go vet + tests only.
	ProjectType ProjectType
	// PullPolicy controls the Docker pull behaviour ("always", "missing", or "never").
	// Defaults to DefaultPullPolicy if empty.
	PullPolicy string
	// GoCacheDir, when set, is bind-mounted into the container and exposed
	// via the GOCACHE environment variable, giving the build access to the
	// host Go build cache.
	GoCacheDir string
	// GoModCacheDir, when set, is bind-mounted into the container and
	// exposed via the GOMODCACHE environment variable, giving the build
	// access to the host Go module download cache.
	GoModCacheDir string
	// BuildPackage is the Go package path to build (e.g. "." or "./cmd").
	// Defaults to "." if empty, which builds the package in the project root.
	// Use "./cmd" for kubebuilder/operator-sdk projects with cmd/main.go.
	BuildPackage string
	// ExtraArgs are arbitrary caller-supplied arguments forwarded verbatim
	// to the build image's build-and-test entrypoint (CI path) or the local
	// Go toolchain (local path).
	//
	// Placement: ExtraArgs always come after every golem-generated flag, so
	// the caller wins on any conflicting flag. On "go build" command lines
	// they are placed after those flags but BEFORE the BuildPackage operand,
	// because "go build" stops parsing flags at the first non-flag operand:
	// a flag after the package is read as another package path and fails
	// with "malformed import path". The image's entrypoint collects
	// unrecognised arguments (including the package) into one list in the
	// order it received them and replays it after "-o", so the same rule
	// applies on the container path. On "go test" command lines the package
	// pattern stays first and ExtraArgs remain trailing, since "go test"
	// re-parses flags that follow the package pattern.
	//
	// Routing today (container path): the image forwards unrecognised args
	// to "go build" for the build/test commands (executable projects) and
	// to "go test" for "test-only" (library projects). So for executables,
	// --args affect compilation; for libraries, they affect the tests. This
	// asymmetry is a known limitation of the image today; a separate
	// --test-arg channel will let
	// callers target "go test" for executables too. Do not assume that
	// channel exists yet.
	//
	// On the local path (--local), ExtraArgs are forwarded to both
	// "go build" and "go test" so behaviour is consistent regardless of
	// project type.
	ExtraArgs []string
	// ExtraEnv are arbitrary caller-supplied "KEY=VALUE" (or bare "KEY" to
	// inherit from the host) entries forwarded as Docker "-e" flags on the
	// CI path, appended after golem's own built-in "-e" flags so caller
	// values win (Docker's last -e for a given key wins). On the local path
	// they are added to the subprocess environment of every step -- "go
	// build", "go test", and "go vet" alike -- matching the container path,
	// where "docker run -e" necessarily applies to the whole container. A
	// bare "KEY" resolves from the host environment (os.LookupEnv) and is
	// skipped when unset, mirroring Docker's valueless "-e KEY" semantics.
	ExtraEnv []string
	// Platforms are the "<goos>/<goarch>" cross-compile targets built for
	// executable projects. Empty means DefaultGoPlatformSpecs
	// (linux/amd64 + windows/amd64). Entries are validated and deduplicated
	// by ParseGoPlatforms; order is preserved and drives build order.
	//
	// On the CI (container) path a list without linux/amd64 is rejected
	// unless SkipValidation is set: the build image can only execute
	// linux/amd64 binaries, so no target could run the tests. See
	// assertGoPlatformsCanValidate.
	Platforms []string
	// TestArgs are arbitrary caller-supplied arguments forwarded to
	// "go test" only, requiring build image version 2.2.0 or newer
	// (a hardened base image limitation). Each entry is exactly one
	// value: to pass two flags, supply two entries (e.g. []string{"-race",
	// "-tags=integration"}), never a single space-joined entry. Callers
	// should prefer "-flag=value" over "-flag value" form.
	//
	// On the container path (CI), each entry is emitted as its own
	// "--test-arg <value>" pair, appended after the golem-generated flags
	// and before ExtraArgs (and therefore before the build package operand
	// on executable targets). The image parses the pairs into its own
	// test_args list wherever they appear, so their position is immaterial
	// to it. This is a separate channel
	// from ExtraArgs: on "test" (executable projects) the image routes
	// --test-arg values to "go test" while positionals still go to
	// "go build" only, so the two channels are fully disjoint. On "build"
	// (non-validating executable targets) TestArgs are not emitted at all,
	// since the image would ignore them. On "test-only" (library projects)
	// they are appended after the positional test target.
	//
	// On the local path (--local), TestArgs are appended to the "go test"
	// invocation only (never "go build"), after "./..." and after any
	// ExtraArgs pass-through.
	TestArgs []string
	// MountRepo, on the container path only, mounts the git repository root
	// read-only at /repo with the project read-write on top at its own path
	// and runs the build there, so tests can read files elsewhere in the
	// repository. It also adds -buildvcs=false unless the caller set a
	// -buildvcs value. The project must be inside a git repository.
	MountRepo bool
}

// resolveGoDefaults fills in default values for unset optional fields.
func (o *GoBuildOptions) resolveGoDefaults() {
	if o.BinaryName == "" && o.ProjectDir != "" {
		if abs, err := filepath.Abs(o.ProjectDir); err == nil {
			o.BinaryName = filepath.Base(abs)
		}
	}
	if o.ArtifactDir == "" && o.BinaryName != "" {
		o.ArtifactDir = filepath.Join("artifacts", "projects", o.BinaryName)
	}
	if o.BuildImage == "" {
		o.BuildImage = ResolveDefaultImage(DefaultGoBuildImage)
	} else {
		o.BuildImage = qualifyBuildImage(o.BuildImage)
	}
	if o.PullPolicy == "" {
		o.PullPolicy = DefaultPullPolicy
	}
	o.PullPolicy = EffectivePullPolicy(o.BuildImage, o.PullPolicy)
	if o.BuildPackage == "" {
		o.BuildPackage = "."
	}
}

// goCacheMountArgs returns Docker "--mount" and "-e" arguments that
// bind-mount the host Go caches into the container. Returns nil when
// neither cache directory is configured.
//
// Permission handling is delegated to the container image's entrypoint,
// which detects the mounted directory owner and drops privileges
// accordingly.
func goCacheMountArgs(opts GoBuildOptions) []string {
	if opts.GoCacheDir == "" && opts.GoModCacheDir == "" {
		return nil
	}

	var args []string
	if opts.GoCacheDir != "" {
		dir := filepath.ToSlash(opts.GoCacheDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Warn("creating Go cache directory; mount skipped", "path", dir, "err", err)
		} else {
			args = append(args,
				flagMount, fmt.Sprintf(fmtBindMountGoCache, dir),
				"-e", envGoCache)
		}
	}
	if opts.GoModCacheDir != "" {
		dir := filepath.ToSlash(opts.GoModCacheDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			log.Warn("creating Go module cache directory; mount skipped", "path", dir, "err", err)
		} else {
			args = append(args,
				flagMount, fmt.Sprintf(fmtBindMountGoModCache, dir),
				"-e", envGoModCache)
		}
	}
	return args
}

// extractModuleName reads the first line of go.mod to extract the module path.
// Falls back to binaryName if go.mod is not found.
func extractModuleName(projectDir, binaryName string) string {
	goModPath := filepath.Join(projectDir, goModFilename)
	f, err := os.Open(goModPath)
	if err != nil {
		return binaryName
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	if scanner.Scan() {
		line := scanner.Text()
		// go.mod first line: "module <module-path>"
		parts := strings.Fields(line)
		if len(parts) >= 2 && parts[0] == "module" {
			return parts[1]
		}
	}
	return binaryName
}

// buildGoLdflags constructs the -ldflags string for embedding version info.
func buildGoLdflags(moduleName, semver, gitCommit, buildDate string) string {
	var flags []string
	if semver != "" {
		flags = append(flags, fmt.Sprintf("-X %s/cmd.Version=%s", moduleName, semver))
	}
	if gitCommit != "" {
		flags = append(flags, fmt.Sprintf("-X %s/cmd.GitCommit=%s", moduleName, gitCommit))
	}
	if buildDate != "" {
		flags = append(flags, fmt.Sprintf("-X %s/cmd.BuildDate=%s", moduleName, buildDate))
	}
	return strings.Join(flags, " ")
}

// BuildGoProject builds a Go project for every configured platform
// (linux/amd64 + windows/amd64 by default; see GoBuildOptions.Platforms).
// In CI mode it uses Docker; locally it shells out to go build directly.
//
// The function handles the full lifecycle:
//   - Builds into <projectDir>/artifacts (project-local build output)
//   - Builds one binary per requested platform
//   - Runs tests (unless skipped or CI)
//   - In CI: resets Docker-created file permissions
//   - Relocates artifacts from project-local dir to the final ArtifactDir (artifacts/projects/<name>)
//   - Rewrites coverage.out paths when CoveragePathPrefix is set
func BuildGoProject(opts GoBuildOptions) error {
	opts.resolveGoDefaults()

	if err := ValidatePullPolicy(opts.PullPolicy); err != nil {
		return err
	}
	if err := ValidateEnvVars(opts.ExtraEnv); err != nil {
		return err
	}

	platforms, err := ParseGoPlatforms(opts.Platforms)
	if err != nil {
		return err
	}

	absDir, err := filepath.Abs(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("resolving project directory: %w", err)
	}

	absArtifactDir, err := filepath.Abs(opts.ArtifactDir)
	if err != nil {
		return fmt.Errorf("resolving artifact directory: %w", err)
	}

	// Validated on the raw value: ".", ".." and "" only exist before Abs.
	if err := ValidateCleanTargetDir(opts.ArtifactDir); err != nil {
		return fmt.Errorf("artifact directory is not usable: %w", err)
	}

	// Ensure go.mod exists
	if _, err := os.Stat(filepath.Join(absDir, goModFilename)); err != nil {
		return fmt.Errorf("go.mod not found in %s: %w", opts.ProjectDir, err)
	}

	// Library path: go vet + tests, no binary output
	if opts.ProjectType == ProjectTypeLibrary {
		return buildGoLibrary(absDir, absArtifactDir, opts)
	}

	// --- Executable path (default) ---
	if err := assertGoPlatformsCanValidate(platforms, opts); err != nil {
		return err
	}
	return buildGoExecutable(absDir, absArtifactDir, opts, platforms)
}

// buildGoExecutable handles the executable build path: compile binaries,
// run tests, and relocate artifacts to the final output directory.
//
// The staging directory is derived from the project directory alone, so two
// concurrent builds of the same project share it however differently their
// --artifact-dir outputs are addressed. They are therefore serialised on it, and
// the finished output is checked against the platform list that was requested.
// See golang_concurrency.go for the concurrency defect.
func buildGoExecutable(absDir, absArtifactDir string, opts GoBuildOptions, platforms []GoPlatform) error {
	buildDir := filepath.Join(absDir, "artifacts")
	needsRelocate := absArtifactDir != buildDir

	lock, err := lockBuildDir(buildDir)
	if err != nil {
		return err
	}
	defer lock.release()

	buildOpts := opts
	buildOpts.ArtifactDir = buildDir

	if err := prepareBuildDir(buildDir, opts.IsCI, opts.SkipValidation); err != nil {
		return err
	}

	moduleName := extractModuleName(absDir, opts.BinaryName)
	ldflags := buildGoLdflags(moduleName, opts.Semver, opts.GitCommit, opts.BuildDate)

	// Coverage is rewritten inside the loop, immediately after the
	// validating target's Docker test generates it, before any later
	// platform build can interfere with the test-results dir.
	afterValidating := func() {
		rewriteCoverageIfNeeded(buildDir, moduleName, opts.CoveragePathPrefix)
	}
	if err := buildGoPlatformTargets(absDir, buildOpts, ldflags, platforms, afterValidating); err != nil {
		return err
	}

	if !opts.SkipValidation && !opts.IsCI {
		if err := runLocalTests(absDir, buildDir, opts); err != nil {
			return fmt.Errorf("tests failed: %w", err)
		}
		rewriteCoverageIfNeeded(buildDir, moduleName, opts.CoveragePathPrefix)
	}

	if opts.IsCI {
		resetDockerPermissions(absDir, buildDir)
	}

	if needsRelocate {
		if err := relocateToFinalDir(buildDir, absArtifactDir, opts.IsCI); err != nil {
			return err
		}
	}

	// Final catch-all: handles edge cases like SkipValidation=true where
	// coverage.out may exist from a prior mechanism. This may effectively be
	// a no-op if paths were already rewritten above (no lines match), but it
	// still runs and can re-process paths in configurations where prefixes align.
	rewriteCoverageIfNeeded(absArtifactDir, moduleName, opts.CoveragePathPrefix)

	return assertPlatformArtifacts(absArtifactDir, opts.BinaryName, platforms)
}

// prepareBuildDir cleans and creates the project-local build directory.
// In CI mode it applies 0777 permissions and pre-creates a test-results
// subdirectory so the Docker container can write coverage.out.
func prepareBuildDir(buildDir string, isCI, skipValidation bool) error {
	dirMode := os.FileMode(0755)
	if isCI {
		dirMode = 0777
	}
	if err := os.RemoveAll(buildDir); err != nil {
		return fmt.Errorf("cleaning build directory: %w", err)
	}
	if err := os.MkdirAll(buildDir, dirMode); err != nil {
		return fmt.Errorf("creating build directory: %w", err)
	}
	if !isCI {
		return nil
	}
	if err := os.Chmod(buildDir, dirMode); err != nil {
		return fmt.Errorf("setting build directory permissions: %w", err)
	}
	if skipValidation {
		return nil
	}
	testResultsDir := filepath.Join(buildDir, dirTestResults)
	if err := os.MkdirAll(testResultsDir, dirMode); err != nil {
		return fmt.Errorf(errCreateTestResults, err)
	}
	if err := os.Chmod(testResultsDir, dirMode); err != nil {
		return fmt.Errorf("setting test-results directory permissions: %w", err)
	}
	return nil
}

// runLocalTests creates a test-results subdirectory and runs go test with
// coverage output. GoBuildOptions.ExtraArgs are forwarded to "go test"
// followed by GoBuildOptions.TestArgs (the local path has no image, so both
// channels target "go test" directly), and GoBuildOptions.ExtraEnv is
// layered onto the subprocess environment.
func runLocalTests(absDir, parentDir string, opts GoBuildOptions) error {
	testResultsDir := filepath.Join(parentDir, dirTestResults)
	if err := os.MkdirAll(testResultsDir, 0755); err != nil {
		return fmt.Errorf(errCreateTestResults, err)
	}
	return runGoTests(goTestParams{
		dir:         absDir,
		coverageDir: testResultsDir,
		extraArgs:   opts.ExtraArgs,
		testArgs:    opts.TestArgs,
		extraEnv:    opts.ExtraEnv,
	})
}

// relocateToFinalDir creates the final artifact directory and moves
// build output from the project-local build dir.
func relocateToFinalDir(buildDir, absArtifactDir string, isCI bool) error {
	// Checked before the destination is created: an artifact dir inside the
	// build dir must not be brought into existence only to fail later.
	if err := assertDestinationOutsideSource(buildDir, absArtifactDir); err != nil {
		return fmt.Errorf("relocating artifacts: %w", err)
	}
	dirMode := os.FileMode(0755)
	if isCI {
		dirMode = 0777
	}
	if err := os.MkdirAll(absArtifactDir, dirMode); err != nil {
		return fmt.Errorf("creating artifact directory: %w", err)
	}
	if isCI {
		if err := os.Chmod(absArtifactDir, dirMode); err != nil {
			return fmt.Errorf("setting artifact directory permissions: %w", err)
		}
	}
	if err := relocateArtifacts(buildDir, absArtifactDir); err != nil {
		return fmt.Errorf("relocating artifacts: %w", err)
	}
	return nil
}

// rewriteCoverageIfNeeded rewrites coverage.out paths when prefix is set.
// moduleName is the Go module name from go.mod (used to match coverage paths).
// Logs a warning on error instead of failing the build.
func rewriteCoverageIfNeeded(artifactDir, moduleName, coveragePrefix string) {
	if coveragePrefix == "" {
		return
	}
	if err := rewriteCoveragePaths(artifactDir, moduleName, coveragePrefix); err != nil {
		log.Warnf(warnCoverageRewrite, err)
	}
}

// goBuildTarget groups the parameters for a single Go cross-compile target.
type goBuildTarget struct {
	platform GoPlatform
	// extraEnvs are additional Docker -e flags (e.g. "GOOS=windows").
	extraEnvs []string
	// ciCommand is the Docker entrypoint command. When empty, "build" is used.
	// The validating target uses "test".
	ciCommand string
}

// goBuildTargetFor builds the target descriptor for one platform. validating
// selects the container "test" entrypoint instead of "build".
func goBuildTargetFor(platform GoPlatform, validating bool) goBuildTarget {
	ciCommand := ciCommandBuild
	if validating {
		ciCommand = ciCommandTest
	}
	return goBuildTarget{
		platform:  platform,
		extraEnvs: platformDockerEnvs(platform),
		ciCommand: ciCommand,
	}
}

// testArgDockerArgs converts each GoBuildOptions.TestArgs entry into its own
// "--test-arg <value>" pair for the Docker command line, preserving caller
// order. One value per occurrence: this never joins multiple values into a
// single --test-arg, since the image's build-and-test entrypoint requires
// each occurrence to consume exactly one value.
func testArgDockerArgs(testArgs []string) []string {
	args := make([]string, 0, len(testArgs)*2)
	for _, v := range testArgs {
		args = append(args, flagTestArg, v)
	}
	return args
}

// buildGoPlatformTargets builds every requested platform in order. The
// validating target (see validatingPlatformIndex) runs the container "test"
// command; afterValidating is invoked immediately after it completes on the
// CI path so coverage can be rewritten before a later platform build touches
// the test-results directory.
func buildGoPlatformTargets(absDir string, opts GoBuildOptions, ldflags string, platforms []GoPlatform, afterValidating func()) error {
	validatingIdx := validatingPlatformIndex(platforms, opts.SkipValidation)
	for i, platform := range platforms {
		target := goBuildTargetFor(platform, i == validatingIdx)
		if err := buildGoTarget(absDir, opts, ldflags, target); err != nil {
			return fmt.Errorf("building %s-%s: %w", platform.OS, platform.Arch, err)
		}
		if i == validatingIdx && opts.IsCI && afterValidating != nil {
			afterValidating()
		}
	}
	return nil
}

// buildGoTarget builds a Go binary for the given target using either Docker (CI) or local toolchain.
func buildGoTarget(absDir string, opts GoBuildOptions, ldflags string, target goBuildTarget) error {
	label := target.platform.String()
	binaryName := platformBinaryName(opts.BinaryName, target.platform)
	log.Infof("Building %s for %s", binaryName, label)

	if opts.IsCI {
		return runGoTargetInDocker(absDir, opts, ldflags, target, label, binaryName)
	}
	return runGoTargetLocally(absDir, opts, ldflags, target, label, binaryName)
}

// runGoTargetInDocker builds one target inside the Go build image.
func runGoTargetInDocker(absDir string, opts GoBuildOptions, ldflags string, target goBuildTarget, label, binaryName string) error {
	args := []string{
		"run", "--rm", flagPull, opts.PullPolicy,
		"-e", envGoToolchainAuto,
	}
	for _, env := range target.extraEnvs {
		args = append(args, "-e", env)
	}
	mountArgs, err := containerMountArgs(absDir, opts)
	if err != nil {
		return err
	}
	args = append(args, goCacheMountArgs(opts)...)
	args = append(args, mountArgs...)
	args = append(args, opts.BuildImage)
	// Pass the value verbatim: args go straight to exec.Command, which never
	// invokes a shell, so each element is already one argv entry. Adding
	// quote characters here would make them part of the value and go build
	// rejects an -ldflags value starting with a quote.
	if ldflags != "" {
		args = append(args, flagLDFlags, ldflags)
	}
	ciCmd := target.ciCommand
	if ciCmd == "" {
		ciCmd = ciCommandBuild
	}
	// Always pass -o so the output binary honors --binary-name (falling
	// back to the dir-derived name) rather than letting the container
	// derive the filename from the project directory. The build package
	// is passed explicitly too; it defaults to "." via resolveGoDefaults.
	args = append(args, ciCmd, "-o", "artifacts/"+binaryName)
	// TestArgs only reach "go test" on the image's "test" command path; on
	// "build" they would be silently ignored, so omit them entirely to keep
	// non-validating target arg lists minimal and byte-identical.
	if ciCmd == ciCommandTest {
		args = append(args, testArgDockerArgs(opts.TestArgs)...)
	}
	// Caller pass-through args come after every golem-generated flag but
	// before the build package operand. The image collects the package and
	// these args into one list in order and replays it as
	// "go build -ldflags ... -o <out> <list...>"; "go build" stops parsing
	// flags at the first operand, so a flag after the package would be read
	// as another package path ("malformed import path"). The package must
	// therefore stay last.
	args = append(args, buildVCSArgs(opts)...)
	args = append(args, opts.ExtraArgs...)
	args = append(args, opts.BuildPackage)
	return runDockerWithLabel(fmt.Sprintf("go build %s %s (docker)", label, opts.BinaryName), args...)
}

// runGoTargetLocally builds one target with the host Go toolchain.
func runGoTargetLocally(absDir string, opts GoBuildOptions, ldflags string, target goBuildTarget, label, binaryName string) error {
	outputPath := filepath.Join(opts.ArtifactDir, binaryName)
	envVars := append(os.Environ(),
		envCGODisabled,
		envGoOSPrefix+target.platform.OS,
		envGoArchPrefix+target.platform.Arch,
	)
	envVars = append(envVars, resolveLocalEnv(opts.ExtraEnv)...)
	args := []string{"build"}
	if taskrunner.IsVerbose() {
		args = append(args, "-v")
	}
	args = append(args, flagLDFlags, ldflags, "-o", outputPath)
	// Pass-through args precede the package operand: "go build" treats
	// everything after the first operand as a further package path.
	args = append(args, opts.ExtraArgs...)
	args = append(args, opts.BuildPackage)
	cmd := exec.Command("go", args...)
	cmd.Dir = absDir
	cmd.Env = envVars
	return Runner.RunCmd(fmt.Sprintf("go build %s %s", label, opts.BinaryName), cmd)
}

// goTestParams groups the inputs for a local "go test" invocation. It is a
// struct rather than a positional argument list because the call needs a
// directory, a coverage destination, two independent argument channels, and
// the caller-supplied environment.
type goTestParams struct {
	// dir is the project directory the command runs in.
	dir string
	// coverageDir, when non-empty, receives coverage.out.
	coverageDir string
	// extraArgs are GoBuildOptions.ExtraArgs pass-through arguments.
	extraArgs []string
	// testArgs are GoBuildOptions.TestArgs entries, appended after extraArgs.
	testArgs []string
	// extraEnv are GoBuildOptions.ExtraEnv entries ("KEY=VALUE" or bare
	// "KEY"), resolved onto the subprocess environment.
	extraEnv []string
}

// runGoTests runs go test -v ./... in the project directory. When
// coverageDir is non-empty, -coverprofile and -count=1 are added so that a
// fresh coverage.out is always written to that directory. extraArgs are
// caller-supplied pass-through arguments appended after "./..."; testArgs
// (GoBuildOptions.TestArgs) are appended after extraArgs, preserving order.
// extraEnv is layered onto the host environment so --env reaches "go test"
// exactly as it reaches "go build", matching the container path where
// "docker run -e" necessarily applies to every step.
//
// Unlike "go build", trailing placement is correct here: "go test" keeps
// parsing flags after the package pattern, so "-run" and friends work in
// this position.
func runGoTests(p goTestParams) error {
	log.Infof("Running Go tests")
	args := []string{"test"}
	if taskrunner.IsVerbose() {
		args = append(args, "-v")
	}
	if p.coverageDir != "" {
		args = append(args,
			"-coverprofile="+filepath.Join(p.coverageDir, "coverage.out"),
			"-count=1",
		)
	}
	args = append(args, "./...")
	args = append(args, p.extraArgs...)
	args = append(args, p.testArgs...)
	cmd := exec.Command("go", args...)
	cmd.Dir = p.dir
	cmd.Env = localCommandEnv(p.extraEnv)
	return Runner.RunCmd("go test", cmd)
}

// runGoVet runs go vet ./... in the project directory. extraEnv is layered
// onto the host environment so build-affecting variables (CGO_ENABLED,
// GOFLAGS, GOPRIVATE, ...) apply to vetting too, as they do inside the
// build container.
func runGoVet(absDir string, extraEnv []string) error {
	log.Infof("Running go vet")
	cmd := exec.Command("go", "vet", "./...")
	cmd.Dir = absDir
	cmd.Env = localCommandEnv(extraEnv)
	return Runner.RunCmd("go vet", cmd)
}

// localCommandEnv returns the host environment with the caller-supplied
// ExtraEnv entries appended, so later duplicate keys win.
func localCommandEnv(extraEnv []string) []string {
	return append(os.Environ(), resolveLocalEnv(extraEnv)...)
}

// buildGoLibrary handles the library build path: go vet + tests, no binaries.
// In CI it invokes the container with the "test-only" command (libraries
// have no main package, so the image's build+test "test" command would fail).
// Locally it runs go vet (always) and go test (unless --skip-validation).
func buildGoLibrary(absDir, absArtifactDir string, opts GoBuildOptions) error {
	if opts.IsCI {
		return buildGoLibraryCI(absDir, absArtifactDir, opts)
	}
	return buildGoLibraryLocal(absDir, absArtifactDir, opts)
}

// buildGoLibraryCI runs library tests inside a Docker container,
// copies coverage artifacts to the final artifact dir, and rewrites
// coverage paths when requested.
func buildGoLibraryCI(absDir, absArtifactDir string, opts GoBuildOptions) error {
	if opts.SkipValidation {
		return nil
	}

	buildDir := filepath.Join(absDir, "artifacts")
	testResultsDir := filepath.Join(buildDir, dirTestResults)
	if err := os.MkdirAll(testResultsDir, 0777); err != nil {
		return fmt.Errorf(errCreateTestResults, err)
	}
	if err := os.Chmod(buildDir, 0777); err != nil {
		return fmt.Errorf("setting build directory permissions: %w", err)
	}
	if err := os.Chmod(testResultsDir, 0777); err != nil {
		return fmt.Errorf("setting test-results directory permissions: %w", err)
	}

	args := []string{
		"run", "--rm", flagPull, opts.PullPolicy,
		"-e", envGoToolchainAuto,
	}
	mountArgs, err := containerMountArgs(absDir, opts)
	if err != nil {
		return err
	}
	args = append(args, goCacheMountArgs(opts)...)
	args = append(args, mountArgs...)
	args = append(args, opts.BuildImage, "test-only")
	// "test-only" always runs tests, so TestArgs are unconditionally
	// appended after the positional test target, ahead of ExtraArgs.
	args = append(args, testArgDockerArgs(opts.TestArgs)...)
	args = append(args, buildVCSArgs(opts)...)
	args = append(args, opts.ExtraArgs...)
	if err := runDockerWithLabel(fmt.Sprintf("go test %s (docker)", opts.BinaryName), args...); err != nil {
		return fmt.Errorf("CI library tests failed: %w", err)
	}

	resetDockerPermissions(absDir, buildDir)

	if err := copyBuildArtifacts(buildDir, absArtifactDir); err != nil {
		return fmt.Errorf("copying test artifacts: %w", err)
	}

	moduleName := extractModuleName(absDir, opts.BinaryName)
	rewriteCoverageIfNeeded(absArtifactDir, moduleName, opts.CoveragePathPrefix)
	return nil
}

// buildGoLibraryLocal runs go vet and go test locally for library projects,
// producing coverage output when tests are not skipped.
func buildGoLibraryLocal(absDir, absArtifactDir string, opts GoBuildOptions) error {
	if err := runGoVet(absDir, opts.ExtraEnv); err != nil {
		return fmt.Errorf("go vet failed: %w", err)
	}

	if !opts.SkipValidation {
		if err := runLocalTests(absDir, absArtifactDir, opts); err != nil {
			return fmt.Errorf("tests failed: %w", err)
		}
	}

	moduleName := extractModuleName(absDir, opts.BinaryName)
	rewriteCoverageIfNeeded(absArtifactDir, moduleName, opts.CoveragePathPrefix)
	return nil
}

// resetDockerPermissions resets ownership of directories to the current user.
// This is needed after CI Docker builds which create root-owned files.
// Only runs on Linux; no-op on other platforms.
func resetDockerPermissions(dirs ...string) {
	if runtime.GOOS != "linux" {
		return
	}

	u, err := user.Current()
	if err != nil {
		log.Warnf("could not determine current user for permission reset: %v", err)
		return
	}

	ownership := u.Uid + ":" + u.Gid
	for _, dir := range dirs {
		cmd := exec.Command("chown", "-R", ownership, dir)
		taskrunner.PrintVerboseCommand(cmd)
		if err := cmd.Run(); err != nil {
			log.Warnf("failed to reset permissions on %s: %v", dir, err)
		}
	}
}

// relocateArtifacts moves all files from srcDir into dstDir, removing the
// destination entries this build owns first so output from an earlier build
// cannot survive alongside it. After relocation, srcDir is removed.
//
// A destination inside srcDir is refused: moving a directory into its own
// subtree makes the source grow as it is read.
func relocateArtifacts(srcDir, dstDir string) error {
	if comparablePath(srcDir) == comparablePath(dstDir) {
		return nil
	}
	if err := assertDestinationOutsideSource(srcDir, dstDir); err != nil {
		return err
	}

	log.Infof("Relocating artifacts from %s to %s", srcDir, dstDir)

	names, err := dirEntryNames(srcDir)
	if err != nil {
		return fmt.Errorf("reading source directory: %w", err)
	}

	if err := cleanOwnedArtifacts(dstDir, names, srcDir); err != nil {
		return err
	}

	for _, name := range names {
		if err := moveArtifact(filepath.Join(srcDir, name), filepath.Join(dstDir, name)); err != nil {
			return fmt.Errorf("moving %s to %s: %w", name, dstDir, err)
		}
	}

	if err := writeArtifactManifest(dstDir, names); err != nil {
		return err
	}

	// Clean up the now-empty source dir
	_ = os.RemoveAll(srcDir)
	return nil
}

// moveArtifact moves a single entry, falling back to a copy only when the
// rename failed because src and dst live on different filesystems. Every other
// rename failure is returned: treating them all as cross-device is what turned
// a destination-inside-source EINVAL into an unbounded recursive copy.
func moveArtifact(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !isCrossDeviceError(err) {
		return err
	}
	return copyPath(src, dst)
}

// isCrossDeviceError reports whether err is the "invalid cross-device link"
// failure os.Rename returns when src and dst are on different filesystems.
func isCrossDeviceError(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

// copyPath copies a file or directory recursively from src to dst.
func copyPath(src, dst string) error {
	if err := assertDestinationOutsideSource(src, dst); err != nil {
		return err
	}
	return copyPathTree(src, dst)
}

// copyPathTree performs the recursive copy. Containment is checked once by
// copyPath before the descent begins.
func copyPathTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}

	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyPathTree(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}

	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }()

	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}

	_, err = io.Copy(dstFile, srcFile)
	if cerr := dstFile.Close(); cerr != nil && err == nil {
		// Prefer the copy error if both occurred; otherwise return close error.
		err = cerr
	}
	return err
}

// rewriteCoveragePaths rewrites module-relative paths in coverage.out to
// repo-relative paths. moduleName is the Go module name from go.mod (e.g.
// "ca-cert-injection-webhook" or "github.com/org/app"). Lines starting
// with the module name followed by "/" are rewritten to use coveragePrefix.
//
// For example, if moduleName is "golem" and coveragePrefix is
// "projects/golem", lines like:
//
//	golem/cmd/root.go:10.1,12.2 1 1
//
// become:
//
//	projects/golem/cmd/root.go:10.1,12.2 1 1
func rewriteCoveragePaths(artifactDir, moduleName, coveragePrefix string) error {
	coveragePath := filepath.Join(artifactDir, dirTestResults, "coverage.out")

	data, err := os.ReadFile(coveragePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // no coverage file, nothing to do
		}
		return fmt.Errorf("reading coverage file: %w", err)
	}

	oldPrefix := moduleName + "/"
	newPrefix := coveragePrefix + "/"

	log.Infof("Rewriting coverage paths: %q → %q in %s", oldPrefix, newPrefix, coveragePath)

	rewritten := 0
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, oldPrefix) {
			lines[i] = newPrefix + line[len(oldPrefix):]
			rewritten++
		}
	}

	if rewritten == 0 {
		log.Infof("No coverage paths matched prefix %q — skipping write", oldPrefix)
		return nil
	}

	log.Infof("Rewrote %d coverage path(s)", rewritten)

	// Remove before writing: the file may be owned by the Docker container
	// user (e.g. nonroot/UID 65532) with 0644 permissions, making it
	// unwritable by the host user. Deletion only requires write permission
	// on the parent directory (which is 0777 in CI/container builds).
	if err := os.Remove(coveragePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing old coverage file for rewrite: %w", err)
	}
	return os.WriteFile(coveragePath, []byte(strings.Join(lines, "\n")), 0644)
}
