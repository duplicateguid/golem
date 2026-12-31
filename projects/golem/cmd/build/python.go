package build

import (
	"fmt"
	"path/filepath"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/cmdrunner"

	"github.com/spf13/cobra"
)

// Package-level function variables for Python build external calls.
var (
	buildPythonProjectFn      = builder.BuildPythonProject
	detectPythonBuildSystemFn = builder.DetectPythonBuildSystem
)

func newPythonCmd() *cobra.Command {
	var (
		pyProjectDir  string
		pyProjectName string
		pyArtifactDir string
		pyBuildImage  string
		pyBuildSystem string
		pyOutput      string
		pyLinter      string
		pySkipLint    bool
		pyPytestMark  string
		pyPullPolicy  string
		pyEnv         []string
	)

	cmd := &cobra.Command{
		Use:   "python [name]",
		Short: "Build a Python project",
		Long: `Build a Python project inside the build-python container.

This builds Python projects with the golem build image instead of a public
upstream image. The build system is auto-detected and overridable:
  - requirements.txt        → pip
  - pyproject.toml + uv.lock → uv
  - pyproject.toml [tool.poetry] / poetry.lock → Poetry

By default the build installs dependencies and runs validation (pytest, then
the lint step). Linting defaults to Ruff (ruff check + ruff format --check);
pass --linter pylint for the legacy pylint + black behaviour. Validation is
skippable via --skip-validation (all) or --skip-lint (lint only).

No distributable is produced unless --output is set:
  - --output wheel   → builds a wheel into the artifacts directory
  - --output onefile → builds a PyInstaller single-file binary

Artifacts land in artifacts/projects/<name>, consistent with other languages.

Examples:
  gol build python web-app
  gol build python web-app --output onefile
  gol build python mylib --output wheel
  gol build python mylib --build-system poetry --skip-lint
  gol build python mylib --linter pylint
  gol build python mylib --pytest-marker smoke
  gol build python --project-dir . --project-name web-app --output onefile
  gol build python myapp --env PIP_INDEX_URL=https://pypi.example.com/simple
  gol build python myapp -- --test-arg -x --lint-arg --fix

Extra environment variables can be forwarded to the build container with
repeatable --env KEY=VALUE flags; they are applied after golem's own -e
flags, so a caller-supplied value wins. Unlike the other build verbs, the
Python build image's entrypoint does NOT accept free-form arguments after a
trailing "--": it hard-fails on anything it doesn't recognise, because a
single invocation drives install, pytest, lint, wheel, and PyInstaller steps
and an unqualified flag has no unambiguous destination. Instead, pass-through
arguments after "--" must use one of five explicit, repeatable named
channels, forwarded to the step named:
  --install-arg  → uv sync / poetry install / uv pip install
  --test-arg     → pytest
  --lint-arg     → the linter (ruff check or pylint; not the formatter)
  --wheel-arg    → uv build / poetry build
  --onefile-arg  → PyInstaller
Requires build image version 2.2.0 or newer.`,
		Args: maxPositionalArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, cmdrunner.LiveRunE("Build", "project", func(cmd *cobra.Command, args []string) error {
			positional, passthrough := splitDashArgs(cmd, args)
			if err := executePythonBuild(positional, pythonBuildParams{
				projectDir:   pyProjectDir,
				projectName:  pyProjectName,
				artifactDir:  pyArtifactDir,
				buildImage:   pyBuildImage,
				buildSystem:  pyBuildSystem,
				output:       pyOutput,
				linter:       pyLinter,
				skipLint:     pySkipLint,
				pytestMarker: pyPytestMark,
				pullPolicy:   pyPullPolicy,
				env:          pyEnv,
				extraArgs:    passthrough,
			}); err != nil {
				return err
			}
			cmdlog.Println("Python build complete")
			return nil
		})),
	}

	cmd.Flags().StringVar(&pyProjectDir, "project-dir", "", "Path to the Python project directory (derived from positional name if not set)")
	cmd.Flags().StringVar(&pyProjectName, "project-name", "", "Project name for artifact output (derived from positional name if not set)")
	cmd.Flags().StringVar(&pyArtifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/<name>)")
	cmd.Flags().StringVar(&pyBuildImage, "build-image", "", "Docker image for builds (default: "+builder.DefaultPythonBuildImage+")")
	cmd.Flags().StringVar(&pyBuildSystem, "build-system", "", "Python build system: auto, uv, poetry, or requirements (auto-detected if not set)")
	cmd.Flags().StringVar(&pyOutput, "output", "", "Distributable to produce: wheel or onefile (default: none, validation only)")
	cmd.Flags().StringVar(&pyLinter, "linter", "", "Linter for the lint step: ruff or pylint (default: ruff, the image default)")
	cmd.Flags().BoolVar(&pySkipLint, "skip-lint", false, "Run pytest but skip the lint step")
	cmd.Flags().StringVar(&pyPytestMark, "pytest-marker", "", "Pytest marker expression to select tests (pytest -m <expr>); no match stays lenient")
	cmd.Flags().StringVar(&pyPullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the build image (always, missing, never)")
	cmd.Flags().StringVar(&pyPullPolicy, "pull", builder.DefaultPullPolicy, "Alias for --pull-policy")
	addPassthroughFlags(cmd, &pyEnv)

	return cmd
}

