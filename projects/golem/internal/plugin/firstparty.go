package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/charmbracelet/log"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

// A plugin golem knows by name is one a repo in the plugin index offers
// (spec §1). The index decides which repo serves it and the repo's track how
// its release is chosen: track core follows the gol release (B8), track own
// takes the newest release matching the repo's tag pattern (§1.4).

const (
	sourceTypeRelease = "release"
	githubURLPrefix   = "https://github.com/"
	gitSuffix         = ".git"
	// pluginManagerName is the plugin whose index is the manager layer.
	pluginManagerName = "plugin-manager"
)

var (
	// indexConfigDirFn is the config directory the index and cache are read
	// from; a seam for tests that break the temp directory.
	indexConfigDirFn = config.ConfigDir
	// indexLoadFn reads the index layers; a seam for what LoadIndex passes.
	indexLoadFn = index.Load

	// indexStderr receives one line per index layer that could not be read.
	indexStderr io.Writer = os.Stderr
	// reportedLayerErrors keeps a layer error from being printed twice in
	// one command, which may load the index more than once.
	reportedLayerErrors sync.Map

	// refreshIndexFn refreshes the stale repos of the index once, for a name
	// no layer offers (§1.5). A seam: it reaches the network.
	refreshIndexFn = func(ix *index.Index, c *index.Cache) {
		_ = index.Refresh(context.Background(), ix, c, nil, true)
	}

	// refreshBuiltInFn refreshes the stale built-in repos once, for a reserved
	// name none of them is known to offer (§1.9 point 7). A seam likewise.
	refreshBuiltInFn = func(ix *index.Index, c *index.Cache) {
		_ = index.Refresh(context.Background(), ix, c, builtInRepos(ix), true)
	}
)

// builtInRepos lists the built-in repos of ix; the seed's are always among
// them.
func builtInRepos(ix *index.Index) []string {
	var repos []string
	for _, e := range ix.Repos() {
		if e.Trusted {
			repos = append(repos, e.Repo)
		}
	}
	return repos
}

// LoadIndex reads the plugin index of the current config directory and opens
// its cache. Each layer that could not be read is reported once on stderr;
// the index then holds the remaining layers.
func LoadIndex() (*index.Index, *index.Cache) {
	ix, c, _ := LoadIndexWithErrors()
	return ix, c
}

// ManagerIndexPath is the index file shipped by the plugin manager that runs
// here, "" when none is installed or it ships none. Whether that file is built
// in is for [index.Load] to decide (spec §1.9 point 5).
func ManagerIndexPath() string {
	l, err := Locate(pluginManagerName)
	if err != nil {
		return ""
	}
	path := filepath.Join(l.Dir, index.ManagerFileName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return ""
	}
	return path
}

// BuiltInPlugins returns the names a built-in layer lists for repos of the
// given track, sorted: the seed's, and those of the plugin manager's index
// when it is built in. It reads files, so it must not run while the process
// is still starting.
func BuiltInPlugins(track index.Track) []string {
	ix, _ := indexLoadFn(indexConfigDirFn(), ManagerIndexPath())
	return ix.Listed(track)
}

// repoURL is the install record of a release from repo.
func repoURL(repo string) string {
	return githubURLPrefix + repo + gitSuffix
}

// recordedRepo is the "owner/name" an install record names, "" when it names
// none (a local path, an unknown host).
func recordedRepo(source *SourceInfo) string {
	if source == nil {
		return ""
	}
	org, repo := extractOrgRepo(source.URL)
	if org == "" || repo == "" {
		return ""
	}
	return org + "/" + repo
}

func releaseTagForVersion(cliVersion string) string {
	if index.IsReleaseVersion(cliVersion) {
		return cliVersion
	}
	return ""
}

// namedSource reports whether source is a bare plugin name rather than a path
// or a repo. A bare name always means the index, whatever is in the current
// directory (§1.9 point 9).
func namedSource(source string) bool {
	return pluginNameRe.MatchString(source)
}

