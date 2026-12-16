package cmd

import (
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/spf13/cobra"
)

// strayArg names no subcommand anywhere in the tree.
const strayArg = "bogus-sub-1006"

// TestEveryGroupCommandRejectsAnUnknownSubcommand is the tree-wide sweep for
// that rule. Every command that has subcommands must reject an argument naming
// none of them, with an "unknown command" error.
//
// Group commands reject it in one of two ways, and the sweep accepts exactly
// those two:
//   - their Args validator rejects it (runnable groups such as build and
//     deploy, via cmdutil.RejectUnknownSubcommand, or their own validator);
//   - their RunE is cmdutil.GroupCommandRunE (help-only groups such as config).
//
// Anything else — no Args and a RunE that ignores its arguments — runs the
// command's own action on a typo and reports success, which is the defect.
// The sweep never calls a command's own RunE, so a regression fails here
// instead of building, deploying or publishing from a unit test.
//
// Groups are discovered by walking the real command tree, so a group command
// added later is covered without editing this test.
func TestEveryGroupCommandRejectsAnUnknownSubcommand(t *testing.T) {
	groups := groupCommands(rootCmd)
	if len(groups) < 10 {
		t.Fatalf("found %d group commands, want at least 10 — the tree walk is broken", len(groups))
	}

	for _, group := range groups {
		t.Run(group.CommandPath(), func(t *testing.T) {
			err := unknownSubcommandError(group)
			if err == nil {
				t.Fatalf("%q accepts %q: a mistyped subcommand runs the command or exits 0; "+
					"set Args: cmdutil.RejectUnknownSubcommand or RunE: cmdutil.GroupCommandRunE",
					group.CommandPath(), strayArg)
			}
			if !strings.Contains(err.Error(), "unknown command") || !strings.Contains(err.Error(), strayArg) {
				t.Errorf("%q rejected %q with %q, want an unknown-command error naming it",
					group.CommandPath(), strayArg, err)
			}
		})
	}
}

// unknownSubcommandError returns how group rejects strayArg, without running
// any action of its own.
func unknownSubcommandError(group *cobra.Command) error {
	if err := group.ValidateArgs([]string{strayArg}); err != nil {
		return err
	}
	if group.RunE != nil && sameFunc(group.RunE, cmdutil.GroupCommandRunE) {
		group.SetOut(io.Discard)
		group.SetErr(io.Discard)
		return cmdutil.GroupCommandRunE(group, []string{strayArg})
	}
	return nil
}

// groupCommands returns every non-root command in the tree that has
// subcommands, depth first.
func groupCommands(root *cobra.Command) []*cobra.Command {
	var groups []*cobra.Command
	for _, sub := range root.Commands() {
		if sub.HasSubCommands() {
			groups = append(groups, sub)
		}
		groups = append(groups, groupCommands(sub)...)
	}
	return groups
}

// sameFunc reports whether two funcs are the same top-level function.
func sameFunc(a, b func(*cobra.Command, []string) error) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}
