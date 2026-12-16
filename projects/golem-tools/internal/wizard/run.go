package wizard

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
)

// RunProgress installs plan under the progress view. It is the only code that
// drives a live tea.Program; everything it shows is decided by
// [ProgressModel.Update].
func RunProgress(ctx context.Context, engine *install.Engine, plan install.Plan, styles ui.Styler, opts ...tea.ProgramOption) (install.Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan tea.Msg, EventBuffer)
	engine.Reporter = NewChannelReporter(events)
	go func() {
		res, err := engine.Install(ctx, plan)
		events <- DoneMsg{Result: res, Err: err}
	}()
	final, runErr := tea.NewProgram(NewProgressModel(events, cancel, styles), opts...).Run()
	if pm, ok := final.(ProgressModel); ok {
		if done, res, err := pm.Finished(); done {
			return res, err
		}
	}
	// The display ended before the install did: stop it and wait, so no
	// aqua subprocess outlives the command.
	cancel()
	for msg := range events {
		if d, ok := msg.(DoneMsg); ok {
			return d.Result, errors.Join(runErr, d.Err)
		}
	}
	return install.Result{}, runErr
}