// refuseReservedName refuses a plugin fetched from url whose manifest takes a
// first-party name, unless url is of a built-in repo or asked, the name the
// user gave together with that source, is that very name (§1.9 point 8).
func refuseReservedName(name, url, asked string) error {
	if name == asked {
		return nil
	}
	ix, _ := LoadIndex()
	if !ix.Reserved(name) {
		return nil
	}
	repo, err := githubSource(url)
	if err != nil {
		return err
	}
	if current, _ := ix.CurrentRepo(repo); ix.Trusted(current) {
		return nil
	}
	form := "it can be named only for a github.com repo, as `gol plugin install owner/repo:" + name + "`"
	if repo != "" {
		form = fmt.Sprintf("to install it from there, name it: `gol plugin install %s:%s`", repo, name)
	}
	return fmt.Errorf("refusing to install the plugin: %w: %q is a first-party plugin name and %s is not built in; %s",
		index.ErrReservedName, name, index.CleanLine(url), form)
}

// indexedPlugin is a plugin name and the index entry it resolved to.
type indexedPlugin struct {
	name  string
	entry index.RepoEntry
	// recorded is the repo the installed copy records, "" when none.
	recorded string
	// renamed reports that recorded is a former name of entry.Repo.
	renamed bool
	// tagPattern is the plugin's own pattern from the cached repo entry, ""
	// when the cache has none (§1.1).
	tagPattern string
	// want is the range the user asked for (`name@range`, §4), zero for any.
	want vrange.Range
}

func newIndexedPlugin(ix *index.Index, c *index.Cache, name string, e index.RepoEntry, recorded string) *indexedPlugin {
	current, renamed := ix.CurrentRepo(recorded)
	return &indexedPlugin{
		name: name, entry: e, recorded: recorded,
		renamed:    renamed && strings.EqualFold(current, e.Repo),
		tagPattern: cachedTagPattern(c, e.Repo, name),
	}
}

func cachedTagPattern(c *index.Cache, repo, name string) string {
	cr, ok := c.Repo(repo)
	if !ok {
		return ""
	}
	i := slices.IndexFunc(cr.Plugins, func(p index.CachedPlugin) bool { return p.Name == name })
	if i < 0 {
		return ""
	}
	return cr.Plugins[i].TagPattern
}

// moved reports whether the plugin resolved to another repo than the one its
// install records (a renamed repo or a moved plugin, §1.5 point 1).
func (p *indexedPlugin) moved() bool {
	return index.Moved(p.recorded, p.entry)
}

// resolveIndexed resolves a bare name through the index (§1.5). ok is false
// when source is not a name. A name still unknown after one refresh of the
// stale repos is an error wrapping index.ErrUnknownPlugin, and a reserved one
// that still goes to no built-in repo wraps index.ErrReservedName.
func resolveIndexed(source, pluginDir string) (*indexedPlugin, bool, error) {
	if !namedSource(source) {
		return nil, false, nil
	}
	ix, c := LoadIndex()
	recorded := installedReleaseRepo(ix, pluginDir, source)
	e, err := resolveCurrent(ix, c, source, index.ResolveOpts{Recorded: recorded, Offers: c.Offers})
	if err != nil {
		return nil, false, err
	}
	return newIndexedPlugin(ix, c, source, e, recorded), true, nil
}

// resolveCurrent resolves name, brings the cache of the repo that wins up to
// date and resolves again: a stale cache can still list a plugin that has
// since moved to another repo.
func resolveCurrent(ix *index.Index, c *index.Cache, name string, opts index.ResolveOpts) (index.RepoEntry, error) {
	e, err := resolveOrRefresh(ix, c, name, opts)
	if err != nil {
		return e, err
	}
	refreshResolved(ix, c, e.Repo)
	to, err := resolveOrRefresh(ix, c, name, opts)
	if err == nil && !strings.EqualFold(to.Repo, e.Repo) {
		refreshResolved(ix, c, to.Repo)
	}
	return to, err
}

