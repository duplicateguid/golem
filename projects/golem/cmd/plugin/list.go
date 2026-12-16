package plugin

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

// discoverAllFn is the discovery source for `plugin list`. Unlike
// discoverPluginsFn it also yields the directories that failed, because a
// command whose help text is "List installed plugins" has to account for every
// directory rather than quietly presenting a shorter list than the disk holds.
var discoverAllFn = func() ([]*pluginpkg.DiscoveredPlugin, []pluginpkg.UnloadablePlugin, error) {
	return pluginpkg.DiscoverAll(config.PluginDir())
}

// missingCell is what an unloadable directory shows in a column whose value
// could not be read.
const missingCell = "-"

func newListCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List installed plugins",
		RunE: cmdlog.WrapRunE("plugin", nil, func(cmd *cobra.Command, args []string) error {
			return runList(cmd, jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSON format")
	return cmd
}

func runList(cmd *cobra.Command, jsonOutput bool) error {
	plugins, unloadable, err := discoverAllFn()
	if err != nil {
		return fmt.Errorf("discovering plugins: %w", err)
	}

	rows := buildPluginRows(cmd.Root(), plugins, unloadable)
	w := cmd.OutOrStdout()

	if len(rows) == 0 {
		if jsonOutput {
			_, _ = fmt.Fprintln(w, "[]")
			return nil
		}
		_, _ = fmt.Fprintln(w, "No plugins installed.")
		return nil
	}

	if jsonOutput {
		return printPluginsJSON(w, rows)
	}
	if err := printPluginsTable(w, rows); err != nil {
		return err
	}
	printPluginProblems(w, rows)
	return nil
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
			command:  pluginCommand(p.Manifest),
			version:  p.Manifest.Version,
			status:   status,
			desc:     p.Manifest.ShortDescription,
			source:   pluginSource(p.Manifest),
			problem:  singleLine(detail),
			manifest: p.Manifest,
			path:     p.Dir,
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
			problem: singleLine(u.Reason.Error()),
			path:    u.Path,
		})
	}

	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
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
}

func printPluginsJSON(w io.Writer, rows []pluginRow) error {
	entries := make([]pluginEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, r.toEntry())
	}

	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling JSON: %w", err)
	}

	_, _ = fmt.Fprintln(w, string(data))
	return nil
}

// toEntry renders a row for JSON. A directory that did not load has no manifest
// to report, so only the facts that exist are emitted.
func (r pluginRow) toEntry() pluginEntry {
	entry := pluginEntry{
		Name:    r.name,
		Version: r.version,
		Status:  string(r.status),
		Problem: r.problem,
		Path:    r.path,
		Command: r.command,
	}
	if r.manifest == nil {
		return entry
	}

	entry.ShortDescription = r.manifest.ShortDescription
	entry.Enabled = r.manifest.IsEnabled()
	entry.Source = pluginSource(r.manifest)
	entry.SourceType = pluginSourceType(r.manifest)
	entry.Parent = r.manifest.Parent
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
	return "local"
}
