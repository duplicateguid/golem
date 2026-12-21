package plugin

import (
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// Facts about a plugin that the manifest alone does not hold: the index, the
// cache and the requirements. Nothing here reaches the network.

const (
	healthOK           = "ok"
	healthBroken       = "broken"
	healthInert        = "inert"
	healthIncompatible = "incompatible"
	// healthUnmigrated is a plugin still read from the old directory.
	healthUnmigrated = "unmigrated"
	// healthReserved is a plugin that holds a reserved name from a repo that
	// is not built in (§1.9 point 10). It is a warning only.
	healthReserved = "reserved-name"
	// healthUnoffered is a working copy of a plugin a built-in repo dropped
	// and no repo offers (§1.9 point 11).
	healthUnoffered = "unoffered"

	fmtReservedWarning = "takes a reserved name from %s; reinstall from the built-in repo or keep with `--repo`"
	healthDetailJoin   = "; "
	fmtUnoffered       = "no longer offered by %s; the installed copy keeps working"

	compatOK      = pluginpkg.CompatCompatible
	compatNot     = pluginpkg.CompatIncompatible
	compatUnknown = pluginpkg.CompatUnknown

	lockUnlocked   = "unlocked"
	describeStatic = "static"

	hookConsentTrusted = "trusted"
	hookConsentAsk     = "ask"
)

// mandatoryFn is the set of plugins gol requires. A seam for tests.
var mandatoryFn = pluginpkg.MandatoryPlugins

// nowFn is the clock staleness is judged by.
var nowFn = time.Now

// catalog is the plugin index and its cache.
type catalog struct {
	ix        *index.Index
	cache     *index.Cache
	layerErrs []index.LayerError
}

func loadCatalog() catalog {
	ix, c, errs := pluginpkg.LoadIndexWithErrors()
	return catalog{ix: ix, cache: c, layerErrs: errs}
}

// builtin reports whether repo is built into gol or its plugin manager.
func (c catalog) builtin(repo string) bool { return repo != "" && c.ix.Trusted(repo) }

// consent is what gol does before running a hook of repo's plugins: the
// stored answer for a repo that is not built in, if there is one.
func (c catalog) consent(repo string) string {
	if c.builtin(repo) {
		return hookConsentTrusted
	}
	if stored := pluginpkg.RepoHooks(repo); stored != "" {
		return stored
	}
	return hookConsentAsk
}

// currentRepo is today's name of the repo recorded in source, "" for a
// plugin that was not installed from a release.
func (c catalog) currentRepo(source *pluginpkg.SourceInfo) string {
	repo, _ := c.ix.CurrentRepo(pluginpkg.SourceRepo(source))
	return repo
}

// releaseOf returns the repo an update of name would follow and the cached
// release it would choose.
func (c catalog) releaseOf(name, recorded string) (*index.CachedRepo, index.CachedRelease, bool) {
	entry, err := c.ix.Resolve(name, index.ResolveOpts{Recorded: recorded, Offers: c.cache.Offers})
	if err != nil {
		return nil, index.CachedRelease{}, false
	}
	cr, ok := c.cache.Repo(entry.Repo)
	if !ok {
		return nil, index.CachedRelease{}, false
	}
	rel, ok := pluginpkg.AvailableRelease(cr, name)
	return cr, rel, ok
}

type availableDoc struct {
	Version    string `json:"version"`
	ReleaseTag string `json:"releaseTag"`
	FetchedAt  string `json:"fetchedAt"`
	Stale      bool   `json:"stale"`
}

type compatibilityDoc struct {
	Status       string `json:"status"`
	GolemVersion string `json:"golemVersion"`
	Running      string `json:"running"`
}

type lockDoc struct {
	Status    string `json:"status"`
	Workspace string `json:"workspace"`
	Version   string `json:"version"`
}

// pluginFacts are the keys §4.7 adds to a `plugin list` entry.
type pluginFacts struct {
	Repo              string           `json:"repo"`
	Builtin           bool             `json:"builtin"`
	Required          bool             `json:"required"`
	RequiredBy        string           `json:"requiredBy"`
	RequiredRange     string           `json:"requiredRange"`
	Health            string           `json:"health"`
	HealthDetail      string           `json:"healthDetail"`
	Prebuilt          bool             `json:"prebuilt"`
	ActiveVersion     string           `json:"activeVersion"`
	PreviousVersion   string           `json:"previousVersion"`
	InstalledVersions []string         `json:"installedVersions"`
	Available         *availableDoc    `json:"available"`
	UpdateAvailable   bool             `json:"updateAvailable"`
	Compatibility     compatibilityDoc `json:"compatibility"`
	Lock              lockDoc          `json:"lock"`
	Describe          string           `json:"describe"`
	// Described is true when the plugin described itself (describe is ok); a
	// plugin that opted in and did not, works from its manifest alone (§9.9).
	Described bool `json:"described"`
}

// facts describes the plugin of one row.
func (c catalog) facts(r pluginRow) pluginFacts {
	f := pluginFacts{
		Health: healthOK, InstalledVersions: []string{},
		Compatibility: compatibilityDoc{Status: compatUnknown, Running: index.CLIVersion},
		Lock:          lockDoc{Status: lockUnlocked},
		Describe:      describeStatic,
	}
	if req, ok := pluginpkg.FindRequirement(r.name); ok && req.Mandatory {
		f.Required, f.RequiredBy, f.RequiredRange = true, req.Purpose, req.Range
	}
	if m := r.manifest; m != nil {
		f.Repo = c.currentRepo(m.Source)
		f.Builtin = c.builtin(f.Repo)
		f.Prebuilt = m.Prebuilt
		f.ActiveVersion, f.InstalledVersions = m.Version, []string{m.Version}
		active := setStoredVersions(&f, r.name)
		f.Compatibility = compatibilityOf(m)
		c.setAvailable(&f, m, active)
	}
	f.Lock = lockDocOf(r.name)
	f.Health, f.HealthDetail = healthOf(r, f.Compatibility)
	if r.unmigrated != "" && f.Health == healthOK {
		f.Health, f.HealthDetail = healthUnmigrated, cleanLine("not moved into the plugin store: "+r.unmigrated)
	}
	addHealthFinding(&f, healthReserved, c.reservedWarning(r.name, r.manifest))
	addHealthFinding(&f, healthUnoffered, c.unofferedNote(r))
	return f
}

// reservedWarning is the warning for a plugin that holds a reserved name from
// a repo that is not built in, "" for any other. It only reports: nothing is
// removed or disabled (§1.9 point 10).
func (c catalog) reservedWarning(name string, m *pluginpkg.PluginManifest) string {
	if m == nil || !c.ix.Reserved(name) {
		return ""
	}
	repo := c.currentRepo(m.Source)
	if repo == "" || c.ix.Trusted(repo) {
		return ""
	}
	return cleanLine(fmt.Sprintf(fmtReservedWarning, repo))
}

// addHealthFinding records detail, when there is one, in f: as the health of an
// otherwise healthy plugin, else after the problem already found.
func addHealthFinding(f *pluginFacts, health, detail string) {
	switch {
	case detail == "":
	case f.Health == healthOK:
		f.Health, f.HealthDetail = health, detail
	default:
		f.HealthDetail += healthDetailJoin + detail
	}
}

// unofferedNote is the note on a loadable plugin its repo no longer offers, ""
// for any other (see [pluginpkg.Unoffered]). Where the reserved-name warning
// applies, only that one is shown.
func (c catalog) unofferedNote(r pluginRow) string {
	m := r.manifest
	if m == nil || c.reservedWarning(r.name, m) != "" ||
		!pluginpkg.Unoffered(c.ix, c.cache.Offers, r.name, m.Source) {
		return ""
	}
	return cleanLine(fmt.Sprintf(fmtUnoffered, c.currentRepo(m.Source)))
}

// workspaceOnlyNote says that name was taken in by `gol plugin sync` for one
// workspace only (§8.9), "" for any other plugin. Outside that workspace such a
// plugin shows as plain disabled, which would not say why it is not running.
func workspaceOnlyNote(name string) string {
	if !pluginpkg.WorkspaceOnly(config.PluginDir(), name) {
		return ""
	}
	return fmt.Sprintf("installed for one workspace only; `gol plugin enable %s` makes it global", name)
}

// describeStatusOf is the describe status the store recorded, static for one
// it does not know (§4.7, §9.2).
func describeStatusOf(status string) string {
	switch status {
	case pluginpkg.DescribeStatusOK, pluginpkg.DescribeStatusFailed:
		return status
	default:
		return describeStatic
	}
}

// describedLine is the human `info` line on whether version of name described
// itself, "" for a plugin that never opted in to describe.
func describedLine(m *pluginpkg.PluginManifest) string {
	if !m.Describe {
		return ""
	}
	versions, _ := pluginpkg.InstalledVersions(config.PluginDir(), m.Name)
	for _, v := range versions {
		if v.Version == m.Version && describeStatusOf(v.Describe) == pluginpkg.DescribeStatusOK {
			return "yes"
		}
	}
	return "no (it works from its manifest alone)"
}

// setStoredVersions records the versions of name the plugin store holds and
// the previous one (§4.7); a plugin outside the store keeps the one it has. It
// returns the store's active version, nil when the store holds none.
func setStoredVersions(f *pluginFacts, name string) *pluginpkg.VersionInfo {
	versions, previous := pluginpkg.InstalledVersions(config.PluginDir(), name)
	if len(versions) == 0 {
		return nil
	}
	var active *pluginpkg.VersionInfo
	running := f.ActiveVersion // the row's version, the copy that runs here
	f.InstalledVersions = make([]string, 0, len(versions))
	for i, v := range versions {
		f.InstalledVersions = append(f.InstalledVersions, cleanLine(v.Version))
		if v.Version == running {
			f.Describe = describeStatusOf(v.Describe)
			f.Described = f.Describe == pluginpkg.DescribeStatusOK
		}
		if v.Active {
			// activeVersion is the store's active version; a lock may make
			// the copy that runs here (the row's version) another one.
			f.ActiveVersion = cleanLine(v.Version)
			active = &versions[i]
		}
	}
	f.PreviousVersion = cleanLine(previous)
	return active
}

// setAvailable records what the cache knows of the plugin's next release, and
// whether it is newer than the active version: an update replaces the active
// version, whichever copy a workspace lock makes run here. A plugin outside
// the store has only the copy that runs.
func (c catalog) setAvailable(f *pluginFacts, m *pluginpkg.PluginManifest, active *pluginpkg.VersionInfo) {
	if f.Repo == "" {
		return
	}
	cr, rel, ok := c.releaseOf(m.Name, f.Repo)
	if !ok {
		return
	}
	f.Available = &availableDoc{
		Version: cleanLine(rel.Version), ReleaseTag: cleanLine(rel.Tag),
		FetchedAt: cr.FetchedAt, Stale: cr.Stale(nowFn()),
	}
	version, source := m.Version, m.Source
	if active != nil {
		version, source = active.Version, active.Source
	}
	f.UpdateAvailable = pluginpkg.Outdated(cr.Track, version, source, rel)
}

func healthOf(r pluginRow, compat compatibilityDoc) (string, string) {
	switch r.status {
	case pluginpkg.StatusInvalid, statusMissing:
		return healthBroken, r.problem
	case pluginpkg.StatusInert:
		return healthInert, r.problem
	case pluginpkg.StatusEnabled, pluginpkg.StatusDisabled:
		if compat.Status == compatNot {
			return healthIncompatible, fmt.Sprintf("built for golem %s, running %s",
				compat.GolemVersion, compat.Running)
		}
	}
	return healthOK, ""
}

// compatibilityOf compares a manifest's golemVersion (or golemMajor, read as
// a range) with the running gol (§9.4). A build that is not a release has
// nothing to compare.
func compatibilityOf(m *pluginpkg.PluginManifest) compatibilityDoc {
	status, golemRange := pluginpkg.Compatibility(m, index.CLIVersion)
	return compatibilityDoc{Status: status, GolemVersion: cleanLine(golemRange), Running: index.CLIVersion}
}

// cachedRepos lists the repos the index holds, for warnings about their data.
func (c catalog) cachedRepos() []string {
	var repos []string
	for _, e := range c.ix.Repos() {
		repos = append(repos, e.Repo)
	}
	return repos
}

// warnBeforeUpgrade says which of repos still serve data another gol fetched.
func (c catalog) warnBeforeUpgrade(w io.Writer, repos ...string) {
	slices.Sort(repos)
	pluginpkg.WarnBeforeUpgrade(w, c.cache, slices.Compact(repos)...)
}

// installedPlugin is what an installed copy says of itself.
type installedPlugin struct {
	repo, version string
	source        *pluginpkg.SourceInfo
}

// installedByName returns the installed plugins that load, by name.
func (c catalog) installedByName() (map[string]installedPlugin, error) {
	plugins, _, err := discoverAllFn()
	if err != nil {
		return nil, fmt.Errorf(errFmtDiscovering, err)
	}
	out := make(map[string]installedPlugin, len(plugins))
	for _, p := range plugins {
		out[p.Manifest.Name] = installedPlugin{
			repo: c.currentRepo(p.Manifest.Source), version: p.Manifest.Version, source: p.Manifest.Source,
		}
	}
	return out, nil
}

// installedSource is the source of the installed copy of name, nil when there
// is none that loads.
func installedSource(name string) *pluginpkg.SourceInfo {
	located, err := pluginpkg.LocateIn(config.PluginDir(), name)
	if err != nil {
		return nil
	}
	p, err := pluginpkg.DiscoverOne(located.Dir)
	if err != nil {
		return nil
	}
	return p.Manifest.Source
}