// resolveOrRefresh resolves name, refreshing once when that might make a
// failed lookup succeed.
func resolveOrRefresh(ix *index.Index, c *index.Cache, name string, opts index.ResolveOpts) (index.RepoEntry, error) {
	e, err := ix.Resolve(name, opts)
	if refresh := refreshFor(err); refresh != nil {
		refresh(ix, c)
		e, err = ix.Resolve(name, opts)
	}
	return e, err
}

// refreshFor is the refresh that might make a failed lookup succeed, nil when
// none would.
func refreshFor(err error) func(*index.Index, *index.Cache) {
	switch {
	case errors.Is(err, index.ErrUnknownPlugin):
		return refreshIndexFn
	case errors.Is(err, index.ErrReservedName):
		return refreshBuiltInFn
	default:
		return nil
	}
}

// resolveExplicit resolves name in the repo the user named, whatever is
// indexed. The repo of the installed copy counts only when it is that repo
// under a former name: asking for another repo must not quietly keep the old
// one, so the install is then refused unless --force replaces it.
func resolveExplicit(name, repo, pluginDir string) (*indexedPlugin, bool, error) {
	ix, c := LoadIndex()
	e, err := ix.Resolve(name, index.ResolveOpts{Repo: repo})
	if err != nil {
		return nil, false, err
	}
	recorded := installedReleaseRepo(ix, pluginDir, name)
	if current, _ := ix.CurrentRepo(recorded); !strings.EqualFold(current, e.Repo) {
		recorded = ""
	}
	refreshResolved(ix, c, e.Repo)
	return newIndexedPlugin(ix, c, name, e, recorded), true, nil
}

// installedReleaseRepo is the indexed repo recorded by the release install of
// name, "" when there is none: point 1 of §1.5 follows only installs whose
// repo the index knows, so a direct install never redirects a name.
func installedReleaseRepo(ix *index.Index, pluginDir, name string) string {
	repo := SourceRepo(activeSource(pluginDir, name))
	current, _ := ix.CurrentRepo(repo)
	if _, ok := ix.Repo(current); !ok {
		return ""
	}
	return repo
}

// activeSource is the source the installed copy of name records, nil when
// there is none. The record is read even when the copy cannot be loaded.
func activeSource(pluginDir, name string) *SourceInfo {
	l, _ := locateActive(pluginDir, name)
	if l.Dir == "" {
		return nil
	}
	m, err := ParseManifest(filepath.Join(l.Dir, ManifestFileName))
	if err != nil {
		return nil
	}
	return m.Source
}

// droppedSource is the source of the installed copy p would replace when its
// repo no longer offers the name (see [Unoffered]), nil otherwise.
func droppedSource(p *indexedPlugin, pluginDir string) *SourceInfo {
	if p.recorded == "" {
		return nil
	}
	source := activeSource(pluginDir, p.name)
	ix, c := LoadIndex()
	if !Unoffered(ix, c.Offers, p.name, source) {
		return nil
	}
	return source
}

// indexedRelease resolves the release install of name recorded in source
// through the index. ok is false for an install the index does not cover.
func indexedRelease(name string, source *SourceInfo) (*indexedPlugin, bool) {
	repo := recordedRepo(source)
	if repo == "" {
		return nil, false
	}
	ix, c := LoadIndex()
	e, err := resolveCurrent(ix, c, name, index.ResolveOpts{Recorded: repo, Offers: c.Offers})
	if err != nil {
		return nil, false
	}
	if _, indexed := ix.Repo(e.Repo); !indexed {
		return nil, false
	}
	return newIndexedPlugin(ix, c, name, e, repo), true
}

