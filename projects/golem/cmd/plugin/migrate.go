package plugin

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	actionMigrate = "migrate"
	flagReimport  = "reimport"

	// codeLegacyInUse refuses to remove the old plugin directory (§7.7).
	codeLegacyInUse = "legacy-in-use"

	resultLegacyRemoved   = "legacy-removed"
	resultLegacyRemovable = "legacy-removable"
)

// migrateOpts are the flags of `gol plugin migrate`.
type migrateOpts struct {
	removeLegacy, includeFailed, dryRun, json bool
	reimport                                  string
}

// migrateDoc is the --json document of `gol plugin migrate`.
type migrateDoc struct {
	Schema  int                   `json:"schema"`
	Action  string                `json:"action"`
	Results []store.MigrateResult `json:"results"`
	Legacy  *legacyDoc            `json:"legacy,omitempty"`
	Error   *errorDoc             `json:"error,omitempty"`
}

// legacyDoc says what --remove-legacy did with the old directory.
type legacyDoc struct {
	Dir     string   `json:"dir"`
	Status  string   `json:"status"`
	Plugins []string `json:"plugins"`
}

// newMigrateCmd is `gol plugin migrate` (§7.6, §7.7).
func newMigrateCmd() *cobra.Command {
	var opts migrateOpts
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Move installed plugins into the versioned plugin store",
		Long: "Move the plugins of the old flat plugin directory into the versioned plugin store, " +
			"resuming an interrupted migration and adding plugins an older gol changed since as " +
			"inactive versions. A removed plugin stays removed unless --reimport names it. " +
			"The old directory is left as it was; --remove-legacy deletes it once nothing needs it.",
		Args: cobra.NoArgs,
		RunE: pluginRunE(func(cmd *cobra.Command, _ []string) error {
			return runMigrate(cmd, opts)
		}),
	}
	cmd.Flags().BoolVar(&opts.removeLegacy, "remove-legacy", false, "Delete the old plugin directory once every plugin in it is in the store")
	cmd.Flags().BoolVar(&opts.includeFailed, "include-failed", false, "With --remove-legacy, also delete plugins the migration could not move")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Migrate and write nothing; report what --remove-legacy would delete")
	cmd.Flags().StringVar(&opts.reimport, flagReimport, "", "Bring back a removed plugin from the old directory")
	cmd.Flags().BoolVar(&opts.json, jsonFlag, false, jsonFlagUsage)
	cmd.MarkFlagsMutuallyExclusive(flagReimport, "dry-run")
	return cmd
}

func runMigrate(cmd *cobra.Command, opts migrateOpts) error {
	doc := migrateDoc{Schema: jsonSchema, Action: actionMigrate}
	pluginDir := config.PluginDir()
	var err error
	if !opts.dryRun {
		doc.Results, err = migrate(pluginDir, opts.reimport)
	}
	if doc.Results == nil {
		doc.Results = []store.MigrateResult{}
	}
	if err == nil && (opts.removeLegacy || opts.dryRun) {
		doc.Legacy, err = removeLegacy(pluginDir, opts)
	}
	if opts.json {
		if err != nil {
			doc.Error = newErrorDoc(err)
		}
		return emit(cmd.OutOrStdout(), doc, exitAs(exitCodeFor(err), err))
	}
	printMigration(cmd.OutOrStdout(), doc, opts.dryRun)
	return exitAs(exitCodeFor(err), err)
}

// migrate migrates pluginDir, first checking the plugin --reimport names.
func migrate(pluginDir, reimport string) ([]store.MigrateResult, error) {
	if reimport != "" {
		if err := pluginpkg.ValidateInstalledName(pluginDir, reimport); err != nil {
			return nil, err
		}
	}
	return pluginpkg.MigrateLegacy(pluginDir, reimport)
}

// removeLegacy deletes, or with --dry-run checks, the old plugin directory.
func removeLegacy(pluginDir string, opts migrateOpts) (*legacyDoc, error) {
	dir, names, err := pluginpkg.RemoveLegacy(pluginDir, opts.includeFailed, opts.dryRun)
	if errors.Is(err, pluginpkg.ErrLegacyInUse) {
		return nil, withCode(codeLegacyInUse, err)
	}
	if err != nil {
		return nil, err
	}
	if names == nil {
		names = []string{}
	}
	status := resultLegacyRemoved
	if opts.dryRun {
		status = resultLegacyRemovable
	}
	return &legacyDoc{Dir: dir, Status: status, Plugins: names}, nil
}

// printMigration writes what the migration did, one line per plugin.
func printMigration(w io.Writer, doc migrateDoc, dryRun bool) {
	if len(doc.Results) == 0 && !dryRun {
		_, _ = fmt.Fprintln(w, "No plugins to migrate.")
	}
	for _, r := range doc.Results {
		line := fmt.Sprintf("%s v%s: %s", cleanLine(r.Name), cleanLine(r.Version), r.Status)
		if r.Reason != "" {
			line += " (" + cleanLine(r.Reason) + ")"
		}
		_, _ = fmt.Fprintln(w, line)
	}
	if doc.Legacy == nil {
		return
	}
	verb := "Removed"
	if doc.Legacy.Status == resultLegacyRemovable {
		verb = "Would remove"
	}
	_, _ = fmt.Fprintf(w, "%s %s (%d plugins)\n", verb, doc.Legacy.Dir, len(doc.Legacy.Plugins))
}
