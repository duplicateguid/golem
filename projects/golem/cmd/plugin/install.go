package plugin

import (
	"cmp"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func newInstallCmd(cliVersion func() string) *cobra.Command {
	var (
		force      bool
		fromSource string
		branch     string
		checksum   string
	)
	cmd := &cobra.Command{
		Use:   "install <source>",
		Short: "Install a plugin",
		Long: `Install a first-party plugin by name, or a plugin from a local path, GitHub
release, or git repository.

Supported source formats:
  <name>                        First-party plugin by name (prebuilt, from the golem release)
  ./path/to/plugin              Local directory (copies plugin files)
  org/repo                      GitHub release asset (recommended)
  org/repo@v1.2.0               Specific release version
  https://host/repo.git         Full HTTPS URL
  git@host:org/repo.git         SSH URL

First-party plugins (` + strings.Join(pluginpkg.FirstPartyPlugins(), ", ") + `):
  A bare first-party name installs the prebuilt plugin attached to the
  duplicateguid/golem release whose tag is this golem's version, so the plugin
  matches the CLI and needs no Go or task. A build that is not a release
  ("dev", a prerelease) uses the latest release instead and says so. Prebuilt
  plugins are published for linux/amd64; on another platform, build from
  source with --from-source.

  semver, which computes repository versions, has a repository of its own: a
  bare "semver" installs the newest duplicateguid/golem-semver release of major
  ` + strconv.Itoa(pluginpkg.SemverCompatibleMajor) + `, the one this golem is built against, whatever this golem's version is.
  Drafts and prereleases are passed over. While that repository has no such
  release, install it from a checkout or with --from-source:
  gol plugin install <golem-semver checkout>/projects/golem-semver
  gol plugin install semver --from-source duplicateguid/golem-semver

From-source mode (builds from a monorepo's projects/ directory):
  gol plugin install <name> --from-source <org/repo> [--branch <branch>]

Already installed:
  Installing a first-party plugin that is already installed at the version
  this golem would install succeeds without changing anything, so
  ` + "`gol plugin install tools && gol tools install <tool>`" + ` is safe to run
  again. A different installed version is refused with a pointer to
  ` + "`gol plugin update <name>`" + `, and a disabled one with a pointer to
  ` + "`gol plugin enable <name>`" + `. A plugin installed from any other source,
  or from an asset other than the one just verified (another --checksum, or
  changed bytes on the same release), is refused. --force always reinstalls.

Integrity:
  A release asset is checked against the SHA-256 GitHub publishes for it before
  it is extracted or its install hook runs. Pass --checksum to pin the asset to
  a digest you obtained separately; that is the only check that still holds if
  the release itself is compromised. Installs that cannot be verified say so.

Examples:
  gol plugin install tools
  gol plugin install ./projects/golem-setup-dev
  gol plugin install duplicateguid/golem-scan
  gol plugin install duplicateguid/golem-scan@v1.2.0
  gol plugin install duplicateguid/golem-scan --checksum sha256:<hex>
  gol plugin install setup-dev --from-source duplicateguid/golem
  gol plugin install setup-dev --from-source duplicateguid/golem --branch feature/new-plugin`,
		Args: cobra.ExactArgs(1),
		RunE: cmdlog.WrapRunE("plugin", nil, func(cmd *cobra.Command, args []string) error {
			return runInstall(cmd, args[0], installFlags{
				force:      force,
				fromSource: fromSource,
				branch:     branch,
				checksum:   checksum,
				cliVersion: cliVersion(),
			})
		}),
	}
	cmd.Flags().BoolVar(&force, "force", false, "Reinstall over an existing plugin, even one already at the same version")
	cmd.Flags().StringVar(&fromSource, "from-source", "", "Clone git repository and install plugin from projects/ subdirectory")
	cmd.Flags().StringVar(&branch, "branch", "",
		"Git branch or tag to clone when using --from-source (default: the repository's default branch)")
	cmd.Flags().StringVar(&checksum, "checksum", "",
		"Expected SHA-256 of the release asset (bare hex or sha256:<hex>); the install fails if it does not match")
	return cmd
}

// installFlags groups the install command's options so runInstall does not take
// a run of same-typed positional arguments that are easy to transpose.
type installFlags struct {
	force      bool
	fromSource string
	branch     string
	checksum   string
	cliVersion string
}

func runInstall(cmd *cobra.Command, source string, flags installFlags) error {
	opts := pluginpkg.InstallOpts{
		Force:      flags.force,
		FromSource: flags.fromSource,
		Branch:     flags.branch,
		Checksum:   flags.checksum,
		CLIVersion: flags.cliVersion,
	}
	// The plugin dir sits inside the config dir, which must be created with its
	// own permissions rather than as a parent of the plugin's files.
	if err := config.MakeDir(config.ConfigDir()); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	res, err := pluginpkg.InstallDetailed(source, config.PluginDir(), opts)
	if err != nil {
		return err
	}

	printInstallResult(cmd.OutOrStdout(), cmd.ErrOrStderr(), res)
	return nil
}

// printInstallResult reports an install on stdout. A plugin that was already
// installed from another release than the one this golem resolves gets a note
// on stderr pointing at the update that switches it over.
func printInstallResult(stdout, stderr io.Writer, res pluginpkg.InstallResult) {
	m := res.Manifest
	if !res.AlreadyInstalled {
		_, _ = fmt.Fprintf(stdout, "✓ Plugin %q (v%s) installed successfully\n", m.Name, m.Version)
		return
	}

	_, _ = fmt.Fprintf(stdout, "✓ Plugin %q (v%s) already installed\n", m.Name, m.Version)
	if res.InstalledRelease == "" || res.ResolvedRelease == "" || res.InstalledRelease == res.ResolvedRelease {
		return
	}
	publisher := cmp.Or(res.ReleasedBy, "golem")
	_, _ = fmt.Fprintf(stderr,
		"note: plugin %q was installed from %s %s; run `gol plugin update %s` to switch to the plugin shipped with %s %s\n",
		m.Name, publisher, res.InstalledRelease, m.Name, publisher, res.ResolvedRelease)
}
