package validate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	internalvalidate "github.com/duplicateguid/golem/projects/golem/internal/validate"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/spf13/cobra"
)

// Deps holds functions injected from the parent cmd package to avoid
// circular imports.
type Deps struct {
	ResolveVersion func(workDir string) (*version.VersionResult, error)
}

var deps Deps

var (
	validateChartsFn = internalvalidate.ValidateCharts
	getwdFn          = os.Getwd
	hasSubdirsFn     = taskrunner.HasSubdirs
	newTaskRunnerFn  = cmdrunner.New
)

// taskRunner is the TaskRunner used to execute ejected (overriding) tasks. It is
// wired by wireRunners before each command body runs and cleared afterwards.
var taskRunner *taskrunner.TaskRunner

// validateEjectFlags holds the eject/plan flags for the top-level validate
// command (whole-command scope: both validate steps).
var validateEjectFlags ejectcli.Flags

// NewValidateCmd creates and returns the validate command with all
// sub-commands registered. The caller must supply Deps to wire shared
// helpers from the parent cmd package.
func NewValidateCmd(d Deps) *cobra.Command {
	deps = d
	validateEjectFlags = ejectcli.Flags{}

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate Helm charts or run security checks",
		Long: `Validation commands for checking Helm charts and running security scans.

When run without a sub-command, runs all applicable validations (Helm chart
validation followed by security scans).
Use "validate charts" or "validate security" to run specific checks.

Plan preview:
  Each validation step (validate-charts, validate-security) resolves to a
  user-owned Taskfile task when one of that name is defined, else the built-in
  default runs. Preview the resolution without executing:

    gol validate --plan            # show built-in vs task per step (no run)
    gol validate security --plan   # preview only the security step

  To override a step, define a task of its name in taskfile.yml or a flattened
  include; validate-charts and validate-security are not 'gol eject task'
  targets.`,
		// A stray positional can only be a mistyped subcommand; reject it
		// rather than running the whole command on a typo.
		Args: cmdutil.RejectUnknownSubcommand,
		RunE: cmdlog.WrapRunE("validate", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := getwdFn()
			if err != nil {
				return fmt.Errorf("failed to get working directory: %w", err)
			}

			if handled, err := validateEjectFlags.Handle("validate", workDir, nil, os.Stdout); handled {
				return err
			}

			result, err := deps.ResolveVersion(workDir)
			if err != nil {
				return fmt.Errorf("failed to compute version: %w", err)
			}

			cmdlog.Println("Running validations...")

			if err := runValidateStep(workDir, "validate-charts", func() error {
				return builtinValidateCharts(workDir, result.VersionTag)
			}); err != nil {
				return err
			}

			if err := runValidateStep(workDir, "validate-security", func() error {
				return builtinValidateSecurity(workDir)
			}); err != nil {
				return err
			}

			cmdlog.Println("Validations complete")
			return nil
		}),
	}

	validateEjectFlags.Register(cmd)
	cmd.AddCommand(newChartsCmd())
	cmd.AddCommand(newSecurityCmd())

	return cmd
}

// runValidateStep resolves a single validate step and either runs its ejected
// task override or the supplied built-in fallback.
func runValidateStep(workDir, taskName string, builtin func() error) error {
	return ejectcli.RunStep(workDir, taskName, func(t string) error {
		return taskRunner.Run(workDir, t)
	}, builtin)
}

// builtinValidateCharts runs the built-in Helm chart validation, gracefully
// skipping when no helm-charts/ subdirectories are present.
//
// RunHelmValidation already prefixes its failure with "helm chart validation
// failed"; wrapping it again here repeated the phrase in the rendered summary,
// which is the line a CI job tail shows.
func builtinValidateCharts(workDir, semver string) error {
	if hasSubdirsFn(filepath.Join(workDir, layout.For(workDir).HelmCharts)) {
		cmdlog.Println("  Validating Helm charts...")
		if err := RunHelmValidation(workDir, semver, "", ""); err != nil {
			return err
		}
		cmdlog.Println("  Helm chart validation passed")
		return nil
	}
	cmdlog.Println("  Helm chart validation: N/A (no charts found)")
	return nil
}

// builtinValidateSecurity runs the built-in security scan.
func builtinValidateSecurity(workDir string) error {
	cmdlog.Println("  Running security scan...")
	if err := scanSecurityFn(workDir, "artifacts/sboms"); err != nil {
		return fmt.Errorf("security scan failed: %w", err)
	}
	cmdlog.Println("  Security scan passed")
	return nil
}

// wireRunners creates a TaskRunner and assigns it to the internal builder and
// validate package runners via cmdrunner.WireBuilderValidate, which clears both
// back to literal nil for the cleanup (nil writer) call so runner state does not
// leak across command executions in the same process. The runner is also stored
// on taskRunner so the command body can execute ejected task overrides.
func wireRunners(w io.Writer) {
	taskRunner = cmdrunner.WireBuilderValidate(w, newTaskRunnerFn)
}

// RunHelmValidation runs helm-chart validation. It is exported so the
// parent cmd package can delegate to it.
// When helmImage or pullPolicy are non-empty they take precedence over
// the flags registered on the validate charts sub-command.
// An unset image stays empty so internal validation resolves the configured
// default at execution time.
func RunHelmValidation(workDir, semver, helmImage, pullPolicy string) error {
	if helmImage == "" {
		helmImage = validateHelmImage
	}
	if pullPolicy == "" {
		pullPolicy = validatePullPolicy
	}
	return validateChartsFn(workDir, semver, helmImage, pullPolicy)
}
