package plugin

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

const (
	actionRollback   = "rollback"
	resultRolledBack = "rolled-back"

	// codeNoPreviousVersion is a rollback with nothing to go back to (§4.9).
	codeNoPreviousVersion = "no-previous-version"
)

// newRollbackCmd is `gol plugin rollback <name> [--to <version>]` (§4.10).
func newRollbackCmd() *cobra.Command {
	var jsonOutput bool
	var to string
	cmd := &cobra.Command{
		Use:   "rollback <name>",
		Short: "Switch a plugin back to its previous installed version",
		Long: "Switch a plugin back to the version it ran before its last install or update, " +
			"or to another installed version with --to. Nothing is downloaded and no hook runs; " +
			"the version switched away from is kept.",
		Args:              nameArgs(cobra.ExactArgs(1), actionRollback, &jsonOutput, runnableName),
		ValidArgsFunction: completePluginNames,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			r, err := rollback(cmd.ErrOrStderr(), args[0], to)
			if jsonOutput {
				return emitAction(cmd, actionRollback, r, err)
			}
			if err != nil {
				return exitAs(exitCodeFor(err), err)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "✓ %s\n", r.Message)
			return nil
		}),
	}
	cmd.Flags().StringVar(&to, "to", "", "Installed version to switch to (default: the previous version)")
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

// rollback switches name back and describes the result. A note goes to
// stderr when a workspace lock keeps running another version.
func rollback(stderr io.Writer, name, to string) (actionResult, error) {
	r := actionResult{Name: name, From: installedVersion(name), Repo: repoOf(name)}
	res, err := pluginpkg.Rollback(config.PluginDir(), name, to)
	if errors.Is(err, pluginpkg.ErrNoPreviousVersion) {
		err = withCode(codeNoPreviousVersion, err)
	}
	if err != nil {
		return r, err
	}
	r.Status, r.From, r.To = resultRolledBack, cleanLine(res.From), cleanLine(res.To)
	r.Message = fmt.Sprintf("%s is now v%s; v%s is kept", name, r.To, r.From)
	if l, lerr := pluginpkg.Locate(name); lerr == nil && l.Locked && l.Version != res.To {
		_, _ = fmt.Fprintf(stderr, "note: this workspace keeps running %s v%s, which %s locks\n",
			name, l.Version, l.LockFile)
	}
	return r, nil
}
