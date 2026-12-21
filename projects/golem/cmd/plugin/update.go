package plugin

import (
	"errors"
	"fmt"
	"io"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// flagAcceptAssetChange names the flag that accepts a changed release asset.
const flagAcceptAssetChange = "accept-asset-change"

func newUpdateCmd(cliVersion func() string) *cobra.Command {
	var (
		opts       pluginpkg.UpdateOpts
		jsonOutput bool
		hooks      hookFlags
	)
	cmd := &cobra.Command{
		Use:   "update [name]",
		Short: "Update installed plugins",
		Long: "Update one or all installed plugins (git, release, or local) to their latest version.\n\n" +
			"A release asset that differs from the one recorded when it was installed from the same " +
			"release tag and platform — different bytes, or the same release now serving it under " +
			"another asset name — is refused: a published asset should never change. A new release " +
			"tag updates normally. If the change is a legitimate re-release, accept it for one " +
			"plugin with --" + flagAcceptAssetChange + "." + requiredUpdateHelp() + "\n" + hookHelp,
		Args:              nameArgs(cobra.MaximumNArgs(1), actionUpdate, &jsonOutput, runnableName),
		ValidArgsFunction: completePluginNames,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			opts.CLIVersion = cliVersion()
			policy, err := hooks.policy(cmd, jsonOutput)
			if err != nil {
				return fail(cmd.OutOrStdout(), jsonOutput, err)
			}
			opts.Hooks = policy
			switch {
			case len(args) == 0 && opts.AcceptAssetChange:
				return fail(cmd.OutOrStdout(), jsonOutput,
					fmt.Errorf("--%s must name the plugin whose change you accept: "+
						"`gol plugin update <name> --%s`", flagAcceptAssetChange, flagAcceptAssetChange))
			case len(args) == 0 && jsonOutput:
				return updateAllJSON(cmd, opts)
			case len(args) == 0:
				return runUpdateAll(cmd, opts)
			case jsonOutput:
				return updateSingleJSON(cmd, args[0], opts)
			default:
				return runUpdateSingle(cmd, args[0], opts)
			}
		}),
	}
	cmd.Flags().BoolVar(&opts.AcceptAssetChange, flagAcceptAssetChange, false,
		"accept a release asset that changed since it was installed from the same release tag (requires a plugin name)")
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	hooks.register(cmd)
	return cmd
}

// msgFollowsLock is why an update leaves a workspace-only plugin alone.
const msgFollowsLock = "follows its workspace lock"

// refuseWorkspaceOnly refuses to update a plugin `gol plugin sync` took in for
// one workspace only (§8.9): its repo is in no index the user trusts, so what
// it would fetch is for that workspace's lock to choose.
func refuseWorkspaceOnly(name string) error {
	if !pluginpkg.WorkspaceOnly(config.PluginDir(), name) {
		return nil
	}
	return fmt.Errorf("%s is installed for one workspace only and %s: run `gol plugin sync` in that workspace "+
		"to change its version, or `gol plugin enable %s` to make it global", name, msgFollowsLock, name)
}

// skipWorkspaceOnly is the result of an update of all plugins for one that
// follows its workspace lock.
func skipWorkspaceOnly(name string) actionResult {
	return actionResult{
		Name: name, From: installedVersion(name), Status: resultSkipped,
		Message: "skipped (" + msgFollowsLock + "; `gol plugin sync` in its workspace updates it)",
	}
}

func runUpdateSingle(cmd *cobra.Command, name string, opts pluginpkg.UpdateOpts) error {
	if err := refuseWorkspaceOnly(name); err != nil {
		return err
	}
	result, err := pluginpkg.UpdateWithOpts(name, config.PluginDir(), opts)
	if err != nil {
		return exitAs(exitCodeFor(err), err)
	}

	warnNoAsset(cmd.ErrOrStderr(), result)
	printUpdateResult(cmd.OutOrStdout(), result)
	return nil
}

