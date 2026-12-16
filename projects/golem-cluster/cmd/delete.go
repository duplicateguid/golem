package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/kube"
)

func newDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Remove a cluster from config",
		Long: `Remove a cluster entry from config.yaml. The cluster's kubectl context is
left in the kubeconfig.`,
		Example: "  " + ident.Command + " delete staging",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runDelete(cmd, args[0])
		},
	}
}

func (a *app) runDelete(cmd *cobra.Command, name string) error {
	unlock, err := a.lockConfig(cmd)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := a.load(cmd)
	if err != nil {
		return err
	}
	removed, kubeContext, err := f.Delete(name)
	if err != nil {
		return err
	}
	if err := f.Save(); err != nil {
		return err
	}
	out, s := cmd.OutOrStdout(), a.styles()
	say(out, "%s", s.OK(fmt.Sprintf("Removed %q from %s", removed, f.Path())))
	if kubeContext != "" {
		say(out, "%s", s.Muted(fmt.Sprintf("Kube context %q was left in your kubeconfig; to remove it: kubectl config delete-context %s",
			kubeContext, kube.Arg(kubeContext))))
	}
	return nil
}
