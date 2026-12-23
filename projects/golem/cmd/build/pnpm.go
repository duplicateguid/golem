package build

import (
	"fmt"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"

	"github.com/spf13/cobra"
)

// Package-level function variable for pnpm build external calls.
var buildPnpmProjectFn = builder.BuildPnpmProject

func newPnpmCmd() *cobra.Command {
	var (
		pnpmProjectDir       string
		pnpmProjectName      string
		pnpmArtifactDir      string
		pnpmBuildImage       string
		pnpmLocal            bool
		pnpmSkipLint         bool
		pnpmLintScript       string
		pnpmBuildScript      string
		pnpmTestScript       string
		pnpmStoreDir         string
		pnpmPullPolicy       string
		pnpmNoFrozenLockfile bool
		pnpmEnv              []string
	)

	cmd := &cobra.Command{
		Use:   "pnpm [name]",
		Short: "Build a pnpm/Node frontend project",
		Long: `Build a pnpm/Node frontend project inside the hardened pnpm build container.

This builds pnpm/Node projects on the secured pipeline. The build step order
is install -> lint -> build -> test, executed as a single &&-joined shell
sequence. Scripts are resolved from the project's package.json:
  - A missing lint script is auto-skipped rather than treated as an error.
  - A missing build script or test script (when validation is enabled) is a
    hard error.

By default the install step uses --frozen-lockfile, which requires a committed
pnpm-lock.yaml. Use --no-frozen-lockfile to allow an unfrozen install (e.g.,
when first adding the lockfile or working in a pnpm workspace where the
lockfile lives at the workspace root rather than the project root).

Validation is skippable via --skip-validation (all) or --skip-lint (lint only).

Artifacts land in artifacts/projects/<name>, consistent with other languages.

Pass-through:
  Everything after a bare "--" is forwarded verbatim to the BUILD script only,
  appended as "pnpm run <build-script> -- <args...>" (the pnpm-idiomatic way to
  pass arguments to a script). The lint and test steps are never given these
  arguments. Every pass-through argument is shell-quoted before it is
  interpolated into the &&-joined shell sequence, so values containing spaces
  or shell metacharacters are passed through as inert literals.

  --env KEY=VALUE (repeatable) adds an environment variable to the build. In
  the container it becomes "docker run -e KEY=VALUE", appended after golem's
  own -e flags so an explicit override of HOME, XDG_CACHE_HOME, or CI wins. A
  bare --env KEY inherits KEY from the host environment (and is skipped under
  --local when it is unset).

Examples:
  gol build pnpm web-app
  gol build pnpm admin-ui --no-frozen-lockfile --skip-lint
  gol build pnpm admin-ui --local
  gol build pnpm --project-dir . --project-name web-app
  gol build pnpm myapp --env NODE_OPTIONS=--max-old-space-size=4096 -- --mode production`,
		Args: maxPositionalArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, cmdrunner.LiveRunE("Build", "project", func(cmd *cobra.Command, args []string) error {
			positional, passthrough := splitDashArgs(cmd, args)
			if err := executePnpmBuild(positional, pnpmBuildParams{
				projectDir:       pnpmProjectDir,
				projectName:      pnpmProjectName,
				artifactDir:      pnpmArtifactDir,
				buildImage:       pnpmBuildImage,
				local:            pnpmLocal,
				skipLint:         pnpmSkipLint,
				lintScript:       pnpmLintScript,
				buildScript:      pnpmBuildScript,
				testScript:       pnpmTestScript,
				storeDir:         pnpmStoreDir,
				pullPolicy:       pnpmPullPolicy,
				noFrozenLockfile: pnpmNoFrozenLockfile,
				extraArgs:        passthrough,
				extraEnv:         pnpmEnv,
			}); err != nil {
				return err
			}
			cmdlog.Println("pnpm build complete")
			return nil
		})),
	}

	cmd.Flags().StringVar(&pnpmProjectDir, "project-dir", "", "Path to the pnpm project directory (derived from positional name if not set)")
	cmd.Flags().StringVar(&pnpmProjectName, "project-name", "", "Project name for artifact output (derived from positional name if not set)")
	cmd.Flags().StringVar(&pnpmArtifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/<name>)")
	cmd.Flags().StringVar(&pnpmBuildImage, "build-image", "", "Docker image for builds (default: "+builder.DefaultPnpmBuildImage+")")
	cmd.Flags().BoolVar(&pnpmLocal, "local", false, "Run the build on the host toolchain via mise instead of Docker")
	cmd.Flags().BoolVar(&pnpmSkipLint, "skip-lint", false, "Run build and tests but skip the lint step")
	cmd.Flags().StringVar(&pnpmLintScript, "lint-script", "", "package.json script name for linting (default: "+builder.DefaultPnpmLintScript+")")
	cmd.Flags().StringVar(&pnpmBuildScript, "build-script", "", "package.json script name for the build (default: "+builder.DefaultPnpmBuildScript+")")
	cmd.Flags().StringVar(&pnpmTestScript, "test-script", "", "package.json script name for tests (default: "+builder.DefaultPnpmTestScript+")")
	cmd.Flags().StringVar(&pnpmStoreDir, "store-dir", "", "pnpm content-addressable store path (default: "+builder.DefaultPnpmStoreDir+")")
	cmd.Flags().StringVar(&pnpmPullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the build image (always, missing, never)")
	cmd.Flags().StringVar(&pnpmPullPolicy, "pull", builder.DefaultPullPolicy, "Alias for --pull-policy")
	cmd.Flags().BoolVar(&pnpmNoFrozenLockfile, "no-frozen-lockfile", false, "Disable --frozen-lockfile on pnpm install (default: frozen lockfile is required)")
	addPassthroughFlags(cmd, &pnpmEnv)

	return cmd
}

