// Package cmdutil holds small Cobra helpers shared across the command tree.
package cmdutil

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// suggestionsMinimumDistance is the Levenshtein distance Cobra uses by default
// for "Did you mean this?" suggestions. Cobra only defaults the field to 2
// inside ExecuteC; a dispatch path that never reaches that code (a plugin
// command running with DisableFlagParsing) leaves it at 0, where every
// `distance <= 0` comparison fails and the suggestion block is unreachable.
const suggestionsMinimumDistance = 2

// UnknownSubcommandError renders the message Cobra produces for an unknown
// subcommand — "unknown command %q for %q" plus a "Did you mean this?" block —
// so a rejection raised outside Cobra's own arg validation is indistinguishable
// from the rest of the CLI. It is the single source of truth for that message,
// shared by the core group commands and the plugin dispatch path.
func UnknownSubcommandError(cmd *cobra.Command, name string) error {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "unknown command %q for %q", name, cmd.CommandPath())
	if suggestions := SuggestionsFor(cmd, name); len(suggestions) > 0 {
		b.WriteString("\n\nDid you mean this?\n")
		for _, s := range suggestions {
			_, _ = fmt.Fprintf(&b, "\t%s\n", s)
		}
	}
	return errors.New(b.String())
}

// SuggestionsFor wraps cobra's SuggestionsFor, defaulting the edit distance so
// suggestions work even on a command that never passed through ExecuteC.
func SuggestionsFor(cmd *cobra.Command, name string) []string {
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = suggestionsMinimumDistance
	}
	return cmd.SuggestionsFor(name)
}

// GroupCommandRunE is the RunE for a group command that only namespaces
// subcommands and has no action of its own (config, plugin, or a plugin without
// a default subcommand).
//
// A group command with no RunE is not Runnable, and Cobra returns help (exit 0)
// for a non-runnable command *before* it validates args — so a stray positional
// such as `gol config set-pasword` (a typo) is silently accepted and
// reported as success. Giving the command this RunE makes it runnable:
// a bare invocation still prints help, while a stray positional — which by
// construction names no registered subcommand — is rejected with a non-zero
// exit and an "unknown command" message.
//
// Flags are already parsed out by Cobra before RunE runs, so args here are
// positionals only; an unknown flag is rejected earlier by flag parsing.
func GroupCommandRunE(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return cmd.Help()
	}
	return UnknownSubcommandError(cmd, args[0])
}

// RejectUnknownSubcommand is the Args validator for a group command that is
// also runnable on its own — build, deploy, publish, test, update, validate.
//
// Such a command takes no positionals, so an argument can only be a mistyped
// subcommand. Without this validator Cobra hands it to RunE, which ignores it
// and runs the command's own action: `gol build bogus-sub` ran the full
// build pipeline and reported success, and `--plan` printed a plan for it.
// Cobra validates Args before any pre-run hook, so the rejection
// happens before anything executes.
func RejectUnknownSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	return UnknownSubcommandError(cmd, args[0])
}
