package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"udit.ca/golem/internal/cmdutil"
	"udit.ca/golem/internal/config"
	pluginpkg "udit.ca/golem/internal/plugin"
	"udit.ca/golem/internal/plugin/index"
)

// The `plugin repo` commands (plugin spec §4.1-§4.4) edit the user layer of
// the plugin index and refresh the cache.

const (
	seedPath = "(built in)"

	cacheNone = "none" // a repo that was never fetched or tried

	refreshOK      = "ok"
	refreshError   = "error"
	refreshSkipped = "skipped"

	layerWarning = "warning" // a layer that is in use, but not all of it

	// managerIndexName is what a failed fetch of the manager index is called
	// beside the repos that failed.
	managerIndexName = "the plugin manager's index"

	// managerPluginName is the plugin that ships the index of golem's plugins.
	managerPluginName = "plugin-manager"

	flagNoRefresh = "no-refresh"
	flagIfStale   = "if-stale"
)

// refreshFn refreshes repos, and refreshManagerFn fetches the plugin manager's
// index. Seams: they reach the network.
var (
	refreshFn        = index.Refresh
	refreshManagerFn = index.RefreshManager
)

var (
	errRefreshFailed = errors.New("some repos could not be refreshed")
	errNotAdded      = errors.New("is not a repo you added")
	errBuiltIn       = errors.New("is built in and cannot be removed")
)

type repoCacheDoc struct {
	Status    string `json:"status"`
	FetchedAt string `json:"fetchedAt,omitempty"`
	Stale     bool   `json:"stale"`
	Error     string `json:"error"`
}

type repoDoc struct {
	Repo      string       `json:"repo"`
	Layer     string       `json:"layer"`
	Builtin   bool         `json:"builtin"`
	Removable bool         `json:"removable"`
	Track     string       `json:"track"`
	Hooks     string       `json:"hooks"`
	Plugins   []string     `json:"plugins"`
	Cache     repoCacheDoc `json:"cache"`
}

type repoAddDoc struct {
	Schema         int       `json:"schema"`
	Repo           repoDoc   `json:"repo"`
	AlreadyPresent bool      `json:"alreadyPresent"`
	Error          *errorDoc `json:"error,omitempty"`
}

type repoRemoveDoc struct {
	Schema          int      `json:"schema"`
	Removed         string   `json:"removed"`
	InstalledFromIt []string `json:"installedFromIt"`
}

