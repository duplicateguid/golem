package plugin

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"

	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// `plugin search` reads the index and the cache only (plugin spec §4.6).

type searchCache struct {
	OldestFetchedAt string   `json:"oldestFetchedAt,omitempty"`
	Stale           bool     `json:"stale"`
	FailedRepos     []string `json:"failedRepos"`
}

type searchResult struct {
	Name              string   `json:"name"`
	Repo              string   `json:"repo"`
	Layer             string   `json:"layer"`
	Builtin           bool     `json:"builtin"`
	Described         bool     `json:"described"`
	ShortDescription  string   `json:"shortDescription"`
	LatestVersion     string   `json:"latestVersion"`
	ReleaseTag        string   `json:"releaseTag"`
	Platforms         []string `json:"platforms"`
	PlatformSupported bool     `json:"platformSupported"`
	GolemVersion      string   `json:"golemVersion"`
	Compatibility     string   `json:"compatibility"`
	Installed         bool     `json:"installed"`
	InstalledVersion  string   `json:"installedVersion"`
	UpdateAvailable   bool     `json:"updateAvailable"`
	ShadowedBy        string   `json:"shadowedBy"`
}

type searchDoc struct {
	Schema  int            `json:"schema"`
	Query   string         `json:"query"`
	Cache   searchCache    `json:"cache"`
	Results []searchResult `json:"results"`
}

func newSearchCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search the plugins the indexed repos offer",
		Long: "Search the plugins the indexed repos offer, by name and description.\n\n" +
			"Only the cache is read; `gol plugin repo refresh` brings it up to date.",
		Args: cobra.MaximumNArgs(1),
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runSearch(cmd, strings.Join(args, ""), jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runSearch(cmd *cobra.Command, query string, jsonOutput bool) error {
	c := loadCatalog()
	installed, err := c.installedByName()
	if err != nil {
		return fail(cmd.OutOrStdout(), jsonOutput, err)
	}
	results := matching(c.offered(installed), query)
	c.warnBeforeUpgrade(cmd.ErrOrStderr(), c.cachedRepos()...)
	if jsonOutput {
		return writeJSON(cmd.OutOrStdout(), searchDoc{
			Schema: jsonSchema, Query: query, Cache: c.cacheSummary(), Results: results,
		})
	}
	return c.printSearch(cmd.OutOrStdout(), cmd.ErrOrStderr(), results)
}

// offeredNames lists every name some repo may offer, sorted.
func (c catalog) offeredNames() []string {
	names := map[string]bool{}
	for _, e := range c.ix.Repos() {
		for _, n := range e.Provides {
			names[n] = true
		}
		cached, _ := c.cache.Offers(e.Repo)
		for _, n := range cached {
			names[n] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// offered is one row per (repo, plugin), by name and then layer precedence.
func (c catalog) offered(installed map[string]installedPlugin) []searchResult {
	results := []searchResult{}
	for _, name := range c.offeredNames() {
		winner, _ := c.ix.Shadowed(name, c.cache.Offers)
		have, isInstalled := installed[name]
		for _, e := range c.ix.Offering(name, c.cache.Offers) {
			r := c.searchRow(name, e)
			if winner != "" && winner != e.Repo {
				r.ShadowedBy = winner
			}
			// A copy with no recorded repo counts against the winning one.
			if isInstalled && (strings.EqualFold(have.repo, e.Repo) || have.repo == "" && winner == e.Repo) {
				r.Installed, r.InstalledVersion = true, cleanLine(have.version)
				r.UpdateAvailable = have.repo != "" && c.outdated(name, e.Repo, have)
			}
			results = append(results, r)
		}
	}
	return results
}

// searchRow describes plugin name as repo e offers it.
func (c catalog) searchRow(name string, e index.RepoEntry) searchResult {
	r := searchResult{
		Name: cleanLine(name), Repo: e.Repo, Layer: string(e.Layer), Builtin: e.Trusted,
		Platforms: []string{}, PlatformSupported: true, Compatibility: compatUnknown,
	}
	cr, ok := c.cache.Repo(e.Repo)
	if !ok {
		return r
	}
	r.Described = cr.Described
	if i := slices.IndexFunc(cr.Plugins, func(p index.CachedPlugin) bool { return p.Name == name }); i >= 0 {
		r.ShortDescription = cleanLine(cr.Plugins[i].ShortDescription)
	}
	rel, ok := pluginpkg.AvailableRelease(cr, name)
	if !ok {
		return r
	}
	r.LatestVersion, r.ReleaseTag = cleanLine(rel.Version), cleanLine(rel.Tag)
	r.GolemVersion = cleanLine(rel.GolemVersion)
	r.Platforms = platformsOf(rel)
	r.PlatformSupported = len(r.Platforms) == 0 || slices.Contains(r.Platforms, pluginpkg.CurrentPlatform())
	return r
}

func platformsOf(rel index.CachedRelease) []string {
	platforms := []string{}
	for p := range rel.Assets {
		platforms = append(platforms, cleanLine(p))
	}
	slices.Sort(platforms)
	return platforms
}

// outdated reports whether repo's cache holds a later release than the
// installed copy of name.
func (c catalog) outdated(name, repo string, have installedPlugin) bool {
	cr, ok := c.cache.Repo(repo)
	if !ok {
		return false
	}
	rel, ok := pluginpkg.AvailableRelease(cr, name)
	return ok && pluginpkg.Outdated(cr.Track, have.version, have.source, rel)
}

// matching keeps the results whose name or description holds query, in any
// casing.
func matching(results []searchResult, query string) []searchResult {
	q := strings.ToLower(query)
	return slices.DeleteFunc(results, func(r searchResult) bool {
		return !strings.Contains(strings.ToLower(r.Name), q) &&
			!strings.Contains(strings.ToLower(r.ShortDescription), q)
	})
}

// cacheSummary says how current the data behind a search is.
func (c catalog) cacheSummary() searchCache {
	summary := searchCache{FailedRepos: []string{}}
	for _, e := range c.ix.Repos() {
		cr, _ := c.cache.Repo(e.Repo)
		summary.Stale = summary.Stale || cr.Stale(nowFn())
		if cr == nil {
			continue
		}
		if cr.Status == index.StatusError {
			summary.FailedRepos = append(summary.FailedRepos, e.Repo)
		}
		if cr.FetchedAt != "" && (summary.OldestFetchedAt == "" || cr.FetchedAt < summary.OldestFetchedAt) {
			summary.OldestFetchedAt = cr.FetchedAt
		}
	}
	return summary
}

func (c catalog) printSearch(w, stderr io.Writer, results []searchResult) error {
	if len(results) == 0 {
		_, _ = fmt.Fprintln(w, "No plugins found.")
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
		_, _ = fmt.Fprintln(tw, "NAME\tREPO\tLATEST\tINSTALLED\tDESCRIPTION")
		for _, r := range results {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Repo,
				cell(r.LatestVersion), cell(r.InstalledVersion), cell(r.ShortDescription))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if c.cacheSummary().Stale {
		_, _ = fmt.Fprintln(stderr, "note: the plugin cache is stale; run `gol plugin repo refresh`")
	}
	return nil
}

// cell is value in a table, or a dash when there is none.
func cell(value string) string {
	if value == "" {
		return missingCell
	}
	return value
}
