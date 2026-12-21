package plugin

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// discoverAllFn is the discovery source for `plugin list`. Unlike
// discoverPluginsFn it also yields the directories that failed, because a
// command whose help text is "List installed plugins" has to account for every
// directory rather than quietly presenting a shorter list than the disk holds.
var discoverAllFn = func() ([]*pluginpkg.DiscoveredPlugin, []pluginpkg.UnloadablePlugin, error) {
	// The workspace lock is applied: a row is the copy that runs here, inside
	// a locked workspace the locked version with its own description,
	// compatibility and path. The active version is a fact of its own.
	return pluginpkg.DiscoverListed(config.PluginDir())
}

// missingCell is what an unloadable directory shows in a column whose value
// could not be read.
const missingCell = "-"

// statusMissing is the row of a plugin gol requires that is not installed.
// Only `plugin list` has it: there is no directory for a status to describe.
const statusMissing pluginpkg.Status = "missing"

const (
	// useList names `plugin list` and `plugin repo list`.
	useList = "list"
	// sourceLocal is the source type of a plugin that records none.
	sourceLocal = "local"
)

func newListCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   useList,
		Short: "List installed plugins",
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runList(cmd, jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runList(cmd *cobra.Command, jsonOutput bool) error {
	plugins, unloadable, err := discoverAllFn()
	if err != nil {
		return fail(cmd.OutOrStdout(), jsonOutput, fmt.Errorf(errFmtDiscovering, err))
	}

	installed := buildPluginRows(cmd.Root(), plugins, unloadable)
	missing := missingRows(installed)
	rows := append(slices.Clone(installed), missing...)
	sortRows(rows)

	c := loadCatalog()
	c.warnBeforeUpgrade(cmd.ErrOrStderr(), rowRepos(c, rows)...)
	if note := pluginpkg.LegacyNote(config.PluginDir()); note != "" {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), note)
	}
	printLockOff(cmd.ErrOrStderr())
	w := cmd.OutOrStdout()
	if jsonOutput {
		for i := range rows {
			rows[i].facts = c.facts(rows[i])
		}
		return printPluginsJSON(w, rows)
	}
	if err := printInstalled(w, installed, rows); err != nil {
		return err
	}
	printNotes(w, installed, c.unofferedNote)
	printReservedWarnings(w, c, installed)
	printMissing(w, missing)
	return nil
}

// printInstalled prints the table and the problems of what is installed. rows
// also holds the missing required plugins, which the table shows as such.
func printInstalled(w io.Writer, installed, rows []pluginRow) error {
	if len(installed) == 0 {
		_, _ = fmt.Fprintln(w, "No plugins installed.")
		return nil
	}
	if err := printPluginsTable(w, rows); err != nil {
		return err
	}
	printPluginProblems(w, installed)
	printNotes(w, installed, func(r pluginRow) string {
		if r.manifest == nil {
			return ""
		}
		// Why the table shows it disabled elsewhere.
		return workspaceOnlyNote(r.name)
	})
	return nil
}

// printNotes prints what note says of each row, skipping the empty ones.
func printNotes(w io.Writer, rows []pluginRow, note func(pluginRow) string) {
	var notes []string
	for _, r := range rows {
		if note := note(r); note != "" {
			notes = append(notes, fmt.Sprintf("  %s: %s", r.name, note))
		}
	}
	if len(notes) > 0 {
		_, _ = fmt.Fprintf(w, "\n%s\n", strings.Join(notes, "\n"))
	}
}

// printReservedWarnings names each installed plugin that holds a reserved name
// from a repo that is not built in.
func printReservedWarnings(w io.Writer, c catalog, rows []pluginRow) {
	for _, r := range rows {
		if warning := c.reservedWarning(r.name, r.manifest); warning != "" {
			_, _ = fmt.Fprintf(w, "\nWarning: %s %s.\n", r.name, warning)
		}
	}
}

// missingRows is one row for each required plugin that has no directory.
func missingRows(installed []pluginRow) []pluginRow {
	var rows []pluginRow
	for _, req := range mandatoryFn() {
		if slices.ContainsFunc(installed, func(r pluginRow) bool { return r.name == req.Name }) {
			continue
		}
		rows = append(rows, pluginRow{
			name: req.Name, command: missingCell, version: missingCell, status: statusMissing,
			desc: missingCell, source: missingCell,
			problem: fmt.Sprintf("required by gol for %s, and not installed", req.Purpose),
		})
	}
	return rows
}

// printMissing says how to get each missing required plugin.
func printMissing(w io.Writer, missing []pluginRow) {
	for _, r := range missing {
		_, _ = fmt.Fprintf(w, "\nPlugin %s is missing: %s. Install it with `gol plugin install %s`.\n",
			r.name, r.problem, r.name)
	}
}

// rowRepos lists the repos the installed rows came from.
func rowRepos(c catalog, rows []pluginRow) []string {
	var repos []string
	for _, r := range rows {
		if r.manifest == nil {
			continue
		}
		if repo := c.currentRepo(r.manifest.Source); repo != "" {
			repos = append(repos, repo)
		}
	}
	return repos
}

func sortRows(rows []pluginRow) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
}

