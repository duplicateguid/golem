package plugin

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func newRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:               "remove <name>",
		Short:             "Remove an installed plugin",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completePluginNames,
		RunE: cmdlog.WrapRunE("plugin", nil, func(cmd *cobra.Command, args []string) error {
			return runRemove(cmd, args[0], yes)
		}),
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip confirmation prompt")
	return cmd
}

func runRemove(cmd *cobra.Command, name string, yes bool) error {
	if !yes {
		confirmed, err := confirmRemoval(cmd, name)
		if err != nil {
			return fmt.Errorf("reading confirmation: %w", err)
		}
		if !confirmed {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Aborted.")
			return nil
		}
	}

	if err := pluginpkg.Remove(name, config.PluginDir()); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ Plugin %q removed\n", name)
	return nil
}

func confirmRemoval(cmd *cobra.Command, name string) (bool, error) {
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Remove plugin %q? [y/N] ", name)

	reader := bufio.NewReader(cmd.InOrStdin())
	answer, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}

	return strings.HasPrefix(strings.TrimSpace(strings.ToLower(answer)), "y"), nil
}
