package build

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/spf13/cobra"
)

// flagNamePlatforms is the name of the --platforms flag.
const flagNamePlatforms = "platforms"

// flagNameTestArg is the name of the repeatable --test-arg flag, forwarded
// to "go test" only. See goBuildFlags.testArgs for the routing contract.
const flagNameTestArg = "test-arg"

// testArgFlagUsage is the usage string for --test-arg.
const testArgFlagUsage = "Extra argument forwarded to \"go test\" only (repeatable, one value per occurrence). Requires build image v2.2.0+"

// Package-level function variables for Go build external calls.
var (
	buildGoProjectFn       = builder.BuildGoProject
	detectGoProjectTypeFn  = builder.DetectGoProjectType
	detectGoBuildPkgTypeFn = builder.DetectGoBuildPackageType
	resolveGoBinaryNameFn  = builder.ResolveGoBinaryName
	resolveGoArtifactDirFn = builder.ResolveGoArtifactDir
)

// goBuildFlags collects the flag values consumed by executeGoBuild. Fields
// mirror the "gol build go" CLI flags one-to-one.
type goBuildFlags struct {
	projectDir     string
	binaryName     string
	artifactDir    string
	buildImage     string
	coveragePrefix string
	projectType    string
	local          bool
	pullPolicy     string
	goCacheDir     string
	goModCacheDir  string
	buildPackage   string
	// platforms holds the comma-separated --platforms entries
	// ("<goos>/<goarch>") that select the cross-compile targets.
	platforms []string
	// extraEnv holds repeatable --env KEY=VALUE entries forwarded to the
	// build container (or subprocess environment on --local) as caller-
	// supplied environment variables.
	extraEnv []string
	// extraArgs holds pass-through arguments captured after "--" on the
	// command line, forwarded to the build image entrypoint / local Go
	// toolchain. See GoBuildOptions.ExtraArgs for routing semantics.
	extraArgs []string
	// testArgs holds repeatable --test-arg entries, forwarded to "go test"
	// only. See GoBuildOptions.TestArgs for the routing contract.
	testArgs []string
	// mountRepo mounts the git repository root into the build container.
	// See GoBuildOptions.MountRepo.
	mountRepo bool
}

