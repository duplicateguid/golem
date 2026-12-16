package publish

import (
	"errors"
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/validate"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Task names owned by the publish command's ownership set. They mirror the
// descriptors in internal/eject and scope each sub-command's --plan preview.
const taskPublishImages = "publish-images"

// Per-command plan flag sets. Each command registers its own set and passes its
// step scope to Handle; the command name is always "publish".
var (
	publishEjectFlags ejectcli.Flags
	imagesEjectFlags  ejectcli.Flags
)

// runTaskFn runs a named Taskfile task in workDir with the given vars. It is a
// package var so tests can stub task execution without a real `task` binary.
var runTaskFn = func(workDir, taskName string, vars map[string]string) error {
	tr := taskrunner.NewTaskRunner(taskrunner.WithShowTaskOutput(config.ShowTaskOutput()))
	return tr.RunWithVars(workDir, taskName, vars)
}

// handlePublishPlan runs the shared --plan preview handler for a Run-style
// command (publish, images), exiting non-zero on failure. It
// returns true when the command must stop without executing its normal body.
func handlePublishEject(f *ejectcli.Flags, workDir string, scope []string) bool {
	handled, err := f.HandleAnnotated("publish", workDir, scope, os.Stdout, annotatePublishPlan)
	if handled && err != nil {
		log.Errorf("plan failed: %v", err)
		osExitFn(1)
	}
	return handled
}

// annotatePublishPlan attaches to every publish step the vars runPublishStep
// passes to an overriding task, so the `--plan` invocation is the one that
// runs.
func annotatePublishPlan(cmd *eject.Command) {
	vars := publishStepVars()
	for i := range cmd.Steps {
		cmd.Steps[i].Vars = vars
	}
}

// runPublishStep resolves a single publish step to either its overriding
// Taskfile task or the built-in default, running whichever applies. When no
// task overrides the step the behaviour is identical to the pre-eject pipeline.
func runPublishStep(workDir, taskName string, builtin func()) {
	err := ejectcli.RunStep(workDir, taskName,
		func(t string) error { return runTaskFn(workDir, t, publishStepVars()) },
		func() error { builtin(); return nil },
	)
	if err != nil {
		log.Errorf("task %q failed: %v", taskName, err)
		osExitFn(1)
	}
}

// publishStepVars builds the drop-in Taskfile variables that preserve registry
// and verbosity resolution when an ejected publish task runs.
func publishStepVars() map[string]string {
	vars := map[string]string{}
	switch {
	case publishRegistry != "":
		vars["REGISTRY_ARG"] = "--registry " + publishRegistry
	case publishCluster != "":
		vars["REGISTRY_ARG"] = "--cluster " + publishCluster
	}
	if deps.Verbose != nil && deps.Verbose() {
		vars["VERBOSE_ARG"] = "-v"
	}
	return vars
}

// Package-level function variables for mockability in tests.
var (
	dockerLoginFn = builder.DockerLogin
	pushAllFn     = builder.PushAll
	osExitFn      = os.Exit
	getwdFn       = os.Getwd
)

// Deps holds functions injected from the parent cmd package to avoid
// circular imports. Each field corresponds to a helper defined in cmd/.
type Deps struct {
	ResolveVersion func(workDir string) (*version.VersionResult, error)
	Verbose        func() bool
}

var publishRegistry string
var publishCluster string
var publishUser string
var publishToken string
var deps Deps

// NewPublishCmd creates and returns the publish command with all sub-commands
// registered. The caller must supply Deps to wire shared helpers from the
// parent cmd package.
func NewPublishCmd(d Deps) *cobra.Command {
	deps = d
	publishRegistry = ""
	publishCluster = ""
	publishUser = ""
	publishToken = ""
	publishEjectFlags = ejectcli.Flags{}

	cmd := &cobra.Command{
		Use:   "publish",
		Short: "Publish container images",
		Long: `Publish commands for pushing built container images to registries.

When run without a sub-command, pushes the built container images.

Target registries are determined by one of:
  --registry <url>   Push to a single explicit registry
  --cluster <name>   Push to all registries defined for the named cluster
                     in config.yaml (see 'gol --help' for configuration
                     directory selection)

When neither flag is given, images are pushed to the configured
registries.push host in config.yaml. There is no default: with no flag and no
registries.push, publishing images fails.

Registry credentials are resolved in this order:
  1. --user / --token flags
  2. CI_ARTIFACTORY_USR / CI_ARTIFACTORY_PAT environment variables

Previewing:
  --plan / --dry-run Show whether publishing images runs the built-in default
                     or an overriding Taskfile task (with the exact
                     'task <name> VAR=…' invocation and the file that defines
                     it), without executing.

When a publish-images task is defined it runs instead of the built-in default.
To take ownership of that step, use the 'gol eject' subcommands.`,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			if err := validatePublishRegistrySelection(); err != nil {
				return err
			}
			taskrunner.SetVerbose(deps.Verbose())
			if deps.Verbose() {
				log.SetLevel(log.DebugLevel)
			} else {
				log.SetLevel(log.ErrorLevel)
			}

			// Wire the command runner for builder/validate operations (docker login, push, etc.)
			// Unlike build/deploy/test/validate, publish uses Run: rather than
			// cmdlog.WrapRunE, so there is no per-session cmdlog writer to plumb
			// in here. The runner is therefore constructed without
			// WithOutputSink(...) by design — do not "fix" this by adding a sink
			// that does not exist in this command's lifecycle.
			tr := taskrunner.NewTaskRunner(
				taskrunner.WithShowTaskOutput(config.ShowTaskOutput()),
			)
			builder.Runner = tr
			validate.Runner = tr
			return nil
		},
		// A stray positional can only be a mistyped subcommand; reject it
		// rather than running the whole command on a typo.
		Args: cmdutil.RejectUnknownSubcommand,
		Run: func(cmd *cobra.Command, args []string) {
			workDir, err := os.Getwd()
			if err != nil {
				log.Errorf("failed to get working directory: %v", err)
				osExitFn(1)
				return
			}

			if err := taskrunner.CheckGolemRepo(workDir); err != nil {
				log.Error(err)
				osExitFn(1)
				return
			}

			if handlePublishEject(&publishEjectFlags, workDir, nil) {
				return
			}

			result, err := deps.ResolveVersion(workDir)
			if err != nil {
				log.Errorf("failed to compute version: %v", err)
				osExitFn(1)
				return
			}
			semver := result.VersionTag

			runPublishStep(workDir, taskPublishImages, func() {
				fmt.Printf("Publishing container images with version %s...\n", semver)
				publishContainerImages(semver, result.BaseVersion, result.IsRelease)
			})

			fmt.Println("Publish complete")
		},
	}

	cmd.PersistentFlags().StringVar(&publishRegistry, "registry", "", "Target registry URL (mutually exclusive with --cluster)")
	cmd.PersistentFlags().StringVar(&publishCluster, "cluster", "", "Target cluster name from config.yaml (see --config; mutually exclusive with --registry)")
	cmd.PersistentFlags().StringVar(&publishUser, "user", "", "Registry username (overrides CI_ARTIFACTORY_USR env var)")
	cmd.PersistentFlags().StringVar(&publishToken, "token", "", "Registry token/password (overrides CI_ARTIFACTORY_PAT env var)")
	cmd.MarkFlagsMutuallyExclusive("registry", "cluster")

	publishEjectFlags.Register(cmd)

	cmd.AddCommand(newImagesCmd())

	return cmd
}

