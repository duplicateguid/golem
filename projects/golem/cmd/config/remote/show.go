package remote

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/spf13/cobra"
)

func newShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <type> <name>",
		Short: "Display details of a specific remote",
		Long: `Print the full remote specification from config.yaml.

The first argument is the type ("helm" or "docker") and the second is the
remote name.

Examples:
  gol config remote show helm my-repo
  gol config remote show docker my-registry`,
		Args: cobra.ExactArgs(2),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			return completeRemoteArgs(args)
		},
		RunE: cmdlog.WrapRunE("config", nil, func(cmd *cobra.Command, args []string) error {
			remoteType, name := args[0], args[1]
			return showRemote(cmd, remoteType, name)
		}),
	}
}

func showRemote(cmd *cobra.Command, remoteType, name string) error {
	w := cmd.OutOrStdout()

	switch remoteType {
	case "helm":
		cfg, err := getHelmRemoteFn(name)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(w, "Remote: %s\n", name)
		_, _ = fmt.Fprintf(w, "  Type:  helm\n")
		_, _ = fmt.Fprintf(w, "  URL:   %s\n", cfg.URL)
	case "docker":
		cfg, err := getDockerRemoteFn(name)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(w, "Remote: %s\n", name)
		_, _ = fmt.Fprintf(w, "  Type:  docker\n")
		_, _ = fmt.Fprintf(w, "  URL:   %s\n", cfg.URL)
	default:
		return fmt.Errorf("invalid type %q: must be \"helm\" or \"docker\"", remoteType)
	}

	return nil
}

// completeRemoteArgs provides shell completion for the show and remove commands.
func completeRemoteArgs(args []string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return []string{"helm", "docker"}, cobra.ShellCompDirectiveNoFileComp
	case 1:
		return namesForType(args[0]), cobra.ShellCompDirectiveNoFileComp
	default:
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

// namesForType returns the configured remote names for the given type.
func namesForType(remoteType string) []string {
	switch remoteType {
	case "helm":
		return helmRemoteNamesFn()
	case "docker":
		return dockerRemoteNamesFn()
	default:
		return nil
	}
}
