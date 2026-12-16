package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

func newSwitchCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "switch <name>",
		Short: "Set active cluster and switch kube context",
		Long: `Set the active cluster in config.yaml and switch the kubectl context to
the cluster's kube-context.`,
		Example: "  " + ident.Command + " switch staging",
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runSwitch(cmd, args[0])
		},
	}
}

// runSwitch moves both halves of "which cluster am I on", or neither. The
// kubectl context is switched first because it is the fallible half: a failure
// then has written nothing, so there is no mismatch to repair. The lock is held
// across both, so concurrent switches cannot cross.
func (a *app) runSwitch(cmd *cobra.Command, name string) error {
	unlock, err := a.lockConfig(cmd)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := a.load(cmd)
	if err != nil {
		return err
	}
	stored, err := f.Find(name)
	if err != nil {
		return err
	}
	cluster, err := f.Cluster(stored)
	if err != nil {
		return err
	}
	if cluster.KubeContext == "" {
		return fmt.Errorf(errNoKubeContext, stored)
	}
	if err := a.kube.UseContext(cmd.Context(), cluster.KubeContext); err != nil {
		return fmt.Errorf("could not switch kube context for cluster %q: %w", stored, err)
	}
	if err := persistActive(f, stored); err != nil {
		say(cmd.ErrOrStderr(), "Warning: kubectl context is now %q but active-cluster could not be updated", cluster.KubeContext)
		return fmt.Errorf("could not persist active-cluster: %w", err)
	}
	s := a.styles()
	say(cmd.OutOrStdout(), "%s", s.OK(fmt.Sprintf(msgActiveSet, config.CanonicalName(stored))))
	say(cmd.OutOrStdout(), "%s", s.OK(fmt.Sprintf(msgSwitched, cluster.KubeContext)))
	return nil
}

func persistActive(f *config.File, name string) error {
	if err := f.SetActive(name); err != nil {
		return err
	}
	return f.Save()
}