// noAsset reports an update skipped because the release holds no package of
// the plugin.
func noAsset(r *pluginpkg.UpdateResult) bool {
	return r.Skipped && errors.Is(r.Error, pluginpkg.ErrNoAsset)
}

// warnNoAsset warns of such a skip, with what the release does hold.
func warnNoAsset(w io.Writer, r *pluginpkg.UpdateResult) {
	if noAsset(r) {
		_, _ = fmt.Fprintf(w, "warning: %s: %s\n", r.Name, cleanLine(r.Error.Error()))
	}
}

func runUpdateAll(cmd *cobra.Command, opts pluginpkg.UpdateOpts) error {
	plugins, err := pluginpkg.Discover(config.PluginDir())
	if err != nil {
		return fmt.Errorf(errFmtDiscovering, err)
	}

	if len(plugins) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No plugins installed.")
		return nil
	}

	var failed failures
	for _, p := range plugins {
		if pluginpkg.WorkspaceOnly(config.PluginDir(), p.Manifest.Name) {
			skipped := skipWorkspaceOnly(p.Manifest.Name)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "⊘ %s: %s\n", skipped.Name, skipped.Message)
			continue
		}
		result, updateErr := pluginpkg.UpdateWithOpts(p.Manifest.Name, config.PluginDir(), opts)
		if updateErr != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "✗ %s: %s\n", p.Manifest.Name, cleanText(updateErr.Error()))
			failed.add(updateErr)
			continue
		}
		warnNoAsset(cmd.ErrOrStderr(), result)
		printUpdateResult(cmd.OutOrStdout(), result)
	}

	return failed.result()
}

func printUpdateResult(w io.Writer, r *pluginpkg.UpdateResult) {
	mark := "✓"
	if r.Skipped {
		mark = "⊘"
	}
	_, _ = fmt.Fprintf(w, "%s %s: %s\n", mark, r.Name, cleanText(updateMessage(r)))
}

// updateMessage says what an update did to one plugin.
func updateMessage(r *pluginpkg.UpdateResult) string {
	switch {
	case r.Skipped && errors.Is(r.Error, pluginpkg.ErrNotOffered):
		return "skipped (" + r.Error.Error() + ")"
	case noAsset(r):
		return "skipped (" + codeNoAsset + ")"
	case r.Skipped && errors.Is(r.Error, pluginpkg.ErrNoRelease):
		return "skipped (" + pluginpkg.ErrNoRelease.Error() + ")"
	case r.Skipped:
		return "skipped (no updatable source)"
	case r.AssetChanged:
		return fmt.Sprintf("installed v%s → v%s from a changed release asset (%s)%s",
			r.OldVersion, r.NewVersion, assetChangeDetail(r), disabledNote(r))
	case r.UpToDate:
		return fmt.Sprintf("already up-to-date (v%s)%s", r.OldVersion, disabledNote(r))
	default:
		return fmt.Sprintf("updated v%s → v%s%s", r.OldVersion, r.NewVersion, disabledNote(r))
	}
}

// assetChangeDetail prints both digests in full, so they can be compared
// against a checksum obtained out of band, and both URLs when the asset was
// renamed within its release.
func assetChangeDetail(r *pluginpkg.UpdateResult) string {
	detail := "sha256 " + r.PreviousSHA256 + " → " + r.NewSHA256
	if r.PreviousAssetURL != r.NewAssetURL {
		detail += "; asset " + r.PreviousAssetURL + " → " + r.NewAssetURL
	}
	return detail
}

// disabledNote states that an updated plugin is still switched off. An update
// replaces a plugin's code and deliberately does not change the user's decision
// about whether to run it, so the outcome says so rather than leaving the user
// to infer it from a plugin that does not appear.
func disabledNote(r *pluginpkg.UpdateResult) string {
	if !r.Disabled {
		return ""
	}
	return " (still disabled — run `gol plugin enable " + r.Name + "` to switch it on)"
}