// pnpmBuildParams bundles the pnpm command flags to keep
// executePnpmBuild's signature small.
type pnpmBuildParams struct {
	projectDir       string
	projectName      string
	artifactDir      string
	buildImage       string
	local            bool
	skipLint         bool
	lintScript       string
	buildScript      string
	testScript       string
	storeDir         string
	pullPolicy       string
	noFrozenLockfile bool
	// extraArgs are the arguments given after "--"; they are forwarded to
	// the pnpm build script as `pnpm run <build-script> -- <args...>`.
	extraArgs []string
	// extraEnv holds the repeatable --env values, forwarded to the build as
	// `docker run -e KEY=VALUE` (or added to the local command environment).
	extraEnv []string
}

// executePnpmBuild contains the extracted logic from the pnpm Run closure.
func executePnpmBuild(args []string, p pnpmBuildParams) error {
	if !p.local && p.pullPolicy != "" {
		if err := builder.ValidatePullPolicy(p.pullPolicy); err != nil {
			return err
		}
	}

	projectName, projectDir, err := resolvePnpmNameAndDir(args, p)
	if err != nil {
		return err
	}

	_, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.ProgramVersion()

	opts := builder.PnpmBuildOptions{
		ProjectDir:     projectDir,
		ProjectName:    projectName,
		ArtifactDir:    p.artifactDir,
		BuildImage:     p.buildImage,
		Local:          p.local,
		SkipValidation: skipBuildValidation,
		SkipLint:       p.skipLint,
		LintScript:     p.lintScript,
		BuildScript:    p.buildScript,
		TestScript:     p.testScript,
		StoreDir:       p.storeDir,
		Semver:         semver,
		PullPolicy:     p.pullPolicy,
		FrozenLockfile: !p.noFrozenLockfile,
		ExtraArgs:      p.extraArgs,
		ExtraEnv:       p.extraEnv,
	}

	cmdlog.Printf("Building pnpm project %s with version %s\n", projectName, semver)

	if err := buildPnpmProjectFn(opts); err != nil {
		return fmt.Errorf("failed to build pnpm project: %w", err)
	}

	return nil
}

// resolvePnpmNameAndDir derives the project name and directory from the
// positional argument, flags, and the project directory basename. A positional
// name takes precedence; when only a directory is given the name is its
// basename (resolved to an absolute path so "--project-dir ." doesn't yield ".").
func resolvePnpmNameAndDir(args []string, p pnpmBuildParams) (string, string, error) {
	projectName := p.projectName
	if len(args) > 0 {
		projectName = args[0]
	}

	projectDir := p.projectDir
	if projectName != "" && projectDir == "" {
		projectDir = resolveProjectDirFn(projectName, "")
	}
	if projectDir == "" {
		return "", "", fmt.Errorf("project directory is required: use a positional name (gol build pnpm <name>) or --project-dir")
	}
	if projectName == "" {
		absDir, err := filepath.Abs(projectDir)
		if err != nil {
			return "", "", fmt.Errorf("resolving project directory %q: %w", projectDir, err)
		}
		projectName = filepath.Base(absDir)
	}
	return projectName, projectDir, nil
}
