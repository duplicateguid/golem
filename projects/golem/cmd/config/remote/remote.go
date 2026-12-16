package remote

import (
	"os/exec"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	iconfig "github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

// Package-level function variables for testability.
var (
	helmRemoteNamesFn    = iconfig.HelmRemoteNames
	dockerRemoteNamesFn  = iconfig.DockerRemoteNames
	getHelmRemoteFn      = iconfig.GetHelmRemote
	getDockerRemoteFn    = iconfig.GetDockerRemote
	addHelmRemoteFn      = iconfig.AddHelmRemote
	addDockerRemoteFn    = iconfig.AddDockerRemote
	removeHelmRemoteFn   = iconfig.RemoveHelmRemote
	removeDockerRemoteFn = iconfig.RemoveDockerRemote
	execCommandFn        = exec.Command
)

// NewRemoteCmd creates and returns the remote command with subcommands.
func NewRemoteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remote",
		Short: "Manage remote Helm and Docker registries",
		Long: `Add, list, show, and remove remote Helm chart repositories and Docker
container registries stored in config.yaml.

Supported sub-commands:

  gol config remote add      — add a remote (interactive wizard)
  gol config remote list     — list configured remotes
  gol config remote show     — display details of a specific remote
  gol config remote remove   — remove a remote from configuration`,
		// remote only namespaces its subcommands (add, list, show, remove) and
		// has no action of its own. Without a RunE, a stray positional makes
		// Cobra print help and exit 0 — reporting success for a typo.
		// GroupCommandRunE keeps bare `gol config remote` printing help while
		// rejecting an unknown subcommand.
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
	}

	cmd.AddCommand(newAddCmd())
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newShowCmd())
	cmd.AddCommand(newRemoveCmd())

	return cmd
}
