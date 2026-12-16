package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/wizard"
)

// runWizard is bare `gol tools` on a terminal: choose, confirm, install.
func (a *app) runWizard(ctx context.Context) error {
	s, err := a.takeSnapshot(ctx)
	if err != nil {
		return err
	}
	st := a.styles()
	if s.coreErr != nil {
		a.println(a.stderr, st.Warn("note: core's tool report is unavailable; required tools show no verdict: "+s.coreErr.Error()))
	}
	choices := wizard.BuildChoices(s.statuses, s.manifest)
	answers := wizard.NewAnswers(choices)
	form := wizard.NewForm(choices, answers).WithTheme(st.FormTheme()).WithAccessible(a.accessible())
	if err := a.runForm(ctx, form); err != nil {
		a.println(a.stderr, "Cancelled.")
		return ignoreAbort(err)
	}
	plan, err := wizard.SelectionToPlan(s.manifest, answers.All())
	if err != nil {
		return err
	}
	if !answers.Confirmed || len(plan.Packages) == 0 {
		a.println(a.stderr, "Nothing installed.")
		return nil
	}
	return a.installWithProgress(ctx, s, plan)
}

// installWithProgress installs under the TUI progress view, with aqua's output
// in a log file; accessible mode streams plain lines instead.
func (a *app) installWithProgress(ctx context.Context, s snapshot, plan install.Plan) error {
	st := a.styles()
	if a.accessible() {
		engine, err := a.newEngine(s.manifest, s.core, a.stderr, wizard.TextReporter{Out: func(l string) { a.println(a.stderr, l) }, Styles: st})
		if err != nil {
			return err
		}
		res, err := engine.Install(ctx, plan)
		a.printSummary(res, err, "")
		return err
	}
	stateDir, err := install.StateDir(a.env)
	if err != nil {
		return err
	}
	logFile, logPath, err := openInstallLog(install.LogDir(stateDir))
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	engine, err := a.newEngine(s.manifest, s.core, logFile, nil)
	if err != nil {
		return err
	}
	res, err := a.runProgress(ctx, engine, plan, st)
	a.printSummary(res, err, logPath)
	return err
}

// openInstallLog creates install-<timestamp>.log in dir.
func openInstallLog(dir string) (io.WriteCloser, string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", fmt.Errorf("create %s: %w", dir, err)
	}
	path := filepath.Join(dir, "install-"+time.Now().UTC().Format("20060102T150405Z")+".log")
	f, err := os.Create(path)
	if err != nil {
		return nil, "", fmt.Errorf("create install log: %w", err)
	}
	return f, path, nil
}