// pythonBuildParams bundles the python command flags to keep
// executePythonBuild's signature small.
type pythonBuildParams struct {
	projectDir   string
	projectName  string
	artifactDir  string
	buildImage   string
	buildSystem  string
	output       string
	linter       string
	skipLint     bool
	pytestMarker string
	pullPolicy   string
	env          []string
	extraArgs    []string
}

// executePythonBuild contains the extracted logic from the python Run closure.
func executePythonBuild(args []string, p pythonBuildParams) error {
	if p.pullPolicy != "" {
		if err := builder.ValidatePullPolicy(p.pullPolicy); err != nil {
			return err
		}
	}

	output, err := parsePythonOutput(p.output)
	if err != nil {
		return err
	}

	linter, err := resolvePythonLinter(p.linter)
	if err != nil {
		return err
	}

	if err := builder.ValidateEnvVars(p.env); err != nil {
		return err
	}

	projectName, projectDir, err := resolvePythonNameAndDir(args, p)
	if err != nil {
		return err
	}

	buildSystem, err := resolvePythonBuildSystem(p.buildSystem, projectDir)
	if err != nil {
		return err
	}

	_, result, err := resolveWorkDir()
	if err != nil {
		return err
	}
	semver := result.ProgramVersion()

	opts := builder.PythonBuildOptions{
		ProjectDir:     projectDir,
		ProjectName:    projectName,
		ArtifactDir:    p.artifactDir,
		BuildImage:     p.buildImage,
		BuildSystem:    buildSystem,
		Output:         output,
		Linter:         linter,
		SkipValidation: skipBuildValidation,
		SkipLint:       p.skipLint,
		PytestMarker:   p.pytestMarker,
		Semver:         semver,
		PullPolicy:     p.pullPolicy,
		ExtraEnv:       p.env,
		ExtraArgs:      p.extraArgs,
	}

	cmdlog.Printf("Building Python project %s (%s) with version %s\n", projectName, buildSystem, semver)

	if err := buildPythonProjectFn(opts); err != nil {
		return fmt.Errorf("failed to build Python project: %w", err)
	}

	return nil
}

// resolvePythonNameAndDir is resolveNameAndDir for the python flags.
func resolvePythonNameAndDir(args []string, p pythonBuildParams) (string, string, error) {
	return resolveNameAndDir("python", args, p.projectName, p.projectDir)
}

// resolveNameAndDir derives the project name and directory of "gol build
// <verb>" from the positional argument, flags, and the project directory
// basename. A positional name takes precedence; when only a directory is given
// the name is its basename (resolved to an absolute path so "--project-dir ."
// doesn't yield ".").
func resolveNameAndDir(verb string, args []string, projectName, projectDir string) (string, string, error) {
	if len(args) > 0 {
		projectName = args[0]
	}

	if projectName != "" && projectDir == "" {
		projectDir = resolveProjectDirFn(projectName, "")
	}
	if projectDir == "" {
		return "", "", fmt.Errorf("project directory is required: use a positional name (gol build %s <name>) or --project-dir", verb)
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

// parsePythonOutput validates the --output flag value.
func parsePythonOutput(value string) (builder.PythonOutput, error) {
	switch builder.PythonOutput(value) {
	case builder.PythonOutputNone, builder.PythonOutputWheel, builder.PythonOutputOnefile:
		return builder.PythonOutput(value), nil
	default:
		return "", fmt.Errorf("invalid --output value %q: must be 'wheel' or 'onefile' (omit for validation only)", value)
	}
}

// resolvePythonLinter validates the --linter flag value. An empty value is
// valid and defers linter selection to the build image default (ruff).
func resolvePythonLinter(value string) (builder.PythonLinter, error) {
	switch builder.PythonLinter(value) {
	case builder.PythonLinterDefault, builder.PythonLinterRuff, builder.PythonLinterPylint:
		return builder.PythonLinter(value), nil
	default:
		return "", fmt.Errorf("invalid --linter value %q: must be 'ruff' or 'pylint'", value)
	}
}

// resolvePythonBuildSystem validates an explicit --build-system flag or
// auto-detects the build system from projectDir.
func resolvePythonBuildSystem(value, projectDir string) (builder.PythonBuildSystem, error) {
	if value != "" {
		bs := builder.PythonBuildSystem(value)
		switch bs {
		case builder.PythonBuildAuto, builder.PythonBuildUv, builder.PythonBuildPoetry, builder.PythonBuildRequirements:
			return bs, nil
		default:
			return "", fmt.Errorf("invalid --build-system value %q: must be 'auto', 'uv', 'poetry', or 'requirements'", value)
		}
	}
	bs, reason := detectPythonBuildSystemFn(projectDir)
	cmdlog.Printf("Detected Python build system: %s (%s)\n", bs, reason)
	return bs, nil
}
