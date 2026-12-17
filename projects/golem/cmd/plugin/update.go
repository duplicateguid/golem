package plugin

import (
	"fmt"
	"io"
	"strconv"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// flagAcceptAssetChange names the flag that accepts a changed release asset.
const flagAcceptAssetChange = "accept-asset-change"

func newUpdateCmd(cliVersion func() string) *cobra.Command {
	var opts pluginpkg.UpdateOpts
	cmd := &cobra.Command{
		Use:   "update [name]",
		Short: "Update installed plugins",
		Long: "Update one or all installed plugins (git, release, or local) to their latest version.\n\n" +
			"A release asset that differs from the one recorded when it was installed from the same " +
			"release tag and platform — different bytes, or the same release now serving it under " +
			"another asset name — is refused: a published asset should never change. A new release " +
			"tag updates normally. If the change is a legitimate re-release, accept it for one " +
			"plugin with --" + flagAcceptAssetChange + ".\n\n" +
			"A release install of semver follows the newest stable duplicateguid/golem-semver release " +
			"of major " + strconv.Itoa(pluginpkg.SemverCompatibleMajor) + ", the one this golem is built against.",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completePluginNames,
		RunE: cmdlog.WrapRunE("plugin", nil, func(cmd *cobra.Command, args []string) error {
			opts.CLIVersion = cliVersion()
			if len(args) > 0 {
				return runUpdateSingle(cmd, args[0], opts)
			}
			if opts.AcceptAssetChange {
				return fmt.Errorf("--%s must name the plugin whose change you accept: "+
					"`gol plugin update <name> --%s`", flagAcceptAssetChange, flagAcceptAssetChange)
			}
			return runUpdateAll(cmd, opts)
		}),
	}
	cmd.Flags().BoolVar(&opts.AcceptAssetChange, flagAcceptAssetChange, false,
		"accept a release asset that changed since it was installed from the same release tag (requires a plugin name)")
	return cmd
}

func runUpdateSingle(cmd *cobra.Command, name string, opts pluginpkg.UpdateOpts) error {
	result, err := pluginpkg.UpdateWithOpts(name, config.PluginDir(), opts)
	if err != nil {
		return err
	}

	printUpdateResult(cmd.OutOrStdout(), result)
	return nil
}

func runUpdateAll(cmd *cobra.Command, opts pluginpkg.UpdateOpts) error {
	plugins, err := pluginpkg.Discover(config.PluginDir())
	if err != nil {
		return fmt.Errorf("discovering plugins: %w", err)
	}

	if len(plugins) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No plugins installed.")
		return nil
	}

	var hadError bool
	for _, p := range plugins {
		result, updateErr := pluginpkg.UpdateWithOpts(p.Manifest.Name, config.PluginDir(), opts)
		if updateErr != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "✗ %s: %v\n", p.Manifest.Name, updateErr)
			hadError = true
			continue
		}
		printUpdateResult(cmd.OutOrStdout(), result)
	}

	if hadError {
		return fmt.Errorf("one or more plugins failed to update")
	}
	return nil
}

func printUpdateResult(w io.Writer, r *pluginpkg.UpdateResult) {
	switch {
	case r.Skipped:
		_, _ = fmt.Fprintf(w, "⊘ %s: skipped (no updatable source)\n", r.Name)
	case r.AssetChanged:
		_, _ = fmt.Fprintf(w, "✓ %s: installed v%s → v%s from a changed release asset (%s)%s\n",
			r.Name, r.OldVersion, r.NewVersion, assetChangeDetail(r), disabledNote(r))
	case r.UpToDate:
		_, _ = fmt.Fprintf(w, "✓ %s: already up-to-date (v%s)%s\n", r.Name, r.OldVersion, disabledNote(r))
	default:
		_, _ = fmt.Fprintf(w, "✓ %s: updated v%s → v%s%s\n", r.Name, r.OldVersion, r.NewVersion, disabledNote(r))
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