func newGoCmd() *cobra.Command {
	var flags goBuildFlags

	cmd := &cobra.Command{
		Use:   "go [name]",
		Short: "Build a Go project",
		Long: `Build a Go project for one or more platforms.

This command replaces the generic go.yml task file, building Go binaries
directly without requiring Taskfile includes. It compiles a binary per
requested platform (linux/amd64 and windows/amd64 by default), embedding
version information via ldflags.

Project type is automatically detected (executable vs library) based on
whether the project root (or cmd/) contains a package main. When
--build-package names a local directory (e.g. ./cmd/myapp), a .go file or an
import path inside the project's module, that package is inspected instead,
and the build fails if it holds no package main. Any other --build-package
value (a "..." pattern or an import path outside the module) cannot be
inspected and requires an explicit --type.
Use --type to override.

For executables: builds one binary per platform + tests.
For libraries: runs go vet + tests (no binary output).

Platforms:
  --platforms takes a comma-separated list of "<goos>/<goarch>" pairs and
  defaults to "linux/amd64,windows/amd64". Each component must be lowercase
  alphanumeric, as every Go port is, so typos are rejected up front instead
  of producing a strange artifact filename; there is no allowlist, so new
  Go ports work without a golem release. Binaries keep their historical
  names for the two default targets ("<name>" and "<name>.exe"); any
  additional platform is written as "<name>-<goos>-<goarch>" (plus ".exe"
  on Windows), e.g. "<name>-linux-arm64". Tests run against linux/amd64
  whenever it is in the list, regardless of position — it is the only
  platform the build image can execute. A container build whose list omits
  linux/amd64 has no target that can run the tests, so it fails
  immediately; add linux/amd64 or pass --skip-validation. --local is
  unaffected: it cross-compiles with "go build" but runs "go test"
  natively on the host.

    gol build go myapp --platforms linux/amd64
    gol build go myapp --platforms linux/amd64,linux/arm64,darwin/arm64
    gol build go myapp --platforms darwin/arm64 --skip-validation

Monorepo sibling modules: if the project's go.mod has a local
"replace => ../sibling" directive, the sibling module is automatically
bind-mounted read-only into the container, so in-repo dependencies build
without vendoring or publishing. No extra flags are needed.

Whole-repository mount: --mount-repo mounts the git repository root
read-only at /repo with the project read-write on top at its own path, and
runs the build there, for projects whose tests read files elsewhere in the
repository through relative paths. It adds -buildvcs=false unless a
-buildvcs value is already set through pass-through args or GOFLAGS, and
fails when the project is not inside a git repository. Ignored with --local.

Builds run inside a Docker container by default, matching CI behaviour.
Use --local to build with the host Go toolchain instead.

Pass-through args and env:
  Arguments after a "--" separator are forwarded verbatim to the build
  image's build-and-test entrypoint (or to the host Go toolchain with
  --local). --env KEY=VALUE (repeatable) injects extra environment
  variables into the build container as "-e KEY=VALUE"; a bare --env KEY
  (no "=") inherits KEY from the host environment, matching Docker's
  valueless "-e KEY". With --local, --env is applied to the environment of
  every step — "go build", "go test", and "go vet" alike — matching the
  container path, where "docker run -e" applies to the whole container.

  Routing caveat: on the container path, the image forwards unrecognised
  args to "go build" for executable projects (build/test) and to
  "go test" for library projects ("test-only"). So --args after "--"
  affect compilation for executables but affect tests for libraries. On
  --local builds, pass-through args are forwarded to both "go build" and
  "go test" for consistency. Use --test-arg (below) to target "go test"
  for executables on the container path.

--test-arg:
  Repeatable; one value per occurrence (--test-arg -race --test-arg
  -tags=integration, never a single space-joined value). Values are
  forwarded to "go test" only, never "go build", on both the container
  and --local paths. Requires build image version 2.2.0 or newer. Prefer the "-flag=value" form
  (e.g. "-tags=integration") over "-flag value".

    gol build go myapp --test-arg -race --test-arg -tags=integration

Examples:
  gol build go myapp
  gol build go myapp --type library
  gol build go myapp --skip-validation
  gol build go myapp --local
  gol build go myapp --build-package ./cmd
  gol build go myapp --platforms linux/amd64,linux/arm64
  gol build go myapp --env GOFLAGS=-mod=mod -- -trimpath -tags=prod
  gol build go myapp --env CGO_ENABLED=1 --env GOPRIVATE
  gol build go myapp --test-arg -race --test-arg -run=TestSlow
  gol build go --project-dir ./projects/myapp --binary-name myapp
  gol build go --project-dir . --binary-name myapp --skip-validation
  gol build go --project-dir . --binary-name myapp --build-image custom-go:latest
  gol build go --project-dir . --binary-name myapp --build-image localhost/my-go:dev --pull never
  gol build go --project-dir ./projects/myapp --binary-name myapp --artifact-dir ./artifacts/projects/myapp --coverage-path-prefix projects/myapp

Cache mounts:
  --go-cache-dir and --go-mod-cache-dir mount host Go caches into the
  container, dramatically speeding up repeated builds. Values are
  auto-discovered from the Go toolchain (go env GOCACHE / GOMODCACHE),
  so they work out of the box when Go is installed locally. Override
  with explicit flags or environment variables if needed:

    gol build go myapp
    gol build go myapp --go-cache-dir $HOME/.cache/go-build

Using local images with --build-image:
  Prefix with "localhost/" so Docker resolves it locally instead of
  prepending the registry configured in registries.pull:

    gol build go myapp --build-image localhost/my-go:dev --pull never`,
		Args: maxPositionalArgs(1),
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// Defer Go cache discovery to invocation time so that every
			// golem command doesn't spawn `go env` at startup.
			// Skip entirely for local builds where cache mounts are unused.
			if flags.local {
				return nil
			}
			if !cmd.Flags().Changed("go-cache-dir") {
				flags.goCacheDir = goEnvDefault("GOCACHE")
			}
			if !cmd.Flags().Changed("go-mod-cache-dir") {
				flags.goModCacheDir = goEnvDefault("GOMODCACHE")
			}
			return nil
		},
		RunE: cmdlog.WrapRunE("build", wireRunners, cmdrunner.LiveRunE("Build", "project", func(cmd *cobra.Command, args []string) error {
			if err := validatePlatformsFlag(cmd, flags.platforms); err != nil {
				return err
			}
			positional, passthrough := splitDashArgs(cmd, args)
			flags.extraArgs = passthrough
			if err := executeGoBuild(positional, flags); err != nil {
				return err
			}
			cmdlog.Println("Go build complete")
			return nil
		})),
	}

	cmd.Flags().StringVar(&flags.projectDir, "project-dir", "", "Path to the Go project directory (derived from positional name if not set)")
	cmd.Flags().StringVar(&flags.binaryName, "binary-name", "", "Output binary name (derived from positional name if not set)")
	cmd.Flags().StringVar(&flags.artifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/<name>)")
	cmd.Flags().StringVar(&flags.buildImage, "build-image", "", "Docker image for container builds (default: "+builder.DefaultGoBuildImage+")")
	cmd.Flags().StringVar(&flags.coveragePrefix, "coverage-path-prefix", "", "Rewrite coverage.out paths from Go module name to this prefix")
	cmd.Flags().StringVar(&flags.projectType, "type", "", "Project type: executable or library (auto-detected if not specified)")
	cmd.Flags().BoolVar(&flags.local, "local", false, "Use the host Go toolchain instead of the default container build")
	cmd.Flags().StringVar(&flags.pullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the build image (always, missing, never)")
	cmd.Flags().StringVar(&flags.pullPolicy, "pull", builder.DefaultPullPolicy, "Alias for --pull-policy")
	cmd.Flags().StringVar(&flags.goCacheDir, "go-cache-dir", "",
		"Host Go build cache directory to mount into the container (default: $GOCACHE or go env GOCACHE)")
	cmd.Flags().StringVar(&flags.goModCacheDir, "go-mod-cache-dir", "",
		"Host Go module cache directory to mount into the container (default: $GOMODCACHE or go env GOMODCACHE)")
	cmd.Flags().StringVar(&flags.buildPackage, "build-package", "",
		"Go package path to build (default: \".\"). Use \"./cmd\" for kubebuilder/operator-sdk projects with cmd/main.go")
	cmd.Flags().StringSliceVar(&flags.platforms, flagNamePlatforms, builder.DefaultGoPlatformSpecs(),
		"Comma-separated <goos>/<goarch> cross-compile targets")
	cmd.Flags().StringArrayVar(&flags.testArgs, flagNameTestArg, nil, testArgFlagUsage)
	cmd.Flags().BoolVar(&flags.mountRepo, "mount-repo", false,
		"Mount the git repository root read-only into the build container and build the project from its path inside it")
	addPassthroughFlags(cmd, &flags.extraEnv)

	return cmd
}