// pluginRow is one directory in the plugin dir and what it actually does.
// Every directory produces a row, loadable or not.
type pluginRow struct {
	name    string
	command string
	version string
	status  pluginpkg.Status
	desc    string
	source  string
	// problem explains a status of invalid or inert, and is empty otherwise.
	problem string
	// manifest is nil for a directory that did not load.
	manifest *pluginpkg.PluginManifest
	path     string
	// unmigrated says why the plugin is still in the old directory.
	unmigrated string
	// facts is filled for --json only.
	facts pluginFacts
}

// buildPluginRows renders every discovered plugin and every unloadable
// directory into rows sorted by name.
func buildPluginRows(
	root *cobra.Command,
	plugins []*pluginpkg.DiscoveredPlugin,
	unloadable []pluginpkg.UnloadablePlugin,
) []pluginRow {
	rows := make([]pluginRow, 0, len(plugins)+len(unloadable))

	for _, p := range plugins {
		status, detail := pluginpkg.ResolveStatus(root, p)
		rows = append(rows, pluginRow{
			name:     p.Manifest.Name,
			command:  cleanLine(pluginCommand(p.Manifest)),
			version:  cleanText(p.Manifest.Version),
			status:   status,
			desc:     cleanText(p.Manifest.ShortDescription),
			source:   cleanText(pluginSource(p.Manifest)),
			problem:  cleanLine(detail),
			manifest: p.Manifest,
			path:     p.Dir,

			unmigrated: p.Unmigrated,
		})
	}

	for _, u := range unloadable {
		rows = append(rows, pluginRow{
			name:    u.Dir,
			command: missingCell,
			version: missingCell,
			status:  pluginpkg.StatusInvalid,
			desc:    missingCell,
			source:  missingCell,
			problem: cleanLine(u.Reason.Error()),
			path:    u.Path,
		})
	}

	sortRows(rows)
	return rows
}

// pluginEntry is used for JSON serialisation of the plugin dir's contents.
type pluginEntry struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	ShortDescription string `json:"shortDescription"`
	Enabled          bool   `json:"enabled"`
	Status           string `json:"status"`
	Problem          string `json:"problem,omitempty"`
	Path             string `json:"path"`
	Source           string `json:"source"`
	SourceType       string `json:"sourceType"`
	Parent           string `json:"parent,omitempty"`
	Command          string `json:"command"`
	pluginFacts
}

func printPluginsJSON(w io.Writer, rows []pluginRow) error {
	entries := make([]pluginEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, r.toEntry())
	}
	return writeJSON(w, entries)
}

// toEntry renders a row for JSON. A directory that did not load has no manifest
// to report, so only the facts that exist are emitted.
func (r pluginRow) toEntry() pluginEntry {
	entry := pluginEntry{
		Name:        r.name,
		Version:     r.version,
		Status:      string(r.status),
		Problem:     r.problem,
		Path:        r.path,
		Command:     r.command,
		pluginFacts: r.facts,
	}
	if r.manifest == nil {
		return entry
	}

	entry.ShortDescription = cleanText(r.manifest.ShortDescription)
	entry.Enabled = r.manifest.IsEnabled()
	entry.Source = cleanText(pluginSource(r.manifest))
	entry.SourceType = cleanLine(pluginSourceType(r.manifest))
	entry.Parent = cleanLine(r.manifest.Parent)
	return entry
}

func printPluginsTable(w io.Writer, rows []pluginRow) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tCOMMAND\tVERSION\tSTATUS\tDESCRIPTION\tSOURCE")

	for _, r := range rows {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			r.name, r.command, r.version, r.status, r.desc, r.source)
	}

	return tw.Flush()
}

// printPluginProblems explains every row that is not usable, naming the plugin
// and the reason. A count on its own would replace one silence with another.
func printPluginProblems(w io.Writer, rows []pluginRow) {
	var bad []pluginRow
	for _, r := range rows {
		if r.problem != "" {
			bad = append(bad, r)
		}
	}
	if len(bad) == 0 {
		return
	}

	_, _ = fmt.Fprintf(w, "\n%s installed but not usable:\n", countPlugins(len(bad)))
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	for _, r := range bad {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.name, r.status, r.problem)
	}
	_ = tw.Flush()
	_, _ = fmt.Fprintln(w, "Run `gol plugin info <name>` for details, or --verbose for the discovery log.")
	_, _ = fmt.Fprintln(w, reinstallHint)
}

// reinstallHint closes the problem report: a plugin whose manifest predates
// the current schema — for example one carried over by the config directory
// migration — becomes usable again only by reinstalling it.
const reinstallHint = "Reinstall a plugin that is not usable with `gol plugin install <name> --force`."

// singleLine collapses a diagnostic onto one line. yaml errors routinely span
// two, and a newline in a cell breaks the table it is printed in — turning the
// report that exists to explain a broken plugin into something harder to read
// than the silence it replaced.
func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// countPlugins renders an agreeing subject for the problem heading.
func countPlugins(n int) string {
	if n == 1 {
		return "1 plugin is"
	}
	return fmt.Sprintf("%d plugins are", n)
}

func pluginCommand(m *pluginpkg.PluginManifest) string {
	if m.Parent != "" {
		return m.Parent + " " + m.Name
	}
	return m.Name
}

func pluginSource(m *pluginpkg.PluginManifest) string {
	if m.Source != nil && m.Source.URL != "" {
		return m.Source.URL
	}
	return "(local)"
}

func pluginSourceType(m *pluginpkg.PluginManifest) string {
	if m.Source != nil && m.Source.Type != "" {
		return m.Source.Type
	}
	return sourceLocal
}
