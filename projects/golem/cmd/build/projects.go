package build

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/live"

	"github.com/spf13/cobra"
)

var projectsEjectFlags ejectcli.Flags

func newProjectsCmd() *cobra.Command {
	projectsEjectFlags = ejectcli.Flags{}
	cmd := &cobra.Command{
		Use:   "projects [name...]",
		Short: "Build projects",
		Long: `Build one or more projects by running Taskfile targets.

When one or more project names are given, each is built individually: if a
'build-<name>' task is defined it runs that task, otherwise the project is built
via its detected language default ('gol build <lang> <name>'). When no names
are given, all projects are built — running the 'build-projects' task when it is
defined, otherwise each detected project via its language default.

An empty or absent projects/ directory is skipped gracefully (no error).

Examples:
  gol build projects              # build all
  gol build projects api          # build only 'api'
  gol build projects api worker   # build 'api' and 'worker'`,
		Args: cobra.ArbitraryArgs,
		RunE: cmdlog.WrapRunE("build", wireRunners, func(cmd *cobra.Command, args []string) error {
			workDir, err := getwdFn()
			if err != nil {
				return fmt.Errorf(errGetWd, err)
			}
			if handled, err := handleBuildPlan(&projectsEjectFlags, workDir, ejectScope(workDir, buildProjectsSelector)); handled {
				return err
			}
			return cmdrunner.Live(false, nil, func() error {
				return live.Step(stepBuildProjects, func() error { return executeProjectsBuild(args) })
			})
		}),
	}

	projectsEjectFlags.Register(cmd)
	return cmd
}

// executeProjectsBuild contains the extracted logic from the projects Run closure.
func executeProjectsBuild(args []string) error {
	workDir, _, err := resolveWorkDir()
	if err != nil {
		return err
	}

	if len(args) > 0 {
		return buildNamedProjects(deps.TaskRunner, workDir, args)
	}
	return runBuildProjects(deps.TaskRunner, workDir, skipBuildValidation)
}
