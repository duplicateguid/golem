package cmdrunner

import (
	"os"
	"strings"
	"time"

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
	opts := live.Options{
		Title:      commandLine(os.Args),
		Visible:    tty && !taskrunner.IsVerbose(),
		Chart:      tty && (timeline || config.AlwaysShowTimeline()),
		LogPath:    cmdlog.FailureLog(),
		Explain:    explainCommand(),
		KeepOutput: config.ShowTaskOutput(),
		Redirected: cmdlog.RouteLogger,
		Success:    success,
	}
	if history != nil {
		opts.Usual, opts.Finished = history.Usual, history.Save
	}
	return live.Run(opts, fn)
}

// History keeps the times of earlier runs.
type History interface {
	// Usual is how long a step with these items takes, if that is known.
	Usual(step string, items []string) (time.Duration, bool)
	// Save adds a finished run.
	Save(live.Record)
}

var history History

// UseHistory makes the commands of this process save their times in h and
// estimate from it. nil, the default, keeps no times.
func UseHistory(h History) { history = h }

// Timed runs fn, which prints its own output, and saves how long it took as one
// step with one item. Inside [Live] it only calls fn.
func Timed(step, kind, name string, fn func() error) error {
	if history == nil || live.Tracking() {
		return fn()
	}
	started := time.Now()
	err := fn()
	took, status := time.Since(started), live.Done
	if err != nil {
		status = live.Failed
	}
	history.Save(live.Record{Started: started, Took: took, Status: status, Steps: []live.StepRecord{{
		Name: step, Took: took, Status: status,
		Items: []live.ItemRecord{{Kind: kind, Name: name, Took: took, Status: status}},
	}}})
	return err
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