type layerDoc struct {
	Layer  string `json:"layer"`
	Path   string `json:"path"`
	Serial *int   `json:"serial,omitempty"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

type repoListDoc struct {
	Schema int        `json:"schema"`
	Layers []layerDoc `json:"layers"`
	Repos  []repoDoc  `json:"repos"`
}

type refreshRow struct {
	Repo      string `json:"repo"`
	Status    string `json:"status"`
	FetchedAt string `json:"fetchedAt,omitempty"`
	Plugins   int    `json:"plugins"`
	Error     string `json:"error"`
}

// managerIndexDoc is the outcome of fetching the plugin manager's index. It is
// skipped when repos are named, or there is no built-in source to fetch from.
type managerIndexDoc struct {
	Status  string `json:"status"`
	Serial  *int   `json:"serial,omitempty"`
	Updated bool   `json:"updated"`
	Error   string `json:"error"`
}

type refreshDoc struct {
	Schema       int             `json:"schema"`
	Results      []refreshRow    `json:"results"`
	ManagerIndex managerIndexDoc `json:"managerIndex"`
	Error        *errorDoc       `json:"error,omitempty"`
}

func newRepoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "repo",
		Short: "Manage the repos plugins are offered from",
		Long: "Add, remove, list and refresh the repos the plugin index offers plugins from.\n\n" +
			"Built-in repos cannot be removed. Added repos are kept in " + index.UserFileName +
			" in the config directory.",
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
	}
	cmd.AddCommand(newRepoAddCmd(), newRepoRemoveCmd(), newRepoListCmd(), newRepoRefreshCmd(), newRepoHooksCmd())
	return cmd
}

func newRepoAddCmd() *cobra.Command {
	var noRefresh, jsonOutput bool
	cmd := &cobra.Command{
		Use:   "add <owner/name>",
		Short: "Add a repo to the plugin index",
		Long: "Add a repo to the plugin index and fetch what it offers.\n\n" +
			"A repo you add is not trusted: it is on the own track, and its plugins run\n" +
			"with your permissions. Add only repos you trust.",
		Args: cobra.ExactArgs(1),
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runRepoAdd(cmd, args[0], !noRefresh, jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&noRefresh, flagNoRefresh, false, "Add the repo without fetching what it offers")
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runRepoAdd(cmd *cobra.Command, repo string, refresh, jsonOutput bool) error {
	w := cmd.OutOrStdout()
	c, added, err := addRepo(repo)
	if err != nil {
		return fail(w, jsonOutput, err)
	}
	var failed error
	if added && refresh {
		for _, r := range refreshFn(commandContext(cmd), c.ix, c.cache, []string{repo}, false) {
			if r.Err != nil {
				failed = withCode(codeRefreshFailed, fmt.Errorf("added %s, but could not refresh it: %s",
					r.Repo, index.CleanLine(r.Err.Error())))
			}
		}
	}
	entry, _ := c.ix.Repo(repo)
	doc := repoAddDoc{Schema: jsonSchema, Repo: c.repoDocOf(entry, c.pluginsByRepo()), AlreadyPresent: !added}
	code := exitAs(cmdutil.ExitPartial, failed)
	if jsonOutput {
		if failed != nil {
			doc.Error = newErrorDoc(failed)
		}
		return emit(w, doc, code)
	}
	if !added {
		_, _ = fmt.Fprintf(w, "✓ %s is already in the plugin index\n", entry.Repo)
		return nil
	}
	_, _ = fmt.Fprintf(w, "✓ Added %s; it offers: %s\n", entry.Repo, cell(strings.Join(doc.Repo.Plugins, ", ")))
	return code
}

// commandContext is the context cmd runs under, which only an executed
// command has.
func commandContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

// addRepo writes repo into the user layer unless it is built in or listed
// there already, and returns the catalog as it then is.
func addRepo(repo string) (catalog, bool, error) {
	if err := index.ValidateRepoName(repo); err != nil {
		return catalog{}, false, withCode(codeInvalidRepo, err)
	}
	c := loadCatalog()
	if c.builtin(repo) {
		return c, false, nil
	}
	if err := config.MakeDir(config.ConfigDir()); err != nil {
		return catalog{}, false, fmt.Errorf(errFmtCreateConfigDir, err)
	}
	added, err := index.AddUserRepo(config.ConfigDir(), repo)
	if err != nil {
		return catalog{}, false, err
	}
	return loadCatalog(), added, nil
}

// pluginsByRepo lists, by repo, the plugin names each one offers.
func (c catalog) pluginsByRepo() map[string][]string {
	byRepo := map[string][]string{}
	for _, name := range c.offeredNames() {
		for _, e := range c.ix.Offering(name, c.cache.Offers) {
			byRepo[e.Repo] = append(byRepo[e.Repo], cleanLine(name))
		}
	}
	return byRepo
}

// repoDocOf describes one index entry and its cache.
func (c catalog) repoDocOf(e index.RepoEntry, plugins map[string][]string) repoDoc {
	doc := repoDoc{
		Repo: e.Repo, Layer: string(e.Layer), Builtin: e.Trusted,
		Removable: !e.Trusted && e.Layer == index.LayerUser,
		Track:     string(e.Track), Hooks: c.consent(e.Repo),
		Plugins: append([]string{}, plugins[e.Repo]...),
		Cache:   repoCacheDoc{Status: cacheNone, Stale: true},
	}
	cr, ok := c.cache.Repo(e.Repo)
	if !ok {
		return doc
	}
	doc.Cache = repoCacheDoc{
		Status: cr.Status, FetchedAt: cr.FetchedAt, Stale: cr.Stale(nowFn()), Error: cleanLine(cr.Error),
	}
	return doc
}

func newRepoRemoveCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "remove <owner/name>",
		Short: "Remove a repo you added from the plugin index",
		Long: "Remove a repo you added from the plugin index, with its cache.\n\n" +
			"Plugins installed from it stay installed and keep updating from it.",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeAddedRepos,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runRepoRemove(cmd, args[0], jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runRepoRemove(cmd *cobra.Command, repo string, jsonOutput bool) error {
	w := cmd.OutOrStdout()
	doc, err := removeRepo(repo)
	if err != nil {
		return fail(w, jsonOutput, err)
	}
	if jsonOutput {
		return writeJSON(w, doc)
	}
	_, _ = fmt.Fprintf(w, "✓ Removed %s from the plugin index\n", doc.Removed)
	if len(doc.InstalledFromIt) > 0 {
		_, _ = fmt.Fprintf(w, "These stay installed and keep updating from it: %s\n",
			strings.Join(doc.InstalledFromIt, ", "))
	}
	return nil
}

func removeRepo(repo string) (repoRemoveDoc, error) {
	doc := repoRemoveDoc{Schema: jsonSchema, Removed: repo, InstalledFromIt: []string{}}
	if err := index.ValidateRepoName(repo); err != nil {
		return doc, withCode(codeInvalidRepo, err)
	}
	c := loadCatalog()
	if e, ok := c.ix.Repo(repo); ok {
		if e.Trusted {
			return doc, withCode(codeBuiltinRepo, fmt.Errorf("%s %w", e.Repo, errBuiltIn))
		}
		doc.Removed = e.Repo
	}
	installed, err := c.installedByName()
	if err != nil {
		return doc, err
	}
	removed, err := index.RemoveUserRepo(config.ConfigDir(), repo)
	if err != nil {
		return doc, err
	}
	if !removed {
		return doc, withCode(codeUnknownRepo, fmt.Errorf("%s %w", repo, errNotAdded))
	}
	for name, p := range installed {
		if strings.EqualFold(p.repo, repo) {
			doc.InstalledFromIt = append(doc.InstalledFromIt, name)
		}
	}
	slices.Sort(doc.InstalledFromIt)
	return doc, errors.Join(c.cache.Remove(repo), pluginpkg.ForgetRepoHooks(repo))
}

// completeAddedRepos completes the repos that can be removed.
func completeAddedRepos(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	var repos []string
	for _, e := range loadCatalog().ix.Repos() {
		if !e.Trusted {
			repos = append(repos, e.Repo)
		}
	}
	return repos, cobra.ShellCompDirectiveNoFileComp
}

// completeRepos completes every indexed repo.
func completeRepos(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
	return loadCatalog().cachedRepos(), cobra.ShellCompDirectiveNoFileComp
}

func newRepoListCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   useList,
		Short: "List the repos of the plugin index",
		Args:  cobra.NoArgs,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runRepoList(cmd, jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runRepoList(cmd *cobra.Command, jsonOutput bool) error {
	c := loadCatalog()
	layers := layerDocs(config.ConfigDir(), pluginpkg.ManagerIndexPath(), c)
	plugins := c.pluginsByRepo()
	repos := []repoDoc{}
	for _, e := range c.ix.Repos() {
		repos = append(repos, c.repoDocOf(e, plugins))
	}
	c.warnBeforeUpgrade(cmd.ErrOrStderr(), c.cachedRepos()...)
	if jsonOutput {
		return writeJSON(cmd.OutOrStdout(), repoListDoc{Schema: jsonSchema, Layers: layers, Repos: repos})
	}
	return printRepos(cmd.OutOrStdout(), layers, repos)
}

// layerDocs reports each layer of the index. managerPath is the file the
// plugin manager ships, "" when there is none; the manager layer is listed
// only when there is one.
func layerDocs(configDir, managerPath string, c catalog) []layerDoc {
	layers := []layerDoc{{Layer: string(index.LayerSeed), Path: seedPath, Status: refreshOK}}
	manager := layerDoc{Layer: string(index.LayerManager), Path: managerPath, Serial: c.ix.ManagerSerial,
		Status: refreshOK}
	user := layerDoc{Layer: string(index.LayerUser), Path: filepath.Join(configDir, index.UserFileName),
		Status: refreshOK}
	for _, e := range c.layerErrs {
		if e.Layer == index.LayerManager {
			manager.report(e)
			continue
		}
		user.report(e)
	}
	if manager.Path != "" {
		layers = append(layers, manager)
	}
	return append(layers, user)
}

// report records e on its layer. A broken file is named over a warning.
func (d *layerDoc) report(e index.LayerError) {
	msg := cleanLine(e.Err.Error())
	if !e.Warning {
		d.Path, d.Status, d.Error = e.Path, refreshError, msg
		return
	}
	if d.Status == refreshOK {
		d.Status, d.Error = layerWarning, msg
	}
}

func printRepos(w io.Writer, layers []layerDoc, repos []repoDoc) error {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(tw, "REPO\tLAYER\tTRACK\tPLUGINS\tHOOKS\tREFRESHED")
	for _, r := range repos {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Repo, r.Layer, r.Track,
			cell(strings.Join(r.Plugins, ", ")), r.Hooks, refreshed(r.Cache))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, l := range layers {
		if l.Error != "" {
			_, _ = fmt.Fprintf(w, "\nplugin index %s layer %s: %s\n", l.Layer, l.Path, l.Error)
		}
	}
	return nil
}

// refreshed is the REFRESHED cell of a repo.
func refreshed(c repoCacheDoc) string {
	when := "never"
	if at, err := time.Parse(time.RFC3339, c.FetchedAt); err == nil {
		when = at.UTC().Format("2006-01-02 15:04Z")
	}
	switch {
	case c.Status == index.StatusError:
		return when + " (last refresh failed)"
	case c.Stale && c.FetchedAt != "":
		return when + " (stale)"
	default:
		return when
	}
}

func newRepoRefreshCmd() *cobra.Command {
	var ifStale, jsonOutput bool
	cmd := &cobra.Command{
		Use:   "refresh [owner/name...]",
		Short: "Fetch what the indexed repos offer",
		Long: "Fetch what the named repos, or every indexed repo, offer. Refreshing every repo\n" +
			"also fetches a newer copy of the plugin manager's index, when the installed\n" +
			"plugin manager came from a built-in repo.\n\n" +
			"Exits 5 when some repos were refreshed and some failed, and 1 when all failed.",
		ValidArgsFunction: completeRepos,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runRepoRefresh(cmd, args, ifStale, jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&ifStale, flagIfStale, false, "Refresh only the repos whose cache is stale")
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runRepoRefresh(cmd *cobra.Command, repos []string, ifStale, jsonOutput bool) error {
	c := loadCatalog()
	// Before the repos: with --if-stale it goes by how old its source's entry
	// is, which refreshing that repo would change.
	manager := index.ManagerResult{Skipped: true, Serial: c.ix.ManagerSerial}
	if len(repos) == 0 {
		manager = refreshManagerFn(commandContext(cmd), c.ix, c.cache, ifStale)
	}
	if manager.Updated {
		c = loadCatalog() // the newer index may list repos the old one did not
	}
	results := refreshFn(commandContext(cmd), c.ix, c.cache, repos, ifStale)
	doc := refreshDoc{Schema: jsonSchema, Results: []refreshRow{}, ManagerIndex: managerDocOf(manager)}
	for _, r := range results {
		doc.Results = append(doc.Results, c.refreshRowOf(r))
	}
	err := refreshFailure(doc.Results, doc.ManagerIndex)
	stderr := cmd.ErrOrStderr()
	pluginpkg.WarnBeforeUpgrade(stderr, c.cache, failedRepos(doc.Results)...)
	noGH := ghMissing(results, manager)
	if noGH {
		_, _ = fmt.Fprintln(stderr, index.ErrGHMissing)
	}
	if jsonOutput {
		if err != nil {
			doc.Error = newErrorDoc(err)
		}
		return emit(cmd.OutOrStdout(), doc, err)
	}
	printRefresh(cmd.OutOrStdout(), doc.Results, noGH)
	printManagerRefresh(cmd.OutOrStdout(), doc.ManagerIndex, noGH)
	return err
}

// fetchAfterInstall fetches what the stale repos of the index offer once the
// plugin manager is installed: its index lists golem's other plugins, which
// would show without a version or description until the first refresh. The
// plugin is installed either way, so a repo that cannot be fetched is a note.
func fetchAfterInstall(cmd *cobra.Command, stdout io.Writer, name string) {
	if name != managerPluginName {
		return
	}
	c := loadCatalog()
	results := refreshFn(commandContext(cmd), c.ix, c.cache, nil, true)
	var fetched []refreshRow
	for _, r := range results {
		if !r.Skipped && r.Err == nil {
			fetched = append(fetched, c.refreshRowOf(r))
		}
	}
	printRefresh(stdout, fetched, false)

	stderr := cmd.ErrOrStderr()
	if ghMissing(results, index.ManagerResult{}) {
		_, _ = fmt.Fprintf(stderr, "note: the plugin list was not fetched: %v\n", index.ErrGHMissing)
		return
	}
	for _, r := range results {
		if r.Err != nil {
			_, _ = fmt.Fprintf(stderr, "note: could not fetch the plugins of %s: %s; run `gol plugin repo refresh`\n",
				cleanLine(r.Repo), index.CleanLine(r.Err.Error()))
		}
	}
}

func ghMissing(results []index.RefreshResult, manager index.ManagerResult) bool {
	return errors.Is(manager.Err, index.ErrGHMissing) ||
		slices.ContainsFunc(results, func(r index.RefreshResult) bool {
			return errors.Is(r.Err, index.ErrGHMissing)
		})
}

func managerDocOf(r index.ManagerResult) managerIndexDoc {
	doc := managerIndexDoc{Status: refreshOK, Serial: r.Serial, Updated: r.Updated}
	switch {
	case r.Err != nil:
		doc.Status, doc.Error = refreshError, index.CleanLine(r.Err.Error())
	case r.Skipped:
		doc.Status = refreshSkipped
	}
	return doc
}

// printManagerRefresh says how the fetch of the manager index went, when one
// was tried. A missing gh has been said already.
func printManagerRefresh(w io.Writer, m managerIndexDoc, noGH bool) {
	switch {
	case m.Status == refreshOK && m.Updated:
		_, _ = fmt.Fprintf(w, "✓ %s: updated\n", managerIndexName)
	case m.Status == refreshOK:
		_, _ = fmt.Fprintf(w, "✓ %s: already up to date\n", managerIndexName)
	case m.Status == refreshError && !noGH:
		_, _ = fmt.Fprintf(w, "✗ %s: %s\n", managerIndexName, m.Error)
	}
}

func (c catalog) refreshRowOf(r index.RefreshResult) refreshRow {
	row := refreshRow{Repo: cleanLine(r.Repo), Status: refreshOK}
	switch {
	case r.Err != nil:
		row.Status, row.Error = refreshError, index.CleanLine(r.Err.Error())
	case r.Skipped:
		row.Status = refreshSkipped
	}
	if cr, ok := c.cache.Repo(r.Repo); ok {
		row.FetchedAt, row.Plugins = cr.FetchedAt, len(cr.Plugins)
	}
	return row
}

func failedRepos(rows []refreshRow) []string {
	var failed []string
	for _, r := range rows {
		if r.Status == refreshError {
			failed = append(failed, r.Repo)
		}
	}
	return failed
}

// refreshFailure is the failure of a refresh (§3.5): exit 5 when some sources
// (the repos, and the manager index when it was fetched) failed and some did
// not, 1 when all did.
func refreshFailure(rows []refreshRow, manager managerIndexDoc) error {
	failed, sources := failedRepos(rows), len(rows)
	if manager.Status != refreshSkipped {
		sources++
	}
	if manager.Status == refreshError {
		failed = append(failed, managerIndexName)
	}
	if len(failed) == 0 {
		return nil
	}
	err := withCode(codeRefreshFailed, fmt.Errorf("%w: %s", errRefreshFailed, strings.Join(failed, ", ")))
	if len(failed) == sources {
		return err
	}
	return exitAs(cmdutil.ExitPartial, err)
}

// printRefresh prints one line per repo. A missing gh is said once, not for
// every repo.
func printRefresh(w io.Writer, rows []refreshRow, noGH bool) {
	for _, r := range rows {
		switch {
		case r.Status == refreshSkipped:
			_, _ = fmt.Fprintf(w, "⊘ %s: already up to date\n", r.Repo)
		case r.Status == refreshOK:
			_, _ = fmt.Fprintf(w, "✓ %s: %d plugins\n", r.Repo, r.Plugins)
		case !noGH:
			_, _ = fmt.Fprintf(w, "✗ %s: %s\n", r.Repo, r.Error)
		}
	}
}
