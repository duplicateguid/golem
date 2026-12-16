package remote

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/spf13/cobra"
)

func newRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <type> <name>",
		Short: "Remove a remote from configuration",
		Long: `Remove a remote Helm chart repository or Docker container registry from
config.yaml.

For Helm remotes, the command also runs 'helm repo remove' to unregister the
repository from the local Helm client (non-fatal if it fails).

Examples:
  gol config remote remove helm my-repo
  gol config remote remove docker my-registry`,
		Args: cobra.ExactArgs(2),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			return completeRemoteArgs(args)
		},
		RunE: cmdlog.WrapRunE("config", nil, func(cmd *cobra.Command, args []string) error {
			remoteType, name := args[0], args[1]
			return removeRemote(cmd, remoteType, name)
		}),
	}
}

func removeRemote(cmd *cobra.Command, remoteType, name string) error {
	switch remoteType {
	case "helm":
		if err := removeHelmRemoteFn(name); err != nil {
			return err
		}
		runHelmRepoRemove(cmd, name)
	case "docker":
		if err := removeDockerRemoteFn(name); err != nil {
			return err
		}
	default:
		return fmt.Errorf("invalid type %q: must be \"helm\" or \"docker\"", remoteType)
	}

	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s remote %q removed\n",
		styleSuccess.Render("✓"), remoteType, name)
	return nil
}

func runHelmRepoRemove(cmd *cobra.Command, name string) {
	helmCmd := execCommandFn("helm", "repo", "remove", name)
	if out, err := helmCmd.CombinedOutput(); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s helm repo remove failed: %s\n",
			styleMuted.Render("note:"), helmFailure(out, err))
	}
}
