package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/kube"
)

func newShowCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "show [name]",
		Short: "Display cluster configuration",
		Long: `Print the cluster specification from config.yaml.

When called with a cluster name, shows that cluster's configuration.
When called without arguments, shows the active cluster's configuration.
S3 access and secret keys are never printed.`,
		Example: "  " + ident.Command + " show\n  " + ident.Command + " show staging",
		Args:    usageArgs(cobra.MaximumNArgs(1)),
		RunE:    a.runShow,
	}
}

func (a *app) runShow(cmd *cobra.Command, args []string) error {
	f, err := a.load(cmd)
	if err != nil {
		return err
	}
	name, err := targetName(args, f)
	if err != nil {
		return err
	}
	cluster, err := f.Cluster(name)
	if err != nil {
		return err
	}
	if cluster.KubeContext == "" {
		return fmt.Errorf(errNoKubeContext, name)
	}
	printCluster(cmd.OutOrStdout(), name, cluster)
	a.warnIfDrifted(cmd, f, name, cluster)
	return nil
}

func printCluster(w io.Writer, name string, c config.Cluster) {
	say(w, "Cluster: %s", name)
	rows := []struct{ label, value string }{
		{"Kube Context:", c.KubeContext},
		{"Registries:", strings.Join(c.Registries, ", ")},
		{"S3 Bucket:", c.S3Bucket},
		{"S3 Region:", c.S3Region},
	}
	for _, r := range rows {
		if r.value != "" {
			say(w, "  %-15s%s", r.label, r.value)
		}
	}
}

// warnIfDrifted warns on stderr when the shown cluster is the active one and
// kubectl is elsewhere. stdout is left alone: existing parsers depend on it.
func (a *app) warnIfDrifted(cmd *cobra.Command, f *config.File, name string, c config.Cluster) {
	if !strings.EqualFold(name, f.Active()) {
		return
	}
	al := kube.Check(cmd.Context(), a.kube, name, c.KubeContext)
	if al.State != kube.Drifted {
		return
	}
	say(cmd.ErrOrStderr(), "Warning: active cluster %q expects kube context %q but kubectl is on %q; %s",
		name, al.ExpectedContext, al.CurrentContext, al.Remedy)
}
