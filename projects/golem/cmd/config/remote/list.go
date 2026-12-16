package remote

import (
	"fmt"
	"text/tabwriter"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/spf13/cobra"
)

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list [type]",
		Short: "List configured remotes",
		Long: `List remote Helm chart repositories and Docker container registries
stored in config.yaml.

When called without arguments, lists all remotes. Optionally filter by type.

Examples:
  gol config remote list
  gol config remote list helm
  gol config remote list docker`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"helm", "docker"},
		RunE: cmdlog.WrapRunE("config", nil, func(cmd *cobra.Command, args []string) error {
			filter := ""
			if len(args) > 0 {
				filter = args[0]
			}
			if filter != "" && filter != "helm" && filter != "docker" {
				return fmt.Errorf("invalid type %q: must be \"helm\" or \"docker\"", filter)
			}
			return listRemotes(cmd, filter)
		}),
	}
}

func listRemotes(cmd *cobra.Command, filter string) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "TYPE\tNAME\tURL")

	if filter == "" || filter == "helm" {
		if err := printHelmRemotes(w); err != nil {
			return err
		}
	}
	if filter == "" || filter == "docker" {
		if err := printDockerRemotes(w); err != nil {
			return err
		}
	}

	return w.Flush()
}

func printHelmRemotes(w *tabwriter.Writer) error {
	for _, name := range helmRemoteNamesFn() {
		cfg, err := getHelmRemoteFn(name)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(w, "helm\t%s\t%s\n", name, cfg.URL)
	}
	return nil
}

func printDockerRemotes(w *tabwriter.Writer) error {
	for _, name := range dockerRemoteNamesFn() {
		cfg, err := getDockerRemoteFn(name)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(w, "docker\t%s\t%s\n", name, cfg.URL)
	}
	return nil
}
