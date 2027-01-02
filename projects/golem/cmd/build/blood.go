package build

import (
	"fmt"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/cmdrunner"

	"github.com/spf13/cobra"
)

const (
	bloodVerb = "blood"
	// flagBloodDir is read back to tell "not given" from an empty value.
	flagBloodDir = "blood-dir"
)

// buildBloodProjectFn is the external Blood build call, stubbed by tests.
var buildBloodProjectFn = builder.BuildBloodProject

// bloodBuildParams bundles the blood command flags.
type bloodBuildParams struct {
	projectDir  string
	projectName string
	artifactDir string
	buildImage  string
	projectType string
	entry       string
	updateBlood bool
	// bloodDir is nil when --blood-dir is not given.
	bloodDir   *string
	skipLint   bool
	pullPolicy string
	env        []string
	extraArgs  []string
}

func newBloodCmd() *cobra.Command {
	var p bloodBuildParams
	var bloodDir string

	cmd := &cobra.Command{
		Use:   bloodVerb + " [name]",
		Short: "Build a Blood project",
		Long: `Check, test, lint and build a Blood project inside the build-blood container.

Blood is pre-alpha and releases often. CI builds use the release in the build
image, which can be older than the latest one; --update-blood gets the latest.
The image follows Blood's releases, so CI builds are not reproducible.

A project is executable when package.blood has an entry field or --entry is
given, else a library, which is not built. Pass --entry to build one program of
a workspace, whose root has no entry. --type overrides the detection.

  Project      Default                   --skip-validation   --skip-lint
  Executable   check, test, lint, build  build               check, test, build
  Library      check, test, lint         check               check, test

The program is written to artifacts/projects/<name>/<name>.

Outside CI the build uses your own Blood install: the first complete one on PATH,
from mise (the version mise uses in the project) or in ~/.blood. Without one it
uses the release in the build image, and --update-blood installs a newer one, if
there is one, in ~/.blood. A host that is not x86-64 Linux uses a golem cache
folder instead of your install. With --update-blood, --env BLOOD_VERSION or
--env BLOOD_UPDATE=1, mise is not asked.

--blood-dir names the install to use, which must be complete. With an install made
by Blood's installer, it must lead to that install's default version (use --env
BLOOD_VERSION for another). Such an install is updated at most once a day, or now
with --update-blood. One whose root is your home folder or a parent of it is
treated as made by hand.
--blood-dir "" mounts nothing from the host.
An install made by Blood's installer and the folder of downloaded packages are
mounted writable, so build only projects you trust with them. Other installs,
normally including mise's, are mounted read-only and never updated.

A project's toolchain pin is honoured; --env BLOOD_VERSION=X.Y.Z picks the
version of one build.

Examples:
  gol build blood app
  gol build blood app --update-blood
  gol build blood tools --entry cli.main
  gol build blood app --blood-dir ""
  gol build blood app --env BLOOD_VERSION=0.0.28
  gol build blood app -- --test-arg -k --test-arg parser

Arguments after a trailing "--" are forwarded to the image, which accepts only
three repeatable named channels and fails on anything else:
  --test-arg   → blood test
  --lint-arg   → blood lint
  --build-arg  → blood build`,
		Args: maxPositionalArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, cmdrunner.LiveRunE("Build", "project", func(cmd *cobra.Command, args []string) error {
			positional, passthrough := splitDashArgs(cmd, args)
			params := p
			params.extraArgs = passthrough
			if cmd.Flags().Changed(flagBloodDir) {
				params.bloodDir = &bloodDir
			}
			if err := executeBloodBuild(positional, params); err != nil {
				return err
			}
			cmdlog.Println("Blood build complete")
			return nil
		})),
	}

	cmd.Flags().StringVar(&p.projectDir, "project-dir", "", "Path to the Blood project directory (derived from positional name if not set)")
	cmd.Flags().StringVar(&p.projectName, "project-name", "", "Project name for artifact output (derived from positional name if not set)")
	cmd.Flags().StringVar(&p.artifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/<name>)")
	cmd.Flags().StringVar(&p.buildImage, "build-image", "", "Docker image for builds (default: "+builder.DefaultBloodBuildImage+")")
	cmd.Flags().StringVar(&p.projectType, "type", "", "Project type: executable or library (auto-detected if not set)")
	cmd.Flags().StringVar(&p.entry, "entry", "", "Entry point to build, such as app.main (default: the one in package.blood)")
	cmd.Flags().BoolVar(&p.updateBlood, "update-blood", false, "Use the latest Blood release now, not the image's (in CI) or the one of the last daily check")
	cmd.Flags().StringVar(&bloodDir, flagBloodDir, "", "Blood install to use; an empty value mounts nothing from the host")
	cmd.Flags().BoolVar(&p.skipLint, "skip-lint", false, "Run check and test but skip the lint step")
	cmd.Flags().StringVar(&p.pullPolicy, "pull-policy", builder.DefaultPullPolicy, "Docker pull policy for the build image (always, missing, never)")
	cmd.Flags().StringVar(&p.pullPolicy, "pull", builder.DefaultPullPolicy, "Alias for --pull-policy")
	addPassthroughFlags(cmd, &p.env)

	return cmd
}

// executeBloodBuild resolves the flags and runs the Blood build.
func executeBloodBuild(args []string, p bloodBuildParams) error {
	if p.pullPolicy != "" {
		if err := builder.ValidatePullPolicy(p.pullPolicy); err != nil {
			return err
		}
	}
	if err := builder.ValidateEnvVars(p.env); err != nil {
		return err
	}

	projectName, projectDir, err := resolveNameAndDir(bloodVerb, args, p.projectName, p.projectDir)
	if err != nil {
		return err
	}

	projectType, err := resolveBloodProjectType(p, projectDir)
	if err != nil {
		return err
	}

	// Blood has no version flag, so nothing is stamped; this checks the
	// repository like the other build verbs do.
	if _, _, err := resolveWorkDir(); err != nil {
		return err
	}

	opts := builder.BloodBuildOptions{
		ProjectDir:     projectDir,
		ProjectName:    projectName,
		ArtifactDir:    p.artifactDir,
		BuildImage:     p.buildImage,
		ProjectType:    projectType,
		Entry:          p.entry,
		UpdateBlood:    p.updateBlood,
		BloodDir:       p.bloodDir,
		SkipValidation: skipBuildValidation,
		SkipLint:       p.skipLint,
		PullPolicy:     p.pullPolicy,
		ExtraEnv:       p.env,
		ExtraArgs:      p.extraArgs,
	}

	cmdlog.Printf("Building Blood project %s\n", projectName)

	if err := buildBloodProjectFn(opts); err != nil {
		return fmt.Errorf("failed to build Blood project: %w", err)
	}
	return nil
}

// resolveBloodProjectType applies --type or detects the type, and says when
// --entry has no effect because no program is built.
func resolveBloodProjectType(p bloodBuildParams, projectDir string) (builder.ProjectType, error) {
	projectType, err := resolveProjectType(p.projectType, projectDir, func(dir string) (builder.ProjectType, string) {
		return builder.DetectBloodProjectType(dir, p.entry)
	})
	if err != nil {
		return "", err
	}
	if p.entry != "" && projectType == builder.ProjectTypeLibrary {
		cmdlog.Printf("Ignoring --entry %s: a library is not built\n", p.entry)
	}
	return projectType, nil
}
