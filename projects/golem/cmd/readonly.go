package cmd

import (
	"reflect"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/spf13/cobra"
)

// Command paths (see [commandPath]) shared by the lists that exempt commands
// from the preflight, the auto-update check and writing to disk.
const (
	pathVersion    = "version"
	pathHelp       = "help"
	pathCompletion = "completion"
	pathPreflight  = "preflight"
	pathCIDetect   = "ci detect"
)

// readOnlyCommands lists the command paths that only report, so they must
// create neither the config directory nor config.yaml; a preflight stamp is
// written only into a directory that already exists. An entry covers its
// subtree.
var readOnlyCommands = map[string]bool{
	// Cobra's hidden command behind shell tab completion. Its
	// no-descriptions form is an alias, so it has no entry of its own.
	cobra.ShellCompRequestCmd: true,
	pathVersion:               true,
	pathHelp:                  true,
	pathCompletion:            true,
	pathPreflight:             true,
	pathCIDetect:              true,
	"config remote list":      true,
	"config remote show":      true,
	"deploy profiles":         true,
	"plugin info":             true,
	"plugin list":             true,
	"plugin repo list":        true,
	"plugin search":           true,
}

// previewFlags make a command that otherwise acts only report what it would do.
var previewFlags = []string{ejectcli.FlagPlan, ejectcli.FlagDryRun}

// isReadOnly reports whether cmd, as invoked, only reports.
func isReadOnly(cmd *cobra.Command) bool {
	for _, name := range previewFlags {
		if boolFlagSet(cmd, name) {
			return true
		}
	}
	return isHelpOnlyGroup(cmd) || withinCommands(cmd, readOnlyCommands)
}

// isHelpOnlyGroup reports whether cmd only names subcommands, so that running it
// prints help or rejects an unknown one.
func isHelpOnlyGroup(cmd *cobra.Command) bool {
	return cmd.RunE != nil &&
		reflect.ValueOf(cmd.RunE).Pointer() == reflect.ValueOf(cmdutil.GroupCommandRunE).Pointer()
}

// withinCommands reports whether the path of cmd or of one of its ancestors is
// listed in paths.
func withinCommands(cmd *cobra.Command, paths map[string]bool) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if paths[commandPath(c)] {
			return true
		}
	}
	return false
}

// boolFlagSet reports whether cmd has a flag called name that is turned on.
func boolFlagSet(cmd *cobra.Command, name string) bool {
	flag := cmd.Flags().Lookup(name)
	return flag != nil && flag.Value.String() == "true"
}