// installIndexed installs a plugin the index resolved.
func installIndexed(p *indexedPlugin, pluginDir string, opts InstallOpts) (InstallResult, error) {
	dropped := droppedSource(p, pluginDir)
	// The build-from-source warning would lead nowhere for a dropped plugin.
	asset, ref, err := resolveIndexedAsset(p, opts.CLIVersion, dropped == nil)
	if err != nil {
		// As for an update, a failed download says nothing about the plugin.
		if dropped != nil && !errors.Is(err, ErrDownloadFailed) {
			err = notOffered(p.name, dropped, err)
		}
		return InstallResult{}, err
	}
	return downloadAndInstallRelease(asset, repoURL(p.entry.Repo), ref, pluginDir, opts, p)
}

// resolveIndexedAsset resolves the release asset of p by its repo's track,
// with the release tag to record as the install's ref (core track only).
func resolveIndexedAsset(p *indexedPlugin, cliVersion string, warnDev bool) (releaseAsset, string, error) {
	switch p.entry.Track {
	case index.TrackCore:
		tag := releaseTagForVersion(cliVersion)
		if tag == "" && warnDev {
			log.Warn("this golem is not a release build, so the plugin comes from the latest "+p.entry.Repo+
				" release; to build it from source instead, run "+fromSourceHint(p.name, p.entry.Repo, ""),
				"plugin", p.name, "version", displayVersion(cliVersion))
		}
		asset, err := fetchCoreAsset(p.name, p.entry.Repo, tag)
		return asset, tag, err
	case index.TrackOwn:
		asset, err := fetchOwnAsset(p)
		return asset, "", err
	default:
		return releaseAsset{}, "", fmt.Errorf("plugin repo %s has unknown track %q", p.entry.Repo, p.entry.Track)
	}
}

// keepIndexedInstall settles an install by name, without --force, of a plugin
// already in place from the repo it resolved to. The same version is kept and
// reported; another version, a disabled copy, or another asset is refused.
// done is false when nothing healthy from that repo is installed.
func keepIndexedInstall(p *indexedPlugin, destDir string, release *PluginManifest, asset releaseAsset, sha, checksum string) (res InstallResult, done bool, err error) {
	name := p.name
	installed, ok := healthyIndexedInstall(p, destDir)
	if !ok {
		return InstallResult{}, false, nil
	}
	if installed.Version != release.Version {
		return InstallResult{}, false, fmt.Errorf(
			"plugin %q v%s is already installed at %s, and %s v%s; %s",
			name, installed.Version, destDir, offeredBy(p), release.Version, changeVersionHint(p))
	}
	if !installed.IsEnabled() {
		return InstallResult{}, false, fmt.Errorf(
			"plugin %q (v%s) is already installed at %s but disabled; enable it with `gol plugin enable %s`",
			name, installed.Version, destDir, name)
	}
	if err := keptAssetMismatch(name, destDir, installed, asset, sha, checksum); err != nil {
		return InstallResult{}, false, err
	}

	res = InstallResult{Manifest: installed, AlreadyInstalled: true, ReleasedBy: p.entry.Repo}
	res.InstalledRelease, res.ResolvedRelease = releaseDrift(installed.Source, asset)
	return res, true, nil
}

// changeVersionHint says how to move an installed plugin to the version an
// install of p resolved. `gol plugin update` ignores a `name@range`, so with
// one the way is to install it again over the old copy.
func changeVersionHint(p *indexedPlugin) string {
	if p.want.IsZero() {
		return fmt.Sprintf("update it with `gol plugin update %s`, or reinstall it with `gol plugin install %s --force`",
			p.name, p.name)
	}
	return fmt.Sprintf("install that version with `gol plugin install '%s@%s' --force` "+
		"(`gol plugin update` ignores the range)", p.name, p.want)
}

