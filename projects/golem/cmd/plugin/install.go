package plugin

import (
	"cmp"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"udit.ca/golem/internal/config"
	pluginpkg "udit.ca/golem/internal/plugin"
)

func newInstallCmd(cliVersion func() string) *cobra.Command {
	var (
		force      bool
		fromSource string
		branch     string
		checksum   string
		repo       string
		jsonOutput bool
		hooks      hookFlags
	)
	cmd := &cobra.Command{
		Use:   "install <source>",
		Short: "Install a plugin",
		Long: `Install a plugin by name through the plugin index, or a plugin from a local path, GitHub
release, or git repository.

Supported source formats:
  <name>                        Plugin by name, from the repo the plugin index names
  <name>@<range>                The newest release of that plugin in a version range (^1.2, ~1.4, 1.x)
  org/repo:<name>               Plugin by name, from that repo (as --repo org/repo)
  ./path/to/plugin             Local directory (copies plugin files)
  org/repo                      GitHub release asset (recommended)
  org/repo@v1.2.0               Specific release version
  https://host/repo.git         Full HTTPS URL
  git@host:org/repo.git         SSH URL

A local directory is one written as a path: it starts with ./, ../, / or ~
(on Windows also .\ or a drive letter). org/repo is always a repo, even where
a folder of that name exists.

Plugins by name:
  A bare name is looked up in the plugin index: golem's built-in repos, then
  the repos added with gol plugin repo add. A repo on the core track follows
  the gol release. Its built-in names, as the index lists them:
  ` + corePluginsMarker + `.
  Such a name installs the prebuilt plugin attached to the release whose tag
  is this golem's version, so the plugin matches the CLI and needs no Go or task. A
  build that is not a release ("dev", a prerelease) uses the latest release
  instead and says so. Prebuilt plugins are published for linux/amd64; on
  another platform, build from source with --from-source.
  Installing the plugin manager also fetches the list of plugins the indexed
  repos offer, as gol plugin repo refresh --if-stale does.
  --repo or the org/repo:<name> form installs a name from that repo, whether
  or not the index lists it.

` + requiredPluginsHelp() + `
From-source mode (builds from a monorepo's projects/ directory):
  gol plugin install <name> --from-source <org/repo> [--branch <branch>]

Already installed:
  Installing a plugin by name that is already installed at the version the
  index resolves succeeds without changing anything, so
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
` + hookHelp + `
Examples:
  gol plugin install tools
  gol plugin install semver@^1.2
  gol plugin install ./projects/golem-plugin-manager
  gol plugin install duplicateguid/golem-scan
  gol plugin install duplicateguid/golem-scan@v1.2.0
  gol plugin install duplicateguid/golem-scan --checksum sha256:<hex>
  gol plugin install report --from-source duplicateguid/golem-plugins
  gol plugin install report --from-source duplicateguid/golem-plugins --branch feature/new-plugin`,
		Args: nameArgs(cobra.ExactArgs(1), actionInstall, &jsonOutput, func(source string) error {
			return pluginpkg.ValidateSource(source, pluginpkg.InstallOpts{FromSource: fromSource, Repo: repo})
		}),
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			policy, err := hooks.policy(cmd, jsonOutput)
			if err != nil {
				return fail(cmd.OutOrStdout(), jsonOutput, err)
			}
			return runInstall(cmd, args[0], installFlags{
				hooks:      policy,
				force:      force,
				fromSource: fromSource,
				branch:     branch,
				checksum:   checksum,
				repo:       repo,
				jsonOutput: jsonOutput,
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
	cmd.Flags().StringVar(&repo, "repo", "",
		"Repo (owner/name) to install the named plugin from, instead of the one the plugin index names")
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	hooks.register(cmd)
	nameCorePlugins(cmd)
	return cmd
}

// installFlags groups the install command's options so runInstall does not take
// a run of same-typed positional arguments that are easy to transpose.
type installFlags struct {
	force      bool
	fromSource string
	branch     string
	checksum   string
	repo       string
	jsonOutput bool
	cliVersion string
	hooks      pluginpkg.HookPolicy
}

func runInstall(cmd *cobra.Command, source string, flags installFlags) error {
	opts := pluginpkg.InstallOpts{
		Force:      flags.force,
		FromSource: flags.fromSource,
		Branch:     flags.branch,
		Checksum:   flags.checksum,
		CLIVersion: flags.cliVersion,
		Repo:       flags.repo,
		Hooks:      flags.hooks,
	}
	if flags.jsonOutput {
		return installJSON(cmd, source, opts)
	}
	res, err := install(source, opts)
	if err != nil {
		return exitAs(exitCodeFor(err), err)
	}

	printInstallResult(cmd.OutOrStdout(), cmd.ErrOrStderr(), res)
	fetchAfterInstall(cmd, cmd.OutOrStdout(), res.Manifest.Name)
	return nil
}

func install(source string, opts pluginpkg.InstallOpts) (pluginpkg.InstallResult, error) {
	// The plugin dir sits inside the config dir, which must be created with its
	// own permissions rather than as a parent of the plugin's files.
	if err := config.MakeDir(config.ConfigDir()); err != nil {
		return pluginpkg.InstallResult{}, fmt.Errorf(errFmtCreateConfigDir, err)
	}
	return pluginpkg.InstallDetailed(source, config.PluginDir(), opts)
}

// printInstallResult reports an install on stdout. A plugin that was already
// installed from another release than the one this golem resolves gets a note
// on stderr pointing at the update that switches it over.
func printInstallResult(stdout, stderr io.Writer, res pluginpkg.InstallResult) {
	// Every one of these is a manifest's or a release listing's text.
	name, version := cleanLine(res.Manifest.Name), cleanLine(res.Manifest.Version)
	if !res.AlreadyInstalled {
		_, _ = fmt.Fprintf(stdout, "✓ Plugin %q (v%s) installed successfully\n", name, version)
		return
	}

	_, _ = fmt.Fprintf(stdout, "✓ Plugin %q (v%s) already installed\n", name, version)
	installed, resolved := cleanLine(res.InstalledRelease), cleanLine(res.ResolvedRelease)
	if installed == "" || resolved == "" || installed == resolved {
		return
	}
	publisher := cmp.Or(cleanLine(res.ReleasedBy), "golem")
	_, _ = fmt.Fprintf(stderr,
		"note: plugin %q was installed from %s %s; run `gol plugin update %s` to switch to the plugin shipped with %s %s\n",
		name, publisher, installed, name, publisher, resolved)
}
