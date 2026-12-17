package cmd

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// A plugin's exit code is the only channel it has for telling a caller *which*
// way it failed. The taskfile-backed plugins translate go-task's collapsed 201
// and 200 into distinct codes precisely so that "a check failed", "no such
// subcommand" and "bad flag" are three observable states — and all of that is
// undone if golem flattens them back to 1 on the way out.
func TestPluginAwareExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{
			name: "an ordinary error is the generic failure",
			err:  errors.New("something went wrong"),
			want: 1,
		},
		{
			name: "a plugin's check-failed code survives",
			err:  &pluginpkg.PluginExitError{PluginName: "repo-health", ExitCode: 1},
			want: 1,
		},
		{
			name: "a plugin's bad-flag code survives rather than collapsing to 1",
			err:  &pluginpkg.PluginExitError{PluginName: "repo-health", ExitCode: 2},
			want: 2,
		},
		{
			name: "a plugin's unknown-subcommand code survives",
			err:  &pluginpkg.PluginExitError{PluginName: "setup-dev", ExitCode: 3},
			want: 3,
		},
		{
			name: "an uncommon plugin code survives untouched",
			err:  &pluginpkg.PluginExitError{PluginName: "report", ExitCode: 42},
			want: 42,
		},
		{
			name: "a wrapped plugin error is still recognised",
			err:  fmt.Errorf("running plugin: %w", &pluginpkg.PluginExitError{PluginName: "x", ExitCode: 3}),
			want: 3,
		},
		{
			// A signalled process reports -1. Passing that to os.Exit is
			// undefined; the generic failure is the honest answer.
			name: "a signalled plugin becomes the generic failure",
			err:  &pluginpkg.PluginExitError{PluginName: "x", ExitCode: -1},
			want: 1,
		},
		{
			// 0 would claim success for something that reached the error path.
			name: "a zero code never claims success",
			err:  &pluginpkg.PluginExitError{PluginName: "x", ExitCode: 0},
			want: 1,
		},
		{
			name: "a plugin command's own exit code is honoured",
			err:  fmt.Errorf("refreshing: %w", &cmdutil.ExitError{Code: cmdutil.ExitPartial, Err: errors.New("partial")}),
			want: 5,
		},
		{
			name: "an exit error without a code never claims success",
			err:  &cmdutil.ExitError{Err: errors.New("no code")},
			want: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pluginAwareExitCode(tc.err); got != tc.want {
				t.Errorf("pluginAwareExitCode(%v) = %d, want %d", tc.err, got, tc.want)
			}
		})
	}
}

// TestPluginAwareExitCodeLeavesCoreErrorsAlone is the guard on the blast
// radius. pluginAwareExitCode sits on the path *every* command takes, not just
// plugin ones, so the risk this change carries is not the plugin codes — it is
// a core command failure silently acquiring a different exit code.
//
// Each case below is an error a core command genuinely produces. Every one
// must still be 1.
func TestPluginAwareExitCodeLeavesCoreErrorsAlone(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "a plain error", err: errors.New("cluster \"x\" is not defined")},
		{name: "a wrapped plain error", err: fmt.Errorf("loading config: %w", errors.New("bad yaml"))},
		{name: "a sentinel error", err: fmt.Errorf("reading file: %w", exec.ErrNotFound)},
		{
			// The discrimination that matters most. *exec.ExitError also has
			// an ExitCode() method, and a core command that shells out to a
			// failing tool returns one. If the type switch were written
			// loosely enough to match it, `gol build` against a container
			// that exited 2 would start exiting 2 as well. It must not: only
			// PluginExitError carries a code golem has promised to relay.
			name: "an exec.ExitError from a core command's subprocess",
			err:  &exec.ExitError{ProcessState: nil},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := pluginAwareExitCode(tc.err); got != 1 {
				t.Errorf("pluginAwareExitCode(%v) = %d, want 1 — core failures must not "+
					"acquire a plugin's exit code", tc.err, got)
			}
		})
	}
}