// keptAssetMismatch refuses to keep an install whose asset is not the one
// just verified: another --checksum, or changed bytes on the same release.
func keptAssetMismatch(name, destDir string, installed *PluginManifest, asset releaseAsset, sha, checksum string) error {
	recorded := installed.Source.SHA256
	if recorded == sha {
		return nil
	}
	if checksum != "" {
		return asKind(fmt.Errorf(
			"plugin %q (v%s) is already installed at %s, but not from the asset pinned with --checksum "+
				"(installed sha256 %s); reinstall it with `gol plugin install %s --force --checksum <sha256>`",
			name, installed.Version, destDir, displayDigest(recorded), name), ErrChecksumMismatch)
	}
	if recorded == "" || !isAssetChange(installed.Source, asset, sha) {
		return nil
	}
	return fmt.Errorf(
		"%w: plugin %q (v%s) is installed at %s from %s with sha256 %s, which now serves sha256 %s; "+
			"nothing was changed. Review it with `gol plugin update %s`",
		ErrAssetChanged, name, installed.Version, destDir, describeSlot(asset), recorded, sha, name)
}

func displayDigest(sha string) string {
	if sha == "" {
		return "not recorded"
	}
	return sha
}

// healthyIndexedInstall reads the plugin installed at destDir and reports
// whether it is a working release install of p from the repo p resolved to.
func healthyIndexedInstall(p *indexedPlugin, destDir string) (*PluginManifest, bool) {
	if info, err := os.Lstat(destDir); err != nil || !info.IsDir() {
		return nil, false
	}
	installed, err := ParseManifest(filepath.Join(destDir, ManifestFileName))
	if err != nil || installed.Name != p.name {
		return nil, false
	}
	if installed.Source == nil || installed.Source.Type != sourceTypeRelease {
		return nil, false
	}
	if !strings.EqualFold(recordedRepo(installed.Source), p.entry.Repo) && !p.moved() {
		return nil, false
	}
	if requirePrebuiltCommand(installed, destDir) != nil {
		return nil, false
	}
	if _, err := installed.ResolveCommand(destDir); err != nil {
		return nil, false
	}
	return installed, true
}

// releaseDrift returns the release tags of the installed copy and of asset
// when they differ.
func releaseDrift(installed *SourceInfo, asset releaseAsset) (was, now string) {
	wasSlot, wasKnown := installedSlot(installed)
	nowSlot, nowKnown := resolvedSlot(asset)
	if !wasKnown || !nowKnown || wasSlot.tag == nowSlot.tag {
		return "", ""
	}
	return wasSlot.tag, nowSlot.tag
}

// fetchCoreAsset resolves name's asset on repo's release tagged tag, or on
// its latest release when tag is empty (track core).
func fetchCoreAsset(name, repo, tag string) (releaseAsset, error) {
	org, short, _ := strings.Cut(repo, "/")
	out, err := queryReleaseAssets(org, short, tag, "")
	if err != nil {
		err = fmt.Errorf("fetching %s release %s: %w", repo, displayTag(tag), err)
		if hint := runTokenHint(repo, index.IsNotFound(string(out))); hint != "" {
			err = fmt.Errorf("%w; %s", err, hint)
		}
		return releaseAsset{}, asKind(err, ErrDownloadFailed)
	}
	asset, err := selectReleaseAsset(out, name, true)
	if err != nil {
		return releaseAsset{}, fmt.Errorf("%w; to build it from source instead, run %s", err, fromSourceHint(name, repo, tag))
	}
	asset.Repo = repo
	return asset, nil
}

// fromSourceHint is the command that builds name from source in repo.
func fromSourceHint(name, repo, tag string) string {
	hint := fmt.Sprintf("`gol plugin install %s --from-source %s", name, repo)
	if tag != "" {
		hint += " --branch " + tag
	}
	return hint + "` (needs Go and task)"
}

func displayTag(tag string) string {
	if tag == "" {
		return "(latest)"
	}
	return tag
}

func displayVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return "(unknown)"
	}
	return v
}
