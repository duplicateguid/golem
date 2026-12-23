package cmd

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/spf13/cobra"
)

// containerDirFlag is the flag of every command that reads container images.
const containerDirFlag = "container-dir"

// skipLayoutCommands are the commands, with their subtrees, that do not depend
// on the repository's layout and so must work when its layout file is broken.
// Every other command is refused there.
var skipLayoutCommands = map[string]bool{
	pathVersion:    true,
	pathHelp:       true,
	pathCompletion: true,
	pathPreflight:  true,
	"config":       true,
	"plugin":       true,
}

// applyLayout checks the layout file of the repository in the working directory
// and makes its images directory the default of every --container-dir flag. The
// other directories are read where they are used (layout.For); this one is a flag
// default, and a parent command such as `gol build` reads its subcommand's flag.
func applyLayout(cmd *cobra.Command) error {
	if withinCommands(cmd, skipLayoutCommands) || skipPreflightExactCommands[commandPath(cmd)] {
		return nil
	}
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	dirs, err := layout.Check(root)
	if err != nil {
		return err
	}
	if dirs.Images == layout.DefaultImages {
		return nil
	}
	return defaultContainerDir(cmd.Root(), "./"+dirs.Images)
}

// defaultContainerDir sets every --container-dir flag below cmd that the user
// did not pass.
func defaultContainerDir(cmd *cobra.Command, dir string) error {
	if f := cmd.Flags().Lookup(containerDirFlag); f != nil && !f.Changed {
		if err := f.Value.Set(dir); err != nil {
			return fmt.Errorf("setting --%s: %w", containerDirFlag, err)
		}
	}
	for _, sub := range cmd.Commands() {
		if err := defaultContainerDir(sub, dir); err != nil {
			return err
		}
	}
	return nil
}
