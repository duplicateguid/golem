package cmd

import (
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/updater"
	"github.com/spf13/cobra"
)

var (
	updateLatestPrerelease bool
	updateVersion          string
	updateAllowMajor       bool
)

// Package-level function variables for testability.
var (
	fetchReleaseBodyFn      = updater.FetchReleaseBody
	forceUpdateFn           = updater.ForceUpdate
	forceUpdatePrereleaseFn = updater.ForceUpdatePrerelease
	forceUpdateToVersionFn  = updater.ForceUpdateToVersion
)

// updateCmd triggers an on-demand CLI update check and install.
var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Check for and install CLI updates",
	Long: `Check GitHub for a newer Golem CLI release and, if available, download
and install it. This works regardless of the auto-update config setting.

A major version boundary is never crossed on its own: while you are on 1.x,
neither the background check nor this command will install a 2.x release, even
once 2.x is the latest release on GitHub. Pass --allow-major to move up a major
line, or --version <tag> to install one exact release.

Requires the GitHub CLI (gh) 2.66.0 or later, installed and authenticated.

Every downloaded binary is verified before it is installed: it must carry a
GitHub build-provenance attestation signed by the golem release workflow
(publish_release.yml on refs/heads/main, matched exactly), checked with
` + "`gh attestation verify`" + `. A download that fails verification is never
installed and the existing binary is left untouched. The one exception is a
private repository, where GitHub offers no attestations: when GitHub reports
both that the repository is private and that no attestation exists for the
downloaded bytes, the binary is installed with a warning that its provenance
was not verified. Its reported version is still checked, but while the
repository is private, whoever can replace a release asset can get it installed
and run: the warning and the version check do not stop them.

In a public repository, releases published before verification was introduced
carry no attestation, so this command cannot install them; download one manually
with ` + "`gh release download`" + ` if you genuinely need it.

NOTE — "update" names two unrelated things, and this page documents the first:

  gol update             updates the CLI BINARY on this machine (this command)
  gol update workspace   updates the FILES golem manages in your repository

Running ` + "`gol update`" + ` with no subcommand will never modify your repository,
and ` + "`gol update workspace`" + ` will never modify the CLI binary.`,
	// A stray positional can only be a mistyped subcommand; reject it
	// rather than running the whole command on a typo.
	Args: cmdutil.RejectUnknownSubcommand,
	RunE: func(cmd *cobra.Command, args []string) error {
		var (
			tag string
			err error
		)

		switch {
		case updateLatestPrerelease:
			tag, err = forceUpdatePrereleaseFn(Version, updateAllowMajor)
		case updateVersion != "":
			tag, err = forceUpdateToVersionFn(Version, updateVersion)
		default:
			tag, err = forceUpdateFn(Version, updateAllowMajor)
		}

		switch {
		case err == updater.ErrUpdateApplied:
			printReleaseNotes(tag)
		case err != nil:
			// Returned rather than printed, because the exit status is the only
			// part of this a script can read. A failed release lookup or a
			// refused cross-major upgrade otherwise left `gol update`
			// exiting 0, indistinguishable from a successful no-op.
			return fmt.Errorf("update failed: %w", err)
		default:
			fmt.Println("Already up to date.")
		}
		return nil
	},
}

// printReleaseNotes fetches and prints the GitHub release body for the given tag.
func printReleaseNotes(tag string) {
	body, err := fetchReleaseBodyFn(tag)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "could not fetch release notes: %v\n", err)
		return
	}
	if body != "" {
		_, _ = fmt.Fprintf(os.Stderr, "\nRelease notes for %s:\n%s\n", tag, body)
	}
}

func init() {
	rootCmd.AddCommand(updateCmd)
	updateCmd.Flags().BoolVar(&updateLatestPrerelease, "latest-prerelease", false, "Update to the latest prerelease (must be newer than the latest stable release)")
	updateCmd.Flags().StringVar(&updateVersion, "version", "", "Update to a specific version (e.g. 3.2.0)")
	updateCmd.Flags().BoolVar(&updateAllowMajor, "allow-major", false, "Allow the update to cross a major version boundary (e.g. 1.x to 2.x)")
	updateCmd.MarkFlagsMutuallyExclusive("latest-prerelease", "version")
	// --version already names one exact release, so --allow-major would have
	// nothing to decide. Rejecting the combination is clearer than accepting a
	// flag that silently does nothing.
	updateCmd.MarkFlagsMutuallyExclusive("allow-major", "version")
}