// validatePlatformsFlag rejects an explicitly empty --platforms value. Cobra
// parses `--platforms ""` into an empty slice, which would otherwise be
// indistinguishable from "flag not set" and silently fall back to the default
// platform list. Entry-level validation ("<goos>/<goarch>") lives in the
// builder package.
func validatePlatformsFlag(cmd *cobra.Command, platforms []string) error {
	if cmd.Flags().Changed(flagNamePlatforms) && len(platforms) == 0 {
		return fmt.Errorf("--%s requires at least one \"<goos>/<goarch>\" entry", flagNamePlatforms)
	}
	return nil
}

// executeGoBuild contains the extracted logic from the go Run closure.
func executeGoBuild(args []string, flags goBuildFlags) error {
	if flags.pullPolicy != "" {
		if err := builder.ValidatePullPolicy(flags.pullPolicy); err != nil {
			return err
		}
	}
	var projectName string
	if len(args) > 0 {
		projectName = args[0]
	}

	projectDir, binaryName, artifactDir := resolveGoNames(projectName, flags)
	if projectDir == "" {
		return fmt.Errorf("project directory is required: use a positional name (gol build go <name>) or --project-dir")
	}
	if binaryName == "" {
		binaryName = filepath.Base(projectDir)
	}

	// Auto-infer coverage path prefix from positional project name.
	// When a project lives under projects/<name>, coverage paths need to be
	// rewritten from the module name to that path for SonarQube.
	coveragePrefix := flags.coveragePrefix
	if coveragePrefix == "" && projectName != "" {
		coveragePrefix = path.Join(layout.For(".").Projects, projectName)
	}

	pType, err := resolveGoProjectType(flags, projectDir)
	if err != nil {
		return err
	}

	workDir, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.VersionTag

	opts := builder.GoBuildOptions{
		ProjectDir:         projectDir,
		BinaryName:         binaryName,
		ArtifactDir:        artifactDir,
		BuildImage:         flags.buildImage,
		SkipValidation:     skipBuildValidation,
		IsCI:               !flags.local,
		Semver:             semver,
		GitCommit:          gitCommitHash(workDir),
		BuildDate:          time.Now().UTC().Format("2006-01-02"),
		CoveragePathPrefix: coveragePrefix,
		ProjectType:        pType,
		PullPolicy:         flags.pullPolicy,
		GoCacheDir:         flags.goCacheDir,
		GoModCacheDir:      flags.goModCacheDir,
		BuildPackage:       flags.buildPackage,
		ExtraArgs:          flags.extraArgs,
		ExtraEnv:           flags.extraEnv,
		Platforms:          flags.platforms,
		TestArgs:           flags.testArgs,
		MountRepo:          flags.mountRepo,
	}

	cmdlog.Printf("Building Go project %s (%s) with version %s\n", binaryName, pType, semver)

	if err := buildGoProjectFn(opts); err != nil {
		return fmt.Errorf("failed to build Go project: %w", err)
	}

	return nil
}

