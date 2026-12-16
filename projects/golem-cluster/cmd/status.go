package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/kube"
)

// stateNoActiveCluster is reported in place of an alignment state when neither
// a name nor an active cluster is available to check.
const stateNoActiveCluster = "no-active-cluster"

// statusReport is the stable --json schema of `cluster status`.
type statusReport struct {
	Cluster         string `json:"cluster"`
	ExpectedContext string `json:"expected_context"`
	CurrentContext  string `json:"current_context"`
	State           string `json:"state"`
	Aligned         bool   `json:"aligned"`
	Remedy          string `json:"remedy"`
	Error           string `json:"error"`
}

func newStatusCmd(a *app) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status [name]",
		Short: "Report whether active-cluster and the kubectl context agree",
		Long: `Compare the kube-context configured for a cluster with the kubectl
current-context (honouring KUBECONFIG). When called without arguments, the
active cluster is checked.

States and exit codes:
  aligned           exit 0: current-context is the cluster's kube-context
  not-applicable    exit 0: the cluster has no kube-context to compare
  drifted           exit 1: current-context is a different context
  unknown           exit 1: current-context could not be determined
  no-active-cluster exit 1: no name given and no active cluster is set

With --json the report is written to stdout even when the exit code is
non-zero.`,
		Example: "  " + ident.Command + " status\n  " + ident.Command + " status staging --json",
		Args:    usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runStatus(cmd, args, jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output the status as JSON")
	return cmd
}

func (a *app) runStatus(cmd *cobra.Command, args []string, jsonOut bool) error {
	f, err := a.load(cmd)
	if err != nil {
		return err
	}
	report, failure := a.buildStatus(cmd.Context(), f, args)
	if err := writeStatus(cmd.OutOrStdout(), report, jsonOut); err != nil {
		return err
	}
	return failure
}

// buildStatus resolves the report and the error, if any, that must make the
// command exit non-zero.
func (a *app) buildStatus(ctx context.Context, f *config.File, args []string) (statusReport, error) {
	name, err := targetName(args, f)
	if err != nil {
		return statusReport{State: stateNoActiveCluster, Error: err.Error()}, err
	}
	cluster, err := f.Cluster(name)
	if err != nil {
		return statusReport{Cluster: name, State: kube.Unknown.String(), Error: err.Error()}, err
	}
	al := kube.Check(ctx, a.kube, name, cluster.KubeContext)
	report := statusReport{
		Cluster:         al.Cluster,
		ExpectedContext: al.ExpectedContext,
		CurrentContext:  al.CurrentContext,
		State:           al.State.String(),
		Aligned:         al.State == kube.Aligned,
		Remedy:          al.Remedy,
	}
	return report, statusFailure(al)
}

// statusFailure fails closed on every state that is not affirmatively safe.
func statusFailure(al kube.Alignment) error {
	switch al.State {
	case kube.Aligned, kube.NotApplicable:
		return nil
	case kube.Drifted:
		return fmt.Errorf("kubectl context %q does not match cluster %q (expected %q): %s",
			al.CurrentContext, al.Cluster, al.ExpectedContext, al.Remedy)
	case kube.Unknown:
		return fmt.Errorf("could not determine the kubectl current-context for cluster %q (expected %q): %w",
			al.Cluster, al.ExpectedContext, al.Cause)
	default:
		return errors.New("unrecognised alignment state for cluster " + al.Cluster)
	}
}

func writeStatus(w io.Writer, r statusReport, jsonOut bool) error {
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			return fmt.Errorf("writing cluster status JSON: %w", err)
		}
		return nil
	}
	say(w, "Cluster:          %s", r.Cluster)
	say(w, "Expected context: %s", r.ExpectedContext)
	say(w, "Current context:  %s", r.CurrentContext)
	say(w, "State:            %s", r.State)
	if r.Remedy != "" {
		say(w, "Remedy:           %s", r.Remedy)
	}
	return nil
}