// errNoPushRegistry reports that nothing names a registry to push images to.
var errNoPushRegistry = errors.New("no push registry configured: set registries.push in config.yaml, or pass --registry or --cluster")

// publishContainerImages handles the logic for pushing container images to
// one or more registries based on --registry or --cluster flag.
func publishContainerImages(semver, baseVersion string, isRelease bool) {
	registries := resolvePublishRegistries()

	releaseTag := ""
	if !isRelease {
		releaseTag = "latest-dev"
	}

	for _, registry := range registries {
		user := resolveCredential(publishUser, "CI_ARTIFACTORY_USR")
		token := resolveCredential(publishToken, "CI_ARTIFACTORY_PAT")

		// Authenticate if credentials are available
		if user != "" && token != "" {
			if err := dockerLoginFn(registry, user, token); err != nil {
				log.Errorf("failed to log in to registry %s: %v", registry, err)
				osExitFn(1)
				return
			}
		}

		if releaseTag == "" {
			fmt.Printf("Pushing container images to %s (release build; publishing semver and partial-version tags only)...\n", registry)
		} else {
			fmt.Printf("Pushing container images to %s (tag: %s)...\n", registry, releaseTag)
		}
		if err := pushAllFn(publishContainerDir, semver, baseVersion, releaseTag, registry, builder.PushOptions{PrePushRemove: !refreshFloatingTags}); err != nil {
			log.Errorf("failed to push container images to %s: %v", registry, err)
			osExitFn(1)
			return
		}
	}
}

// resolvePublishRegistries determines which registries to push to based on
// the --registry or --cluster flags, falling back to the configured
// `registries.push` default when neither flag is supplied.
func resolvePublishRegistries() []string {
	if err := validatePublishRegistrySelection(); err != nil {
		log.Error(err)
		osExitFn(1)
		return nil
	}

	// Explicit registry flag
	if publishRegistry != "" {
		return []string{publishRegistry}
	}

	// Cluster-based registry resolution
	if publishCluster != "" {
		cluster, err := config.GetCluster(publishCluster)
		if err != nil {
			log.Errorf("cluster resolution failed: %v", err)
			osExitFn(1)
			return nil
		}
		if err := config.RequirePushRegistries(publishCluster, cluster); err != nil {
			log.Errorf("cluster resolution failed: %v", err)
			osExitFn(1)
			return nil
		}
		return cluster.Registries
	}

	// Neither flag set — fall back to the configured push registry.
	registry := config.PushRegistry()
	if registry == "" {
		log.Error(errNoPushRegistry)
		osExitFn(1)
		return nil
	}
	return []string{registry}
}

func validatePublishRegistrySelection() error {
	if publishRegistry != "" && publishCluster != "" {
		return fmt.Errorf("--registry and --cluster are mutually exclusive; specify one or the other")
	}
	return nil
}

// resolveCredential returns the flag value if set, otherwise falls back to
// the named environment variable.
func resolveCredential(flagValue, envVar string) string {
	if flagValue != "" {
		return flagValue
	}
	return os.Getenv(envVar)
}

// resolveCredentials resolves username and token from flags or environment
// variables, returning both values and a list of any missing credential names.
func resolveCredentials() (user, token string, missing []string) {
	user = resolveCredential(publishUser, "CI_ARTIFACTORY_USR")
	token = resolveCredential(publishToken, "CI_ARTIFACTORY_PAT")

	if user == "" {
		missing = append(missing, "username (set CI_ARTIFACTORY_USR or use --user)")
	}
	if token == "" {
		missing = append(missing, "token (set CI_ARTIFACTORY_PAT or use --token)")
	}
	return user, token, missing
}