// resolveGoProjectType resolves the Go project type. An explicit --type wins;
// otherwise an explicit --build-package is inspected instead of the project
// root so that a cmd/<name>/main.go layout is not misdetected as a library.
func resolveGoProjectType(flags goBuildFlags, projectDir string) (builder.ProjectType, error) {
	if flags.projectType != "" || flags.buildPackage == "" {
		return resolveProjectType(flags.projectType, projectDir, detectGoProjectTypeFn)
	}
	pType, reason, err := detectGoBuildPkgTypeFn(projectDir, flags.buildPackage)
	if err != nil {
		return "", err
	}
	cmdlog.Printf("Detected project type: %s (%s)\n", pType, reason)
	return pType, nil
}

// resolveGoNames derives the project directory, binary name, and artifact
// directory from the positional project name when the corresponding flags
// were not set explicitly.
func resolveGoNames(projectName string, flags goBuildFlags) (projectDir, binaryName, artifactDir string) {
	projectDir, binaryName, artifactDir = flags.projectDir, flags.binaryName, flags.artifactDir
	if projectName == "" {
		return projectDir, binaryName, artifactDir
	}
	if projectDir == "" {
		projectDir = resolveProjectDirFn(projectName, "")
	}
	if binaryName == "" {
		binaryName = resolveGoBinaryNameFn(projectName, "")
	}
	if artifactDir == "" {
		artifactDir = resolveGoArtifactDirFn(projectName, "")
	}
	return projectDir, binaryName, artifactDir
}

// goEnvDefault returns the value of the named Go environment variable.
// It checks os.Getenv first; if empty, it falls back to `go env <name>`.
// Returns empty string if both lookups fail (e.g. Go is not installed).
func goEnvDefault(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// detectCI returns true if common CI environment variables are set.
func detectCI() bool {
	ciVars := []string{"VERSION_TAG", "GOLEM_CI", "CI", "GITHUB_ACTIONS", "GITLAB_CI", "JENKINS_URL"}
	for _, v := range ciVars {
		if os.Getenv(v) != "" {
			return true
		}
	}
	return false
}

const shortGitCommitLength = 8

// gitCommitHash returns the first 8 characters of HEAD for optional build metadata.
func gitCommitHash(workDir string) string {
	hash, err := version.NewGitClient(workDir).FullSHA()
	if err != nil {
		cmdlog.Fprintln(os.Stderr, "Warning: cannot read git commit metadata:", err)
		return ""
	}
	if len(hash) < shortGitCommitLength {
		cmdlog.Fprintln(os.Stderr, "Warning: git returned a commit SHA shorter than 8 characters")
		return ""
	}
	return hash[:shortGitCommitLength]
}
