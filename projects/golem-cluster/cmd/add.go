package cmd

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/kube"
)

// Flag names, shared with the wizard's errors.
const (
	flagName           = "name"
	flagKubeContext    = "kube-context"
	flagRegistries     = "registries"
	flagSetActive      = "set-active"
	flagNonInteractive = "non-interactive"
)

func newAddCmd(a *app) *cobra.Command {
	var opts addOptions
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a new cluster (interactive wizard, or non-interactive with flags)",
		Long: `Add a new cluster entry to the Golem configuration. A cluster is a name
(the key in config.yaml), the kubectl context to use for it, and an optional
list of container registries that image-pushing commands push to.

Run without flags for an interactive wizard. Any value supplied as a flag skips
its prompt. Without a terminal, in CI or with --non-interactive nothing is
prompted for, and --name and --kube-context are required.`,
		Example: `  ` + ident.Command + ` add
  ` + ident.Command + ` add --name staging --kube-context staging-admin@kubernetes
  ` + ident.Command + ` add --non-interactive --name prod --kube-context prod \
    --registries registry.example.com --set-active`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.setActiveSet = cmd.Flags().Changed(flagSetActive)
			return a.runAdd(cmd, opts)
		},
	}
	cmd.Flags().StringVar(&opts.name, flagName, "", "Cluster name, used as the key in config.yaml")
	cmd.Flags().StringVar(&opts.kubeContext, flagKubeContext, "", "kubectl context to use for the cluster")
	cmd.Flags().StringSliceVar(&opts.registries, flagRegistries, nil, "Container registry hosts, comma-separated (optional)")
	cmd.Flags().BoolVar(&opts.setActive, flagSetActive, false, "Set the cluster as active after adding it")
	cmd.Flags().BoolVar(&opts.nonInteractive, flagNonInteractive, false, "Never prompt; fail if a required value is missing")
	return cmd
}

func (a *app) runAdd(cmd *cobra.Command, opts addOptions) error {
	// An unusable config is reported before anything is asked.
	if _, err := a.load(cmd); err != nil {
		return err
	}
	answers, err := a.collect(cmd.Context(), opts)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	a.printSummary(out, answers)

	// Locked only now: the wizard may stay open for a long time. Held through
	// the kubectl switch so it cannot cross a concurrent `switch`.
	unlock, err := a.lockConfig(cmd)
	if err != nil {
		return err
	}
	defer unlock()
	path, err := a.addCluster(cmd, answers)
	if err != nil {
		return fmt.Errorf("failed to update config: %w", err)
	}
	say(out, "%s", a.styles().OK("Cluster added to "+path))
	if answers.setActive {
		a.activate(cmd.Context(), out, cmd.ErrOrStderr(), answers)
	}
	return nil
}

// addCluster writes the entry, and active-cluster when asked, in one write. The
// file is re-read so edits made while the wizard was open are kept.
func (a *app) addCluster(cmd *cobra.Command, r addOptions) (string, error) {
	f, err := a.load(cmd)
	if err != nil {
		return "", err
	}
	if err := f.Add(r.name, config.Cluster{KubeContext: r.kubeContext, Registries: r.registries}); err != nil {
		return "", err
	}
	if r.setActive {
		if err := f.SetActive(r.name); err != nil {
			return "", err
		}
	}
	return f.Path(), f.Save()
}

// activate switches kubectl to a newly added active cluster. It is best-effort:
// the context may not exist yet, and kubectl need not be installed.
func (a *app) activate(ctx context.Context, out, errOut io.Writer, r addOptions) {
	s := a.styles()
	say(out, "%s", s.OK(fmt.Sprintf(msgActiveSet, r.name)))
	if err := a.kube.UseContext(ctx, r.kubeContext); err != nil {
		say(errOut, "%s", s.Warn(fmt.Sprintf("Warning: could not switch the kubectl context to %s: %v", kube.Arg(r.kubeContext), err)))
		return
	}
	say(out, "%s", s.OK(fmt.Sprintf(msgSwitched, r.kubeContext)))
}
