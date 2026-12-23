package cmdrunner

import (
	"os"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/explain"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"

	"github.com/spf13/cobra"
)

// Live runs the work of a command behind the live tree when a person is
// watching. In CI, in a pipe and with --verbose it only calls fn, whose output
// is then printed as it comes.
//
// timeline prints the waterfall chart at the end. success is the headline of
// the closing summary, and nil means the command itself.
func Live(timeline bool, success func() string, fn func() error) error {
	tty := taskrunner.IsTTY()
	return live.Run(live.Options{
		Title:      commandLine(os.Args),
		Visible:    tty && !taskrunner.IsVerbose(),
		Chart:      tty && (timeline || config.AlwaysShowTimeline()),
		LogPath:    cmdlog.FailureLog(),
		Explain:    explainCommand(),
		KeepOutput: config.ShowTaskOutput(),
		Redirected: cmdlog.RouteLogger,
		Success:    success,
	}, fn)
}

// LiveRunE is [Live] for a command that is a single step. The step is named
// after the first argument, e.g. "Build api".
func LiveRunE(verb, noun string, run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		name := noun
		if len(args) > 0 && cmd.ArgsLenAtDash() != 0 {
			name = args[0]
		}
		return Live(false, nil, func() error {
			return live.Step(verb+" "+name, func() error { return run(cmd, args) })
		})
	}
}

// explainCommand is offered only when the CLI it needs is installed.
func explainCommand() string {
	if !explain.Available() {
		return ""
	}
	return "gol explain"
}

// commandLine is the command as the user would type it again.
func commandLine(args []string) string {
	if len(args) == 0 {
		return "gol"
	}
	return strings.Join(append([]string{"gol"}, args[1:]...), " ")
}
