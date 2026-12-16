package deploy

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"

	"github.com/spf13/cobra"
)

// profilesListFn enumerates a cluster's profiles. Package-level for testability.
var profilesListFn = chartprofile.List

// newProfilesCmd creates the `gol deploy profiles` group.
func newProfilesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profiles",
		Short: "Inspect the override profiles defined for a cluster",
		Long: `Inspect the Helm override profiles defined for a cluster under
chart-overrides/<cluster>/.

Subcommands:

  gol deploy profiles list    — list profiles and the charts each one touches`,
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
	}
	cmd.AddCommand(newProfilesListCmd())
	return cmd
}

func newProfilesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the override profiles for a cluster and the charts each one touches",
		Long: `List every override profile defined for a cluster — each directory under
chart-overrides/<cluster>/ — with the number and names of the charts it carries
an override file for. The "default" profile is always applied first on every
deploy and is listed first; every other profile is a delta layered on top of it
with --profile.

The --cluster flag (inherited from deploy) selects the cluster, defaulting to
active-cluster from config. A cluster that is not defined in config.yaml is an
error, exactly as it is for a deploy. Nothing is contacted: this only reads the
override tree in the current directory.

Examples:
  gol deploy profiles list
  gol deploy profiles list --cluster dev`,
		Args: cobra.NoArgs,
		RunE: cmdlog.WrapRunE("deploy", nil, func(cmd *cobra.Command, _ []string) error {
			repoRoot, err := osGetwd()
			if err != nil {
				return fmt.Errorf(errGetWd, err)
			}
			return listProfiles(cmd.OutOrStdout(), repoRoot, Cluster())
		}),
	}
}

// listProfiles renders the profiles defined for clusterName beneath repoRoot.
func listProfiles(w io.Writer, repoRoot, clusterName string) error {
	profiles, err := profilesListFn(repoRoot, clusterName)
	if err != nil {
		return err
	}

	treeDir := chartprofile.RootDir + "/" + clusterName + "/"
	if len(profiles) == 0 {
		_, _ = fmt.Fprintf(w, "No override profiles for cluster %q — %s does not exist or has no profile directories.\n",
			clusterName, treeDir)
		return nil
	}

	_, _ = fmt.Fprintf(w, "Override profiles for cluster %q (%s):\n\n", clusterName, treeDir)
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	for _, p := range profiles {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", p.Name, chartCount(len(p.Charts)), profileDetail(p))
	}
	return tw.Flush()
}

// chartCount renders "1 chart" / "N charts".
func chartCount(n int) string {
	if n == 1 {
		return "1 chart"
	}
	return fmt.Sprintf("%d charts", n)
}

// profileDetail renders the chart names a profile touches and marks the
// default layer as always applied.
func profileDetail(p chartprofile.Profile) string {
	detail := ""
	if len(p.Charts) > 0 {
		detail = "(" + strings.Join(p.Charts, ", ") + ")"
	}
	if p.IsDefault() {
		detail = strings.TrimSpace(detail + " [always applied]")
	}
	return detail
}
