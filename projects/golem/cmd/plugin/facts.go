package plugin

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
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

	compatOK      = "compatible"
	compatNot     = "incompatible"
	compatUnknown = "unknown"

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
		setStoredVersions(&f, r.name)
		f.Compatibility = compatibilityOf(m.GolemMajor)
		c.setAvailable(&f, m)
	}
	f.Health, f.HealthDetail = healthOf(r, f.Compatibility)
	if r.unmigrated != "" && f.Health == healthOK {
		f.Health, f.HealthDetail = healthUnmigrated, cleanLine("not moved into the plugin store: "+r.unmigrated)
	}
	return f
}

// setStoredVersions records the versions of name the plugin store holds and
// the previous one (§4.7); a plugin outside the store keeps the one it has.
func setStoredVersions(f *pluginFacts, name string) {
	versions, previous := pluginpkg.InstalledVersions(config.PluginDir(), name)
	if len(versions) == 0 {
		return
	}
	f.InstalledVersions = make([]string, 0, len(versions))
	for _, v := range versions {
		f.InstalledVersions = append(f.InstalledVersions, cleanLine(v.Version))
	}
	f.PreviousVersion = cleanLine(previous)
}

// setAvailable records what the cache knows of the plugin's next release.
func (c catalog) setAvailable(f *pluginFacts, m *pluginpkg.PluginManifest) {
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
	f.UpdateAvailable = pluginpkg.Outdated(cr.Track, m.Version, m.Source, rel)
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

// compatibilityOf compares a manifest's golemMajor with the running gol. A
// build that is not a release has nothing to compare.
func compatibilityOf(golemMajor int) compatibilityDoc {
	doc := compatibilityDoc{Status: compatUnknown, Running: index.CLIVersion}
	if golemMajor <= 0 {
		return doc
	}
	doc.GolemVersion = fmt.Sprintf(">=%d.0.0-0 <%d.0.0-0", golemMajor, golemMajor+1)
	if !index.IsReleaseVersion(index.CLIVersion) {
		return doc
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(index.CLIVersion, "v"), ".")
	major, err := strconv.Atoi(first)
	switch {
	case err != nil:
	case major == golemMajor:
		doc.Status = compatOK
	default:
		doc.Status = compatNot
	}
	return doc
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
